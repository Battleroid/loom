package syncclient

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const bearer = "0123abcd"

type call struct {
	Method, Path, Auth, Body string
}

func stub(t *testing.T, h func(w http.ResponseWriter, r *http.Request, body string)) (*Client, *[]call) {
	t.Helper()
	var (
		mu    sync.Mutex
		calls []call
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), string(b)})
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+bearer {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h(w, r, string(b))
	}))
	t.Cleanup(srv.Close)
	return New(srv.URL+"/", bearer, srv.Client()), &calls
}

func TestFlushAndKick(t *testing.T) {
	c, calls := stub(t, func(w http.ResponseWriter, r *http.Request, body string) { w.WriteHeader(http.StatusNoContent) })
	ctx := context.Background()
	if err := c.Flush(ctx, "aaaabbbbccccdddd"); err != nil {
		t.Fatal(err)
	}
	if err := c.Kick(ctx, "aaaabbbbccccdddd", Kick{UserID: "u1", NewRole: "viewer"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Kick(ctx, "b", Kick{All: true}); err != nil {
		t.Fatal(err)
	}
	if err := c.Kick(ctx, "b", Kick{}); err == nil {
		t.Error("empty kick accepted")
	}
	got := *calls
	if len(got) != 3 {
		t.Fatalf("calls %+v", got)
	}
	if got[0].Method != "POST" || got[0].Path != "/internal/docs/aaaabbbbccccdddd/flush" || got[0].Auth != "Bearer "+bearer {
		t.Errorf("flush %+v", got[0])
	}
	if got[1].Path != "/internal/docs/aaaabbbbccccdddd/kick" || got[1].Body != `{"userId":"u1","newRole":"viewer"}` {
		t.Errorf("kick %+v", got[1])
	}
	if got[2].Body != `{"all":true}` {
		t.Errorf("kick all %+v", got[2])
	}
}

func TestEncodeAndProject(t *testing.T) {
	c, _ := stub(t, func(w http.ResponseWriter, r *http.Request, body string) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/internal/encode":
			var in struct{ Projection map[string]any }
			if err := json.Unmarshal([]byte(body), &in); err != nil || in.Projection["schema"] != float64(1) {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"state":"`+base64.StdEncoding.EncodeToString([]byte{1, 2, 3})+`"}`)
		case "/internal/project":
			var in struct{ State string }
			_ = json.Unmarshal([]byte(body), &in)
			if b, _ := base64.StdEncoding.DecodeString(in.State); string(b) != "\x01\x02\x03" {
				w.WriteHeader(400)
				return
			}
			_, _ = io.WriteString(w, `{"projection":{"schema":1,"nodes":{}},"refs":{"media":["m1"],"unfurls":[]}}`)
		default:
			w.WriteHeader(404)
		}
	})
	ctx := context.Background()
	state, err := c.Encode(ctx, json.RawMessage(`{"schema":1,"meta":{},"nodes":{},"edges":{}}`))
	if err != nil || string(state) != "\x01\x02\x03" {
		t.Fatalf("encode %v %v", state, err)
	}
	proj, refs, err := c.Project(ctx, state)
	if err != nil || !strings.Contains(string(proj), `"schema":1`) || len(refs.Media) != 1 || refs.Media[0] != "m1" {
		t.Fatalf("project %s %+v %v", proj, refs, err)
	}
}

func TestErrors(t *testing.T) {
	c, _ := stub(t, func(w http.ResponseWriter, r *http.Request, body string) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "down")
	})
	err := c.Flush(context.Background(), "b")
	var se *Error
	if !errors.As(err, &se) || se.Status != http.StatusBadGateway || se.Body != "down" {
		t.Fatalf("err %v", err)
	}
	wrong := New(strings.TrimSuffix(c.base, "/"), "nope", c.http)
	if err := wrong.Flush(context.Background(), "b"); !errors.As(err, &se) || se.Status != 401 {
		t.Errorf("bad bearer: %v", err)
	}
	if err := c.Healthy(context.Background()); err == nil {
		t.Error("healthy while failing")
	}
}
