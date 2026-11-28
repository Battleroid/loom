package unfurl_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/netguard"
	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/testutil"
	"github.com/Battleroid/loom/internal/unfurl"
)

func fixtureDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.Abs("testdata/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	return d
}

type world struct {
	s          *testutil.Server
	ann, bob   *http.Client
	annID      string
	bobID      string
	annBoard   string
	bobBoard   string
	annBoard2  string
	anonClient *http.Client
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldWith(t)
}

func newWorldWith(t *testing.T, opts ...testutil.Option) *world {
	t.Helper()
	s := testutil.NewServer(t, append([]testutil.Option{testutil.Env("UNFURL_FIXTURES", fixtureDir(t))}, opts...)...)
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	bob := s.CreateUser(t, "bob", auth.RoleUser)
	bs := boards.NewStore(s.App.DB)
	ctx := context.Background()
	board := func(owner string) string {
		p, err := bs.CreateProject(ctx, owner, "p", accounts.AuditEntry{})
		if err != nil {
			t.Fatal(err)
		}
		b, err := bs.CreateBoard(ctx, p.ID, owner, "b", accounts.AuditEntry{})
		if err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	return &world{s: s, ann: s.SignIn(t, ann.ID), bob: s.SignIn(t, bob.ID), annID: ann.ID, bobID: bob.ID,
		annBoard: board(ann.ID), annBoard2: board(ann.ID), bobBoard: board(bob.ID), anonClient: s.Client()}
}

func (w *world) post(t *testing.T, c *http.Client, body string) (*http.Response, unfurl.Unfurl, string) {
	t.Helper()
	req := w.s.Request(t, "POST", "/api/unfurl", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, b := testutil.Do(t, c, req)
	var u unfurl.Unfurl
	if res.StatusCode == 200 {
		if err := json.Unmarshal([]byte(b), &u); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
	}
	return res, u, b
}

func (w *world) get(t *testing.T, c *http.Client, path string, hdr ...string) (*http.Response, string) {
	t.Helper()
	req := w.s.Request(t, "GET", path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	return testutil.Do(t, c, req)
}

func body(url, board string) string {
	b, _ := json.Marshal(map[string]string{"url": url, "board": board})
	return string(b)
}

func TestUnfurlEndToEnd(t *testing.T) {
	w := newWorld(t)
	res, u, raw := w.post(t, w.ann, body("https://x.com/NASA/status/2041707173428748594", w.annBoard))
	if res.StatusCode != 200 {
		t.Fatalf("post: %d %s", res.StatusCode, raw)
	}
	if u.ID == "" || u.Provider != "x" || u.Author != "NASA" || !strings.HasPrefix(u.Text, "Sky full of stars.") || u.Embed == nil {
		t.Fatalf("%+v", u)
	}
	if len(u.Media) != 1 || !strings.HasPrefix(u.Media[0].URL, "/u/") || u.Media[0].W != 600 || u.Media[0].H != 400 || u.Thumb != u.Media[0].URL || !strings.HasPrefix(u.Icon, "/u/") {
		t.Fatalf("media %+v thumb %q icon %q", u.Media, u.Thumb, u.Icon)
	}
	// The same link again (another spelling) is the same preview.
	_, again, _ := w.post(t, w.ann, body("https://twitter.com/NASA/status/2041707173428748594?s=46", w.annBoard2))
	if again.ID != u.ID || again.Media[0].URL != u.Media[0].URL {
		t.Errorf("second unfurl %+v", again)
	}

	// The asset: sniffed type, raw headers, Range.
	res, b := w.get(t, w.ann, u.Media[0].URL)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" || len(b) != 6778 {
		t.Fatalf("asset: %d %q %d", res.StatusCode, res.Header.Get("Content-Type"), len(b))
	}
	for k, want := range map[string]string{
		"X-Content-Type-Options": "nosniff", "Cross-Origin-Resource-Policy": "same-origin", "Accept-Ranges": "bytes",
	} {
		if got := res.Header.Get(k); got != want {
			t.Errorf("%s: %q", k, got)
		}
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox;") || strings.Contains(csp, "script-src") {
		t.Errorf("csp %q", csp)
	}
	res, b = w.get(t, w.ann, u.Media[0].URL, "Range", "bytes=0-9")
	if res.StatusCode != http.StatusPartialContent || len(b) != 10 || res.Header.Get("Content-Range") != "bytes 0-9/6778" {
		t.Errorf("range: %d %d %q", res.StatusCode, len(b), res.Header.Get("Content-Range"))
	}
	if res, _ := w.get(t, w.ann, u.Media[0].URL, "If-None-Match", res.Header.Get("ETag")); res.StatusCode != http.StatusNotModified {
		t.Errorf("etag: %d", res.StatusCode)
	}
	res, b = w.get(t, w.ann, "/api/unfurl/"+u.ID)
	if res.StatusCode != 200 || !strings.Contains(b, `"id":"`+u.ID+`"`) {
		t.Errorf("get by id: %d %s", res.StatusCode, b)
	}

	// Bob has no board that shows it.
	for _, p := range []string{u.Media[0].URL, u.Icon, "/api/unfurl/" + u.ID, "/api/unfurl/" + u.ID + "?board=" + w.annBoard, "/api/unfurl/" + u.ID + "?board=" + w.bobBoard} {
		if res, _ := w.get(t, w.bob, p); res.StatusCode != http.StatusNotFound {
			t.Errorf("bob %s: %d", p, res.StatusCode)
		}
		want := http.StatusUnauthorized
		if strings.HasPrefix(p, "/u/") {
			want = http.StatusNotFound
		}
		if res, _ := w.get(t, w.anonClient, p); res.StatusCode != want {
			t.Errorf("anonymous %s: %d", p, res.StatusCode)
		}
	}
	if res, _ := w.get(t, w.bob, "/u/aaaaaaaaaaaaaaaa"); res.StatusCode != 404 {
		t.Errorf("unknown asset: %d", res.StatusCode)
	}
	if res, _ := w.get(t, w.bob, "/u/AAAA"); res.StatusCode != 404 {
		t.Errorf("junk asset id: %d", res.StatusCode)
	}

	// Once Bob's board snapshot references it (doc_refs), he can see it.
	if _, err := w.s.App.DB.W.Exec(`INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, 'unfurl', ?)`, w.bobBoard, u.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{u.Media[0].URL, "/api/unfurl/" + u.ID, "/api/unfurl/" + u.ID + "?board=" + w.bobBoard} {
		if res, _ := w.get(t, w.bob, p); res.StatusCode != 200 {
			t.Errorf("bob via doc_refs %s: %d", p, res.StatusCode)
		}
	}
	// The board hint must be a board that shows it.
	if res, _ := w.get(t, w.bob, "/api/unfurl/"+u.ID+"?board="+w.annBoard); res.StatusCode != 404 {
		t.Errorf("bob with ann's board as hint: %d", res.StatusCode)
	}
}

func TestUnfurlRequestGrantsTheBoard(t *testing.T) {
	w := newWorld(t)
	_, u, _ := w.post(t, w.ann, body("https://www.instagram.com/p/DUtJS9QEt0z/", w.annBoard))
	if u.ID == "" || u.Author != "NASA" || len(u.Media) != 1 {
		t.Fatalf("%+v", u)
	}
	if res, _ := w.get(t, w.bob, u.Media[0].URL); res.StatusCode != 404 {
		t.Fatalf("bob before: %d", res.StatusCode)
	}
	// Bob unfurls the same link for his own board: no snapshot yet, but the
	// request itself lets his board (and so him) see it.
	res, again, raw := w.post(t, w.bob, body("https://instagram.com/p/DUtJS9QEt0z", w.bobBoard))
	if res.StatusCode != 200 || again.ID != u.ID {
		t.Fatalf("bob post: %d %s", res.StatusCode, raw)
	}
	if res, _ := w.get(t, w.bob, u.Media[0].URL); res.StatusCode != 200 {
		t.Errorf("bob after: %d", res.StatusCode)
	}
}

func TestUnfurlRequests(t *testing.T) {
	w := newWorld(t)
	cases := []struct {
		c      *http.Client
		body   string
		status int
	}{
		{w.bob, body("https://journal.example/field-notes", w.annBoard), http.StatusForbidden},
		{w.ann, body("https://journal.example/field-notes", "nosuchboard00000"), http.StatusNotFound},
		{w.ann, body("javascript:alert(1)", w.annBoard), http.StatusUnprocessableEntity},
		{w.ann, body("", w.annBoard), http.StatusUnprocessableEntity},
		{w.ann, `{"url":"https://journal.example/","board":"` + w.annBoard + `","extra":1}`, http.StatusBadRequest},
		{w.anonClient, body("https://journal.example/field-notes", w.annBoard), http.StatusUnauthorized},
	}
	for _, c := range cases {
		res, _, raw := w.post(t, c.c, c.body)
		if res.StatusCode != c.status || !strings.Contains(raw, `"error"`) {
			t.Errorf("%s: %d %s", c.body, res.StatusCode, raw)
		}
	}

	// A generic page: the SVG og:image is refused, the other two re-hosted.
	_, u, _ := w.post(t, w.ann, body("https://journal.example/field-notes", w.annBoard))
	if u.Provider != "web" || u.Title != "Field notes: tide pools at dusk" || len(u.Media) != 2 || u.Embed != nil || u.Icon == "" {
		t.Fatalf("%+v", u)
	}
	for _, m := range u.Media {
		res, _ := w.get(t, w.ann, m.URL)
		if ct := res.Header.Get("Content-Type"); ct != "image/png" && ct != "image/jpeg" {
			t.Errorf("%s served as %q", m.URL, ct)
		}
	}
	// Unreachable: still a card, with no media.
	res, u, raw := w.post(t, w.ann, body("https://gone.example/notes/a-quiet-place", w.annBoard))
	if res.StatusCode != 200 || u.ID == "" || u.Title != "a quiet place" || u.SiteName != "gone.example" || len(u.Media) != 0 || u.Media == nil {
		t.Errorf("unreachable: %d %s", res.StatusCode, raw)
	}
	// YouTube: maxres 404s in the fixtures, so hqdefault is used.
	_, u, _ = w.post(t, w.ann, body("https://youtu.be/dQw4w9WgXcQ?t=43", w.annBoard))
	if u.Provider != "youtube" || len(u.Media) != 1 || u.Media[0].W != 640 || !strings.Contains(u.Embed.Src, "start=43") || u.Embed.Aspect < 1.7 {
		t.Errorf("youtube %+v %+v", u, u.Embed)
	}
}

// counting wraps a getter and counts the page fetches.
type counting struct {
	g     unfurl.Getter
	pages atomic.Int32
	fail  atomic.Bool
}

func (c *counting) Get(ctx context.Context, r netguard.Request) (*netguard.Response, error) {
	if strings.Contains(r.URL, "journal.example/field-notes") {
		c.pages.Add(1)
		if c.fail.Load() {
			return nil, errors.New("down")
		}
	}
	return c.g.Get(ctx, r)
}

func TestCacheTTL(t *testing.T) {
	w := newWorld(t)
	fg, err := unfurl.LoadFixtures(fixtureDir(t))
	if err != nil {
		t.Fatal(err)
	}
	g := &counting{g: fg}
	now := time.UnixMilli(1_800_000_000_000)
	svc := unfurl.New(unfurl.Deps{DB: w.s.App.DB, Log: w.s.App.Log, Access: w.s.App.Access, Cfg: w.s.App.Cfg, Getter: g,
		Now: func() time.Time { return now }})
	tg, _ := unfurl.Classify("https://journal.example/field-notes")
	ctx := context.Background()
	at := func(d time.Duration, force bool) *unfurl.Row {
		t.Helper()
		now = time.UnixMilli(1_800_000_000_000).Add(d)
		r, err := svc.Unfurl(ctx, tg, w.annID, force)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	first := at(0, false)
	assets, _ := svc.Store().Assets(ctx, first.ID)
	if g.pages.Load() != 1 || first.Status != unfurl.StatusOK || len(assets) != 3 {
		t.Fatalf("first: %d fetches, %+v, %d assets", g.pages.Load(), first, len(assets))
	}
	at(6*24*time.Hour, false)
	if g.pages.Load() != 1 {
		t.Errorf("refetched inside the TTL: %d", g.pages.Load())
	}
	r := at(unfurl.TTL+time.Minute, false)
	if g.pages.Load() != 2 || r.ID != first.ID {
		t.Errorf("not refetched after the TTL: %d, id %s", g.pages.Load(), r.ID)
	}
	// Same bytes: the assets keep their ids, so cached cards stay valid.
	if r.Data.Media[0].URL != first.Data.Media[0].URL {
		t.Errorf("asset id changed on refresh: %s -> %s", first.Data.Media[0].URL, r.Data.Media[0].URL)
	}
	again, _ := svc.Store().Assets(ctx, first.ID)
	if len(again) != 3 {
		t.Errorf("%d assets after refresh", len(again))
	}
	at(unfurl.TTL+2*time.Minute, true)
	if g.pages.Load() != 3 {
		t.Errorf("refresh did not refetch: %d", g.pages.Load())
	}
	// A failed refresh keeps the last good preview and retries in an hour.
	g.fail.Store(true)
	r = at(2*unfurl.TTL+3*time.Minute, false)
	if g.pages.Load() != 4 || r.Status != unfurl.StatusOK || r.Data.Title != first.Data.Title {
		t.Errorf("failed refresh: %d %+v", g.pages.Load(), r)
	}
	at(2*unfurl.TTL+30*time.Minute, false)
	if g.pages.Load() != 4 {
		t.Errorf("retried before the hour: %d", g.pages.Load())
	}
	at(2*unfurl.TTL+3*time.Minute+unfurl.FailedTTL+time.Second, false)
	if g.pages.Load() != 5 {
		t.Errorf("no retry after the hour: %d", g.pages.Load())
	}
}

func TestRateLimit(t *testing.T) {
	w := newWorld(t)
	fg, _ := unfurl.LoadFixtures(fixtureDir(t))
	svc := unfurl.New(unfurl.Deps{DB: w.s.App.DB, Log: w.s.App.Log, Access: w.s.App.Access, Cfg: w.s.App.Cfg, Getter: fg,
		Limit: ratelimit.New(1, time.Hour, 1)})
	ctx := context.Background()
	a, _ := unfurl.Classify("https://plain.example/")
	b, _ := unfurl.Classify("https://journal.example/field-notes")
	if _, err := svc.Unfurl(ctx, a, w.annID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Unfurl(ctx, a, w.annID, false); err != nil {
		t.Errorf("a cache hit was limited: %v", err)
	}
	if _, err := svc.Unfurl(ctx, b, w.annID, false); !errors.Is(err, unfurl.ErrLimited) {
		t.Errorf("second fetch: %v", err)
	}
	if _, err := svc.Unfurl(ctx, b, w.bobID, false); err != nil {
		t.Errorf("another user was limited: %v", err)
	}
}

// A view-link guest (anonymous or signed in with no role of their own)
// sees the previews on the board their link is for, through
// access.ResolveRequest, and nothing else.
func TestUnfurlViewLinkGuest(t *testing.T) {
	w := newWorld(t)
	_, u, raw := w.post(t, w.ann, body("https://x.com/NASA/status/2041707173428748594", w.annBoard))
	if u.ID == "" {
		t.Fatalf("post: %s", raw)
	}
	ctx := context.Background()
	open := func(c *http.Client, board string) {
		t.Helper()
		_, token, err := w.s.App.Share.Store().CreateLink(ctx, board, "view", "", nil, accounts.AuditEntry{})
		if err != nil {
			t.Fatal(err)
		}
		if res, _ := w.get(t, c, "/s/"+token); res.StatusCode != http.StatusSeeOther {
			t.Fatalf("open link: %d", res.StatusCode)
		}
	}
	guest := w.s.Client()
	open(guest, w.annBoard)
	signedGuest := w.s.SignIn(t, w.s.CreateUser(t, "cy", auth.RoleUser).ID)
	open(signedGuest, w.annBoard)
	wrong := w.s.Client()
	open(wrong, w.bobBoard)
	paths := []string{u.Media[0].URL, u.Icon, "/api/unfurl/" + u.ID, "/api/unfurl/" + u.ID + "?board=" + w.annBoard}
	for _, p := range paths {
		for name, c := range map[string]*http.Client{"guest": guest, "signed-in guest": signedGuest} {
			if res, _ := w.get(t, c, p); res.StatusCode != 200 {
				t.Errorf("%s %s: %d", name, p, res.StatusCode)
			}
		}
		if res, _ := w.get(t, wrong, p); res.StatusCode != http.StatusNotFound {
			t.Errorf("other board's guest %s: %d", p, res.StatusCode)
		}
	}
}

func TestUnfurlMultiMedia(t *testing.T) {
	w := newWorld(t)
	// X: four photos from the syndication endpoint, each re-hosted.
	res, u, raw := w.post(t, w.ann, body("https://x.com/SpaceX/status/2125342179216261600", w.annBoard))
	if res.StatusCode != 200 || len(u.Media) != 4 {
		t.Fatalf("x: %d %s", res.StatusCode, raw)
	}
	seen := map[string]bool{}
	for i, m := range u.Media {
		if m.Kind != "image" || !strings.HasPrefix(m.URL, "/u/") || seen[m.URL] || m.W == 0 {
			t.Errorf("x media %d: %+v", i, m)
		}
		seen[m.URL] = true
	}
	if want := [][2]int{{400, 600}, {400, 600}, {600, 400}, {600, 400}}; u.Media[0].W != want[0][0] || u.Media[2].H != want[2][1] {
		t.Errorf("sizes from the files: %+v", u.Media)
	}

	// Instagram: a six-picture carousel; its video child (no mp4 in the page)
	// keeps its poster and stays a video, for the live embed to play.
	res, u, raw = w.post(t, w.ann, body("https://www.instagram.com/p/DLoomSide6x/", w.annBoard))
	if res.StatusCode != 200 || len(u.Media) != 6 {
		t.Fatalf("instagram: %d %s", res.StatusCode, raw)
	}
	for i, m := range u.Media {
		if i == 2 {
			if m.Kind != "video" || m.URL != "" || !strings.HasPrefix(m.Poster, "/u/") || m.W != 1080 {
				t.Errorf("video tile: %+v", m)
			}
			continue
		}
		if m.Kind != "image" || !strings.HasPrefix(m.URL, "/u/") {
			t.Errorf("instagram media %d: %+v", i, m)
		}
	}
	if u.Thumb != u.Media[0].URL || u.Embed == nil {
		t.Errorf("thumb %q embed %+v", u.Thumb, u.Embed)
	}
	if res, _ := w.get(t, w.ann, u.Media[2].Poster); res.StatusCode != 200 {
		t.Errorf("poster: %d", res.StatusCode)
	}
}
