package accounts

// Second factors for password sign-in, ported from snap-share: the policy
// (LOOM_REQUIRE_MFA), the factor summary, recovery codes, the rules shared
// by every factor (the first one ends the other sessions, the last one
// can't go while the policy covers the user) and the admin reset.
// Passkeys (WebAuthn) and authenticator apps (TOTP) add their own files.
//
// Second factors exist for accounts that sign in with a password, and only
// while password sign-in is on. SSO sign-in leaves them to the provider.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/db"
)

// Values of LOOM_REQUIRE_MFA.
const (
	RequireMFAOff    = "off"
	RequireMFAAdmins = "admins"
	RequireMFAAll    = "all"
)

// policyCovers reports whether LOOM_REQUIRE_MFA applies to a user with role.
func (s *Service) policyCovers(role auth.Role) bool {
	switch s.d.Cfg.RequireMFA {
	case RequireMFAAll:
		return true
	case RequireMFAAdmins:
		return role == auth.RoleAdmin
	}
	return false
}

// mfaOffered reports whether second factors apply to an account: it signs
// in with a password, and password sign-in is on.
func (s *Service) mfaOffered(hasPassword bool) bool { return hasPassword && s.d.Cfg.PasswordLogin }

// sessionMethod is the sessions.method of a sign-in audited as method.
func sessionMethod(method string) string {
	switch method {
	case "sso":
		return MethodSSO
	case "passkey":
		return MethodPasskey
	}
	return MethodPassword
}

// Factors summarises a user's second factors.
type Factors struct {
	Passkeys     int  // WebAuthn credentials (passkeys and security keys)
	TOTP         bool // an authenticator app
	RecoveryLeft int  // unused recovery codes
}

// Any reports whether the user has a second factor (recovery codes alone
// are not one: they only stand in for one).
func (f Factors) Any() bool { return f.Passkeys > 0 || f.TOTP }

// Factors returns uid's second factors.
func (s *Store) Factors(ctx context.Context, uid string) (Factors, error) {
	return factorsQ(ctx, s.db.R, uid)
}

func factorsQ(ctx context.Context, q queryer, uid string) (Factors, error) {
	var f Factors
	err := q.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM webauthn_credentials WHERE user_id = ?1),
		EXISTS (SELECT 1 FROM user_totp WHERE user_id = ?1),
		(SELECT count(*) FROM recovery_codes WHERE user_id = ?1 AND used_at IS NULL)`, uid).
		Scan(&f.Passkeys, &f.TOTP, &f.RecoveryLeft)
	return f, err
}

// AllFactors returns every user's factors, by user id (the admin list).
func (s *Store) AllFactors(ctx context.Context) (map[string]Factors, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT u.id,
		(SELECT count(*) FROM webauthn_credentials c WHERE c.user_id = u.id),
		EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = u.id),
		(SELECT count(*) FROM recovery_codes r WHERE r.user_id = u.id AND r.used_at IS NULL)
		FROM users u`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]Factors{}
	for rows.Next() {
		var (
			id string
			f  Factors
		)
		if err := rows.Scan(&id, &f.Passkeys, &f.TOTP, &f.RecoveryLeft); err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, rows.Err()
}

// errLastFactor refuses removing the only second factor of a user the policy covers.
var errLastFactor = &errReauth{status: 409, msg: "Two-factor authentication is required on this server: add another passkey or an authenticator app before removing this one."}

// mayRemoveFactorTx checks, inside the removing transaction, that u keeps a
// factor when the policy covers them. after is the factors once removed.
func (s *Service) mayRemoveFactorTx(ctx context.Context, tx *sql.Tx, u *User, after func(Factors) Factors) error {
	if !s.policyCovers(u.Role) {
		return nil
	}
	f, err := factorsQ(ctx, tx, u.ID)
	if err != nil {
		return err
	}
	if !after(f).Any() {
		return errLastFactor
	}
	return nil
}

// firstFactorTx runs inside the transaction that adds a factor, before the
// factor's row is written. When u had none it ends u's other sessions
// (keepSessionID, hex as in Principal.SessionID, stays) and makes recovery
// codes, which it returns for showing once. Otherwise it returns nil. The
// caller kicks the user's other sockets once the transaction commits.
func (s *Service) firstFactorTx(ctx context.Context, tx *sql.Tx, uid, keepSessionID string) ([]string, error) {
	f, err := factorsQ(ctx, tx, uid)
	if err != nil || f.Any() {
		return nil, err
	}
	if err := s.sessions.revokeOthersTx(ctx, tx, uid, keepSessionID); err != nil {
		return nil, err
	}
	return replaceRecoveryCodesTx(ctx, tx, uid, s.store.now())
}

