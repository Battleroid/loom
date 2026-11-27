package unfurl_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Battleroid/loom/internal/ratelimit"
	"github.com/Battleroid/loom/internal/unfurl"
)

// The purge's Collect deletes a preview no board shows while a POST
// /api/unfurl for the same URL is reusing it (found it fresh, or is
// refetching it under the same id). The POST must still answer 200 with a
// preview whose row and assets exist, never a 500 from the board link's
// foreign key or a card pointing at deleted assets.
func TestCollectRacesUnfurlRequest(t *testing.T) {
	w := newWorld(t)
	svc := w.s.App.Unfurl
	svc.SetLimit(ratelimit.New(1_000_000, time.Second, 1_000_000))
	ctx := context.Background()
	const raw = "https://journal.example/field-notes"
	tg, err := unfurl.Classify(raw)
	if err != nil {
		t.Fatal(err)
	}
	db := w.s.App.DB

	// plant stores a real preview for the URL that no board shows: fresh,
	// or expired so the POST refetches it under the same id.
	plant := func(expired bool) string {
		row, err := svc.Unfurl(ctx, tg, w.annID, true)
		if err != nil {
			t.Fatal(err)
		}
		exp := time.Now().Add(time.Hour)
		if expired {
			exp = time.Now().Add(-time.Hour)
		}
		if err := svc.Store().SetExpiry(ctx, row.ID, exp); err != nil {
			t.Fatal(err)
		}
		return row.ID
	}

	rounds := 150
	if testing.Short() {
		rounds = 40
	}
	for i := range rounds {
		id := plant(i%2 == 1)
		var wg sync.WaitGroup
		var res *http.Response
		var u unfurl.Unfurl
		var b string
		wg.Add(2)
		start := make(chan struct{})
		go func() {
			defer wg.Done()
			<-start
			req := w.s.Request(t, "POST", "/api/unfurl", strings.NewReader(body(raw, w.annBoard)))
			req.Header.Set("Content-Type", "application/json")
			var err error
			res, err = w.ann.Do(req)
			if err != nil {
				return
			}
			defer func() { _ = res.Body.Close() }()
			rb, _ := io.ReadAll(res.Body)
			b = string(rb)
			_ = json.Unmarshal([]byte(b), &u)
		}()
		go func() {
			defer wg.Done()
			<-start
			if _, err := svc.Collect(ctx, []string{id}); err != nil {
				t.Errorf("collect: %v", err)
			}
		}()
		close(start)
		wg.Wait()
		if res == nil || res.StatusCode != 200 {
			code := 0
			if res != nil {
				code = res.StatusCode
			}
			t.Fatalf("round %d: POST %d %s", i, code, b)
		}
		row, err := svc.Store().ByID(ctx, u.ID)
		if err != nil || row == nil {
			t.Fatalf("round %d: the answered preview %s is gone (%v)", i, u.ID, err)
		}
		for _, m := range u.Media {
			aid := strings.TrimPrefix(m.URL, "/u/")
			a, err := svc.Store().Asset(ctx, aid)
			if err != nil || a == nil || a.UnfurlID != u.ID {
				t.Fatalf("round %d: preview %s points at a missing asset %s (%v)", i, u.ID, aid, err)
			}
			if r, _ := w.get(t, w.ann, m.URL); r.StatusCode != 200 {
				t.Fatalf("round %d: asset %s: %d", i, aid, r.StatusCode)
			}
		}
		// Unlink the board again, as its purge would, for the next round.
		if err := db.Tx(ctx, func(tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `DELETE FROM unfurl_boards`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}
