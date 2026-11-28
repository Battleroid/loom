package accounts

// Authenticator apps (TOTP, RFC 6238) and recovery codes as a second
// factor, ported from snap-share: the code check, the code step of
// /login/2fa and codes as proof in confirmOwner. Setup and removal from
// /settings are in mfaapi.go.

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" // #nosec G505 -- RFC 6238 authenticator apps use HMAC-SHA1
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/clientip"
)

const (
	totpSealLabel = "loom totp secret v1" // auth.Sealer label; the user id is bound too
	totpSecretLen = 20                    // bytes: 160 bits, as RFC 4226 recommends
	totpPeriod    = 30                    // seconds per time step
	totpDigits    = 6
	totpWindow    = 1 // steps accepted either side of the current one
)

// totpEncoding is how secrets are shown and put in otpauth URIs.
var totpEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// totpStep is the RFC 6238 time step of t.
func totpStep(t time.Time) int64 { return t.Unix() / totpPeriod }

// totpCode is the RFC 4226 value of secret at step: HMAC-SHA1, dynamic
// truncation, 6 digits.
func totpCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step)) // #nosec G115 -- steps are positive
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", totpDigits, v%1_000_000)
}

// normalizeTOTP drops spaces. It returns "" unless six digits remain.
func normalizeTOTP(code string) string {
	code = strings.ReplaceAll(code, " ", "")
	if len(code) != totpDigits {
		return ""
	}
	for _, c := range code {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return code
}

// totpMatch returns the newest step within totpWindow of now whose code is
// code. Every candidate is compared, in constant time.
func totpMatch(secret []byte, code string, now time.Time) (int64, bool) {
	code = normalizeTOTP(code)
	if code == "" {
		return 0, false
	}
	cur := totpStep(now)
	var (
		step int64
		ok   bool
	)
	for d := int64(-totpWindow); d <= totpWindow; d++ {
		if subtle.ConstantTimeCompare([]byte(totpCode(secret, cur+d)), []byte(code)) == 1 {
			step, ok = cur+d, true
		}
	}
	return step, ok
}

// totpQRMax is the most the kit's QR code (pbQRSvg: byte mode, level M,
// versions 1-10) holds.
const totpQRMax = 213

// totpURI is the otpauth URI the setup QR code carries. The issuer is the
// server's host, so two loom servers don't look alike in the app; a host
// too long for the QR code falls back to "loom". The algorithm, digits and
// period are the defaults (SHA1, 6, 30) and so left out. Spaces are %20:
// some apps don't read "+".
func totpURI(host, username string, secret []byte) string {
	esc := func(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }
	build := func(issuer string) string {
		return "otpauth://totp/" + esc(issuer) + ":" + esc(username) + "?secret=" + totpEncoding.EncodeToString(secret) + "&issuer=" + esc(issuer)
	}
	if u := build(host); len(u) <= totpQRMax {
		return u
	}
	return build("loom")
}

// totpNow is the time codes are checked against.
func (s *Service) totpNow() time.Time {
	if t := s.totpAt.Load(); t != nil {
		return *t
	}
	return s.store.now()
}

// totpReadable reports whether uid's authenticator-app secret opens with
// LOOM_SECRET_KEY (it doesn't after the key changed); the code option is
// then not offered.
func (s *Service) totpReadable(ctx context.Context, uid string) bool {
	var sealed []byte
	if err := s.d.DB.R.QueryRowContext(ctx, `SELECT secret FROM user_totp WHERE user_id = ?`, uid).Scan(&sealed); err != nil {
		return false
	}
	_, err := s.totpSeal.Open(uid, sealed)
	return err == nil
}

// checkTOTP verifies code against uid's authenticator app and uses up its
// time step in one conditional UPDATE, so a code (or an older one) works
// once even under parallel requests. It reports false for a wrong or used
// code, and when there is no readable secret.
func (s *Service) checkTOTP(ctx context.Context, uid, code string) (bool, error) {
	var sealed []byte
	err := s.d.DB.R.QueryRowContext(ctx, `SELECT secret FROM user_totp WHERE user_id = ?`, uid).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	secret, err := s.totpSeal.Open(uid, sealed)
	if err != nil {
		return false, nil // auth.ErrUnsealable: the key changed
	}
	step, ok := totpMatch(secret, code, s.totpNow())
	if !ok {
		return false, nil
	}
	var used bool
	err = s.d.DB.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE user_totp SET last_step = ? WHERE user_id = ? AND secret = ? AND last_step < ?`,
			step, uid, sealed, step)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		used = n == 1
		return err
	})
	return used, err
}

// mfaKey is the second-factor budget's key (lim.mfa): one account from one
// client address, as loginKey keys the password budget, so codes guessed
// from one place never lock the owner out somewhere else. It is a budget
// of its own: a correct password never refills it.
func mfaKey(uid, addr string) string { return "mfa:u:" + uid + "|" + addr }

// mfaCode handles POST /login/2fa: a code from the authenticator app
// (kind=totp) or a recovery code (kind=recovery) as the second step. Each
// attempt spends the address's sign-in budget, the (account, address) code
// budget and one of the challenge's attempts, before the code is checked.
func (s *Service) mfaCode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	c, err := s.peekChallenge(ctx, r, ChallengeMFALogin)
	if errors.Is(err, ErrNoChallenge) {
		redirect(w, r, "/login")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	kind, code := r.PostFormValue("kind"), strings.TrimSpace(r.PostFormValue("code"))
	if (kind != "totp" && kind != "recovery") || code == "" || len(code) > 64 {
		s.mfaForm(w, r, http.StatusBadRequest, "Enter a code.")
		return
	}
	if ok, wait := s.allow(s.lim.loginIP, r); !ok {
		s.mfaForm(w, r, http.StatusTooManyRequests, "Too many attempts. Try again in "+humanWait(wait)+".")
		return
	}
	addr := clientip.LimitKey(clientip.From(ctx))
	key := mfaKey(c.UserID, addr)
	if ok, wait := s.lim.mfa.Allow(key); !ok {
		s.mfaForm(w, r, http.StatusTooManyRequests, "Too many attempts. Try again in "+humanWait(wait)+".")
		return
	}
	if err := s.chargeAttempt(ctx, w, r, ChallengeMFALogin); err != nil {
		if errors.Is(err, ErrNoChallenge) {
			s.tooManyCodes(w, r, c.Next)
			return
		}
		s.lim.mfa.Refund(key)
		s.serverError(w, r, err)
		return
	}
	var good bool
	if kind == "totp" {
		good, err = s.checkTOTP(ctx, c.UserID, code)
	} else {
		good, err = s.store.UseRecoveryCode(ctx, c.UserID, code)
	}
	if err != nil {
		s.lim.mfa.Refund(key)
		s.serverError(w, r, err)
		return
	}
	if !good {
		e := Actor(r)
		e.Action, e.Target, e.Details = "auth.login_failed", userTarget(c.UserID), map[string]any{"method": kind}
		_ = s.store.Audit(ctx, e)
		if c.Attempts+1 >= challengeAttempts {
			_, _ = s.takeChallenge(ctx, w, r, ChallengeMFALogin)
			s.tooManyCodes(w, r, c.Next)
			return
		}
		s.mfaForm(w, r, http.StatusUnauthorized, "That code didn't work.")
		return
	}
	s.lim.mfa.Reset(key)
	s.lim.loginIP.Refund(addr)
	// Single use: of parallel finishes, only one takes the challenge.
	taken, err := s.takeChallenge(ctx, w, r, ChallengeMFALogin)
	if errors.Is(err, ErrNoChallenge) {
		redirect(w, r, "/login")
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	next, err := s.finishMFA(ctx, w, r, taken, kind)
	var re *errReauth
	switch {
	case errors.As(err, &re):
		s.loginForm(w, r, re.status, "", taken.Next, re.msg)
		return
	case err != nil:
		s.serverError(w, r, err)
		return
	}
	redirect(w, r, next)
}

// tooManyCodes ends the second step after its last wrong code.
func (s *Service) tooManyCodes(w http.ResponseWriter, r *http.Request, next string) {
	s.loginForm(w, r, http.StatusUnauthorized, "", next, "Too many wrong codes. Sign in again.")
}

// checkCodeProof verifies a code sent with a sensitive change: six digits
// are an authenticator-app code, anything else a recovery code. It spends
// the (account, address) code budget, shared with the second step.
func (s *Service) checkCodeProof(r *http.Request, u *User, code string) error {
	ctx := r.Context()
	key := mfaKey(u.ID, clientip.LimitKey(clientip.From(ctx)))
	if ok, wait := s.lim.mfa.Allow(key); !ok {
		return &errReauth{http.StatusTooManyRequests, "Too many attempts. Try again in " + humanWait(wait) + "."}
	}
	var (
		good bool
		err  error
	)
	if normalizeTOTP(code) == "" {
		good, err = s.store.UseRecoveryCode(ctx, u.ID, code)
	} else {
		good, err = s.checkTOTP(ctx, u.ID, code)
	}
	if err != nil {
		s.lim.mfa.Refund(key)
		return err
	}
	if !good {
		return errNoFactor
	}
	s.lim.mfa.Reset(key)
	return nil
}
