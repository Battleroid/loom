package unfurl_test

// Regression tests for the security review's unfurl finding C3: re-hosted
// assets count toward the board's quota, and previews no board uses are
// collected.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/accounts"
	"github.com/Battleroid/loom/internal/auth"
	"github.com/Battleroid/loom/internal/boards"
	"github.com/Battleroid/loom/internal/testutil"
)

const xPost = "https://x.com/NASA/status/2041707173428748594"

// C3: a board whose quota is spent gets previews without re-hosted assets,
// and the preview's assets count toward the media quota.
func TestSecC3UnfurlAssetsCountTowardQuota(t *testing.T) {
	s := testutil.NewServer(t, testutil.Env("UNFURL_FIXTURES", fixtureDir(t)), testutil.Env("MAX_BOARD_BYTES", "9000"), testutil.Env("MAX_UPLOAD", "9000"))
	ann := s.CreateUser(t, "ann", auth.RoleUser)
	c := s.SignIn(t, ann.ID)
	bs := boards.NewStore(s.App.DB)
	p, _ := bs.CreateProject(context.Background(), ann.ID, "p", accounts.AuditEntry{})
	full, _ := bs.CreateBoard(context.Background(), p.ID, ann.ID, "full", accounts.AuditEntry{})
	w := &world{s: s}

	// Fill the board with media first: 8 KB of a 9 KB quota.
	req := s.Request(t, "POST", "/api/boards/"+full.ID+"/media", strings.NewReader(strings.Repeat("x", 8000)))
	req.Header.Set("X-Filename", "pad.txt")
	if res, b := testutil.Do(t, c, req); res.StatusCode != 201 {
		t.Fatalf("pad upload: %d %s", res.StatusCode, b)
	}
	res, u, raw := w.post(t, c, body(xPost, full.ID))
	if res.StatusCode != 200 {
		t.Fatalf("unfurl: %d %s", res.StatusCode, raw)
	}
	if len(u.Media) != 0 || u.Thumb != "" {
		t.Fatalf("a full board's preview re-hosted %d media (thumb %q)", len(u.Media), u.Thumb)
	}
	var n int
	_ = s.App.DB.R.QueryRow(`SELECT count(*) FROM unfurl_assets WHERE unfurl_id = ?`, u.ID).Scan(&n)
	if n > 1 { // at most the favicon fits in what is left
		t.Fatalf("%d assets stored for a full board", n)
	}

	// An empty board gets the image; the preview's bytes then count on it.
	other, _ := bs.CreateBoard(context.Background(), p.ID, ann.ID, "other", accounts.AuditEntry{})
	res, u, raw = w.post(t, c, body(xPost, other.ID))
	if res.StatusCode != 200 {
		t.Fatalf("unfurl: %d %s", res.StatusCode, raw)
	}
	if u.Author != "NASA" {
		t.Fatalf("preview: %+v", u)
	}
	_, u, _ = w.post(t, c, map2body(xPost, other.ID, true))
	if len(u.Media) != 1 {
		t.Fatalf("an empty board's refresh: %d media", len(u.Media))
	}
	req = s.Request(t, "POST", "/api/boards/"+other.ID+"/media", strings.NewReader(strings.Repeat("y", 8000)))
	req.Header.Set("X-Filename", "pad.txt")
	if res, _ := testutil.Do(t, c, req); res.StatusCode != 413 {
		t.Fatalf("an upload past media + preview bytes: %d", res.StatusCode)
	}
}

func map2body(url, board string, refresh bool) string {
	if refresh {
		return `{"url":"` + url + `","board":"` + board + `","refresh":true}`
	}
	return body(url, board)
}