// Recovery codes: 10 codes of 16 Crockford base32 characters (80 bits),
// shown as xxxx-xxxx-xxxx-xxxx. Stored as SHA-256 of a label, the user id
// and the normalized code; marked used with a conditional UPDATE, so each
// works once even under concurrent requests.
const (
	recoveryCount  = 10
	recoveryChars  = 16
	recoveryLabel  = "loom recovery v1"
	crockfordAlpha = "0123456789abcdefghjkmnpqrstvwxyz"
)

func newRecoveryCode() string {
	b := make([]byte, recoveryChars)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	var sb strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(crockfordAlpha[c&31])
	}
	return sb.String()
}

// normalizeRecovery folds case, drops separators and maps Crockford's
// look-alikes (i, l → 1; o → 0). It returns "" for anything else.
func normalizeRecovery(code string) string {
	var sb strings.Builder
	for _, r := range strings.ToLower(code) {
		switch r {
		case '-', ' ':
			continue
		case 'i', 'l':
			r = '1'
		case 'o':
			r = '0'
		}
		if !strings.ContainsRune(crockfordAlpha, r) {
			return ""
		}
		sb.WriteRune(r)
	}
	if sb.Len() != recoveryChars {
		return ""
	}
	return sb.String()
}

func recoveryHash(uid, normalized string) []byte {
	h := sha256.New()
	h.Write([]byte(recoveryLabel))
	h.Write(binary.BigEndian.AppendUint32(nil, uint32(len(uid)))) // #nosec G115 -- ids are 16 characters
	h.Write([]byte(uid))
	h.Write([]byte(normalized))
	return h.Sum(nil)
}

// replaceRecoveryCodesTx swaps uid's recovery codes for new ones and returns them.
func replaceRecoveryCodesTx(ctx context.Context, tx *sql.Tx, uid string, now time.Time) ([]string, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, uid); err != nil {
		return nil, err
	}
	codes := make([]string, 0, recoveryCount)
	for len(codes) < recoveryCount {
		c := newRecoveryCode()
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO recovery_codes (user_id, code_hash, created_at) VALUES (?, ?, ?)`,
			uid, recoveryHash(uid, normalizeRecovery(c)), db.Millis(now))
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			codes = append(codes, c)
		}
	}
	return codes, nil
}

// ReplaceRecoveryCodes makes a new set of recovery codes for uid.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, uid string, actor AuditEntry) ([]string, error) {
	var codes []string
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		var err error
		if codes, err = replaceRecoveryCodesTx(ctx, tx, uid, s.now()); err != nil {
			return err
		}
		actor.Action, actor.Target = "mfa.recovery_regenerated", userTarget(uid)
		return auditTx(ctx, tx, actor, s.now())
	})
	return codes, err
}

// UseRecoveryCode marks code used for uid. It reports false when the code
// is malformed, unknown or already used.
func (s *Store) UseRecoveryCode(ctx context.Context, uid, code string) (bool, error) {
	n := normalizeRecovery(code)
	if n == "" {
		return false, nil
	}
	var used bool
	err := s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE recovery_codes SET used_at = ? WHERE user_id = ? AND code_hash = ? AND used_at IS NULL`,
			db.Millis(s.now()), uid, recoveryHash(uid, n))
		if err != nil {
			return err
		}
		k, err := res.RowsAffected()
		used = k == 1
		return err
	})
	return used, err
}

// ResetMFA removes every second factor of uid (passkeys, authenticator app,
// recovery codes and challenges in progress) and ends their sessions, for
// an owner who lost their factors. actor is the admin or the CLI. The
// caller kicks the user's sockets after it returns.
func (s *Store) ResetMFA(ctx context.Context, uid string, actor AuditEntry) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id = ?)`, uid).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}
		for _, q := range []string{
			`DELETE FROM webauthn_credentials WHERE user_id = ?`,
			`DELETE FROM user_totp WHERE user_id = ?`,
			`DELETE FROM recovery_codes WHERE user_id = ?`,
			`DELETE FROM auth_challenges WHERE user_id = ?`,
			`DELETE FROM sessions WHERE user_id = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, uid); err != nil {
				return err
			}
		}
		actor.Action, actor.Target = "user.mfa_reset", userTarget(uid)
		return auditTx(ctx, tx, actor, s.now())
	})
}

// errNoFactor is returned where a second factor was needed but none was given or it was wrong.
var errNoFactor = errors.New("accounts: second factor missing or wrong")
