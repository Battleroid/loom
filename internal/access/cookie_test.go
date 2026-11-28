package access

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// roundTrip carries the cookies a response set into a new request.
func roundTrip(w *httptest.ResponseRecorder, path string) *http.Request {
	r := httptest.NewRequest("GET", path, nil)
	for _, c := range w.Result().Cookies() {
		if strings.HasPrefix(path, c.Path) {
			r.AddCookie(c)
		}
	}
	return r
}

func TestViewCookie(t *testing.T) {
	vc, err := NewViewCookie([]byte(strings.Repeat("k", 32)), true)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if err := vc.Add(w, httptest.NewRequest("GET", "/s/x", nil), ViewLink{LinkID: "link1", BoardID: "boardA", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	cs := w.Result().Cookies()
	if len(cs) != len(ViewCookiePaths) {
		t.Fatalf("%d cookies", len(cs))
	}
	for i, c := range cs {
		if c.Name != ViewCookieName || c.Path != ViewCookiePaths[i] || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge <= 0 {
			t.Errorf("cookie %+v", c)
		}
	}
	r := roundTrip(w, "/b/boardA")
	if g := vc.Grant(r, "boardA"); g == nil || g.LinkID != "link1" {
		t.Errorf("grant %+v", g)
	}
	if g := vc.Grant(r, "boardB"); g != nil {
		t.Errorf("other board %+v", g)
	}
	// A second link adds; the same board replaces.
	w2 := httptest.NewRecorder()
	_ = vc.Add(w2, roundTrip(w, "/s/y"), ViewLink{LinkID: "link2", BoardID: "boardB"})
	w3 := httptest.NewRecorder()
	_ = vc.Add(w3, roundTrip(w2, "/s/z"), ViewLink{LinkID: "link3", BoardID: "boardA"})
	r = roundTrip(w3, "/api/boards/boardA/ticket")
	if a, b := vc.Grant(r, "boardA"), vc.Grant(r, "boardB"); a == nil || a.LinkID != "link3" || b == nil || b.LinkID != "link2" {
		t.Errorf("grants %+v %+v", a, b)
	}
	// Another key, or a tampered value, opens nothing.
	other, _ := NewViewCookie([]byte(strings.Repeat("j", 32)), true)
	if g := other.Grant(r, "boardA"); g != nil {
		t.Error("opened with another key")
	}
	c, _ := r.Cookie(ViewCookieName)
	bad := httptest.NewRequest("GET", "/b/boardA", nil)
	bad.AddCookie(&http.Cookie{Name: ViewCookieName, Value: c.Value[:len(c.Value)-2] + "AA"})
	if g := vc.Grant(bad, "boardA"); g != nil {
		t.Error("tampered cookie opened")
	}
	// At most maxGrants boards, newest kept.
	ww := w3
	for i := range maxGrants + 5 {
		next := httptest.NewRecorder()
		vc.WithClock(func() time.Time { return time.Now().Add(time.Duration(i+1) * time.Second) })
		_ = vc.Add(next, roundTrip(ww, "/s/n"), ViewLink{LinkID: fmt.Sprint("l", i), BoardID: fmt.Sprint("b", i)})
		ww = next
	}
	r = roundTrip(ww, "/b/x")
	if g := vc.Grant(r, fmt.Sprint("b", maxGrants+4)); g == nil {
		t.Error("newest grant dropped")
	}
	if g := vc.Grant(r, "boardA"); g != nil {
		t.Error("oldest grant kept")
	}
	// Clear expires every path.
	wc := httptest.NewRecorder()
	vc.Clear(wc)
	for _, c := range wc.Result().Cookies() {
		if c.MaxAge >= 0 {
			t.Errorf("clear %+v", c)
		}
	}
}

// Remove drops one board's grant on every path, keeps the others, writes
// nothing when there is no such grant, and clears the cookie once the last
// grant is gone.
func TestViewCookieRemove(t *testing.T) {
	vc, err := NewViewCookie([]byte(strings.Repeat("k", 32)), true)
	if err != nil {
		t.Fatal(err)
	}
	w1 := httptest.NewRecorder()
	_ = vc.Add(w1, httptest.NewRequest("GET", "/s/a", nil), ViewLink{LinkID: "la", BoardID: "boardA"})
	w2 := httptest.NewRecorder()
	_ = vc.Add(w2, roundTrip(w1, "/s/b"), ViewLink{LinkID: "lb", BoardID: "boardB"})

	none := httptest.NewRecorder()
	if err := vc.Remove(none, roundTrip(w2, "/s/c"), "boardC"); err != nil || len(none.Result().Cookies()) != 0 {
		t.Errorf("no grant for the board: %v, %d cookies written", err, len(none.Result().Cookies()))
	}
	w3 := httptest.NewRecorder()
	if err := vc.Remove(w3, roundTrip(w2, "/s/e"), "boardA"); err != nil {
		t.Fatal(err)
	}
	if cs := w3.Result().Cookies(); len(cs) != len(ViewCookiePaths) {
		t.Fatalf("%d cookies, want one per path", len(cs))
	}
	for _, p := range []string{"/b/boardA", "/api/boards/boardA/ticket", "/s/x"} {
		r := roundTrip(w3, p)
		if g := vc.Grant(r, "boardA"); g != nil {
			t.Errorf("%s: removed grant still there", p)
		}
		if g := vc.Grant(r, "boardB"); g == nil || g.LinkID != "lb" {
			t.Errorf("%s: other grant lost: %+v", p, g)
		}
	}
	w4 := httptest.NewRecorder()
	if err := vc.Remove(w4, roundTrip(w3, "/s/e"), "boardB"); err != nil {
		t.Fatal(err)
	}
	cs := w4.Result().Cookies()
	if len(cs) != len(ViewCookiePaths) {
		t.Fatalf("last grant: %d cookies", len(cs))
	}
	for _, c := range cs {
		if c.MaxAge >= 0 {
			t.Errorf("last grant removed, cookie kept: %+v", c)
		}
	}
}