// C3: a preview that no snapshot references and no recent request pins is
// marked, and deleted with its files after the grace periods; one still
// referenced, or pinned by a soft-deleted board, is kept.
func TestSecC3UnfurlGC(t *testing.T) {
	// A sidecar whose flush works (the sweep flushes the requesting boards).
	var flushes atomic.Int32
	side := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/flush") {
			flushes.Add(1)
		}
		rw.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(side.Close)
	w := newWorldWith(t, testutil.Env("SYNC_INTERNAL_URL", side.URL))
	db := w.s.App.DB.W
	svc := w.s.App.Unfurl
	ctx := context.Background()
	_, gone, _ := w.post(t, w.ann, body(xPost, w.annBoard))
	_, kept, _ := w.post(t, w.ann, body("https://www.youtube.com/watch?v=dQw4w9WgXcQ", w.annBoard2))
	_, parked, _ := w.post(t, w.bob, body("https://www.instagram.com/p/C1a2b3c4d5e/", w.bobBoard))
	if gone.ID == "" || kept.ID == "" || parked.ID == "" || gone.ID == kept.ID {
		t.Fatalf("setup: %q %q %q", gone.ID, kept.ID, parked.ID)
	}
	var asset string
	_ = db.QueryRow(`SELECT id FROM unfurl_assets WHERE unfurl_id = ? LIMIT 1`, gone.ID).Scan(&asset)
	file := filepath.Join(w.s.App.Cfg.FilesDir, "unfurl", asset[:2], asset)
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}

	// Two days ago the links were requested; a snapshot since lists only kept.
	old := time.Now().Add(-48 * time.Hour).UnixMilli()
	now := time.Now().UnixMilli()
	for _, q := range []string{`UPDATE unfurls SET created_at = ?`, `UPDATE unfurl_boards SET added_at = ?`} {
		if _, err := db.Exec(q, old); err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range []string{w.annBoard, w.annBoard2, w.bobBoard} {
		if _, err := db.Exec(`INSERT INTO board_docs (board_id, snapshot, projection_json, snapshot_at, updated_at) VALUES (?, x'00', '{}', ?, ?)
			ON CONFLICT (board_id) DO UPDATE SET snapshot_at = excluded.snapshot_at`, b, now, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO doc_refs (board_id, kind, ref_id) VALUES (?, 'unfurl', ?)`, w.annBoard2, kept.ID); err != nil {
		t.Fatal(err)
	}
	// bob's board was soft-deleted: its preview waits for the purge.
	if _, err := db.Exec(`UPDATE boards SET deleted_at = ? WHERE id = ?`, now, w.bobBoard); err != nil {
		t.Fatal(err)
	}

	st, err := svc.Sweep(ctx)
	if err != nil || st.Orphaned != 1 || st.Deleted != 0 {
		t.Fatalf("first sweep: %+v %v", st, err)
	}
	var orphaned int
	_ = db.QueryRow(`SELECT count(*) FROM unfurls WHERE orphaned_at IS NOT NULL`).Scan(&orphaned)
	if orphaned != 1 {
		t.Fatalf("%d orphaned", orphaned)
	}
	// Still in its grace period.
	if st, _ := svc.Sweep(ctx); st.Deleted != 0 {
		t.Fatal("deleted within the grace period")
	}
	if _, err := db.Exec(`UPDATE unfurls SET orphaned_at = ? WHERE orphaned_at IS NOT NULL`, time.Now().Add(-8*24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	st, err = svc.Sweep(ctx)
	if err != nil || st.Deleted != 1 || flushes.Load() == 0 {
		t.Fatalf("late sweep: %+v %v, %d flushes", st, err, flushes.Load())
	}
	var left []string
	rows, _ := db.Query(`SELECT id FROM unfurls ORDER BY id`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	_ = rows.Close()
	if len(left) != 2 || contains(left, gone.ID) || !contains(left, kept.ID) || !contains(left, parked.ID) {
		t.Fatalf("left %v (gone %s kept %s parked %s)", left, gone.ID, kept.ID, parked.ID)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the asset file is still there: %v", err)
	}
	// A preview that comes back into use is revived.
	if _, err := db.Exec(`UPDATE unfurls SET orphaned_at = 1 WHERE id = ?`, kept.ID); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.Sweep(ctx); st.Revived != 1 {
		t.Fatalf("revive: %+v", st)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
