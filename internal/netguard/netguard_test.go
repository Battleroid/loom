package netguard

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheckAddr(t *testing.T) {
	refused := []string{
		"127.0.0.1", "127.255.0.9", "10.0.0.1", "172.16.5.4", "172.31.255.255", "192.168.1.5",
		"169.254.169.254", "169.254.0.1", "100.64.0.1", "100.127.255.254", "0.0.0.0", "0.1.2.3",
		"224.0.0.1", "239.1.1.1", "255.255.255.255", "240.0.0.1", "198.18.0.1", "192.0.2.1",
		"::", "::1", "fe80::1", "fc00::1", "fd12:3456::1", "ff02::1", "fec0::1",
		"::ffff:127.0.0.1", "::ffff:10.0.0.1", "::ffff:169.254.169.254", // IPv4-mapped
		"::127.0.0.1", "::10.0.0.1", // IPv4-compatible
		"64:ff9b::7f00:1", "64:ff9b::a00:1", "64:ff9b::808:808", "64:ff9b:1::a00:1", // NAT64
		"::ffff:0:7f00:1", "::ffff:0:a00:1", // IPv4-translated
		"2002:7f00:1::1", "2002:a00:1::", "2002:c0a8:101::1", // 6to4 of private v4
		"2001:db8::1", "2001::1", "100::1",
	}
	for _, s := range refused {
		if err := CheckAddr(netip.MustParseAddr(s)); !errors.Is(err, ErrBlocked) {
			t.Errorf("%s: got %v, want blocked", s, err)
		}
	}
	allowed := []string{"93.184.216.34", "8.8.8.8", "1.1.1.1", "142.250.80.46", "100.128.0.1", "172.32.0.1",
		"2606:4700::1111", "2a00:1450:4001::200e", "::ffff:8.8.8.8", "2002:808:808::1"}
	for _, s := range allowed {
		if err := CheckAddr(netip.MustParseAddr(s)); err != nil {
			t.Errorf("%s: got %v, want allowed", s, err)
		}
	}
}

func TestParseLegacyIPv4(t *testing.T) {
	cases := map[string]string{
		"127.1": "127.0.0.1", "127.0.1": "127.0.0.1", "2130706433": "127.0.0.1", "0x7f.1": "127.0.0.1",
		"0177.0.0.1": "127.0.0.1", "0x7f000001": "127.0.0.1", "10.1": "10.0.0.1", "192.168.257": "192.168.1.1",
		"017700000001": "127.0.0.1", "0": "0.0.0.0",
	}
	for in, want := range cases {
		got, ok := ParseLegacyIPv4(in)
		if !ok || got.String() != want {
			t.Errorf("%s: got %v %v, want %s", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "example.com", "1.2.3.4.5", "256.1.1.1", "1.2.3.256", "0x", "1..2", "127.1.", "08"} {
		if a, ok := ParseLegacyIPv4(bad); ok {
			t.Errorf("%q parsed as %v", bad, a)
		}
	}
}

// fakeNet resolves names from a table and points every allowed dial at one
// local test server, so the real checks run without the network.
type fakeNet struct {
	names  map[string][]netip.Addr
	target string // host:port of the httptest server
	dials  atomic.Int32
	dialed atomic.Value // last address dialed
}

func (f *fakeNet) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := f.names[host]; ok {
		return a, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func (f *fakeNet) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	f.dials.Add(1)
	f.dialed.Store(addr)
	var d net.Dialer
	return d.DialContext(ctx, network, f.target)
}

func newFake(t *testing.T, h http.Handler) (*fakeNet, *Client) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	f := &fakeNet{target: strings.TrimPrefix(srv.URL, "http://"), names: map[string][]netip.Addr{
		"public.example":   {netip.MustParseAddr("93.184.216.34")},
		"public2.example":  {netip.MustParseAddr("2606:4700::1111")},
		"private.example":  {netip.MustParseAddr("10.0.0.7")},
		"mixed.example":    {netip.MustParseAddr("192.168.0.2"), netip.MustParseAddr("127.0.0.1")},
		"metadata.example": {netip.MustParseAddr("169.254.169.254")},
		"mapped.example":   {netip.MustParseAddr("::ffff:10.0.0.1")},
	}}
	return f, New(Options{Resolver: f, Dial: f.dial})
}

func TestRefusedTargets(t *testing.T) {
	f, c := newFake(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	ctx := context.Background()
	cases := map[string]error{
		"http://127.1/":                  ErrBlocked,
		"http://2130706433/":             ErrBlocked,
		"http://0x7f.1/":                 ErrBlocked,
		"http://[::ffff:10.0.0.1]/":      ErrBlocked,
		"http://[::1]/":                  ErrBlocked,
		"http://[64:ff9b::a00:1]/":       ErrBlocked,
		"http://169.254.169.254/latest/": ErrBlocked,
		"http://private.example/":        ErrBlocked,
		"http://mixed.example/":          ErrBlocked,
		"http://metadata.example/":       ErrBlocked,
		"http://mapped.example/":         ErrBlocked,
		"http://public.example:8080/":    ErrPort,
		"https://public.example:22/":     ErrPort,
		"ftp://public.example/":          ErrScheme,
		"file:///etc/passwd":             ErrScheme,
		"http://user:pw@public.example/": ErrCredentials,
	}
	for u, want := range cases {
		_, err := c.Get(ctx, Request{URL: u})
		if !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", u, err, want)
		}
	}
	if n := f.dials.Load(); n != 0 {
		t.Errorf("%d refused targets were dialed", n)
	}
	// The same client does reach a public name.
	res, err := c.Get(ctx, Request{URL: "http://public.example/x"})
	if err != nil || string(res.Body) != "ok" {
		t.Fatalf("public: %v %v", res, err)
	}
	if got := f.dialed.Load(); got != "93.184.216.34:80" {
		t.Errorf("dialed %v", got)
	}
	if _, err := c.Get(ctx, Request{URL: "http://public2.example/"}); err != nil {
		t.Errorf("public v6: %v", err)
	}
	if got := f.dialed.Load(); got != "[2606:4700::1111]:80" {
		t.Errorf("dialed %v", got)
	}
}

// The real dialer's Control refuses a private address even when nothing
// before it did (a resolver that lies after the check, say).
func TestControlRefuses(t *testing.T) {
	for _, a := range []string{"127.0.0.1:80", "10.0.0.1:443", "[::1]:80", "[fe80::1]:80", "8.8.8.8:8080"} {
		if err := control("tcp", a, nil); err == nil {
			t.Errorf("%s: control allowed it", a)
		}
	}
	if err := control("tcp", "8.8.8.8:443", nil); err != nil {
		t.Errorf("public: %v", err)
	}
	// End to end through a real net.Dialer: the socket is refused before connect.
	c := New(Options{Resolver: &fakeNet{names: map[string][]netip.Addr{}}})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	_, err := c.Get(context.Background(), Request{URL: srv.URL})
	if !errors.Is(err, ErrBlocked) && !errors.Is(err, ErrPort) {
		t.Errorf("local test server reached: %v", err)
	}
}

func TestRedirects(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/to-loopback", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1/admin", http.StatusFound)
	})
	mux.HandleFunc("/to-private-name", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://private.example/", http.StatusFound)
	})
	mux.HandleFunc("/to-file", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "file:///etc/passwd", http.StatusFound)
	})
	mux.HandleFunc("/to-port", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://public.example:6379/", http.StatusFound)
	})
	mux.HandleFunc("/hop/", func(w http.ResponseWriter, r *http.Request) {
		var n int
		_, _ = fmt.Sscanf(r.URL.Path, "/hop/%d", &n)
		if n == 0 {
			_, _ = w.Write([]byte("landed"))
			return
		}
		http.Redirect(w, r, fmt.Sprintf("/hop/%d", n-1), http.StatusFound)
	})
	_, c := newFake(t, mux)
	ctx := context.Background()
	for path, want := range map[string]error{"/to-loopback": ErrBlocked, "/to-private-name": ErrBlocked, "/to-file": ErrScheme, "/to-port": ErrPort, "/hop/6": ErrRedirects} {
		if _, err := c.Get(ctx, Request{URL: "http://public.example" + path}); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", path, err, want)
		}
	}
	res, err := c.Get(ctx, Request{URL: "http://public.example/hop/5"})
	if err != nil || string(res.Body) != "landed" {
		t.Fatalf("5 redirects: %v %v", res, err)
	}
	if res.URL.Path != "/hop/0" {
		t.Errorf("final URL %s", res.URL)
	}
}

func TestLimitsAndHeaders(t *testing.T) {
	var ua, cookie atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, MaxHTML+10))
	})
	mux.HandleFunc("/declared", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(MaxImage+1))
		w.WriteHeader(200)
	})
	mux.HandleFunc("/ua", func(w http.ResponseWriter, r *http.Request) {
		ua.Store(r.UserAgent())
		cookie.Store(r.Header.Get("Cookie"))
		http.SetCookie(w, &http.Cookie{Name: "track", Value: "1"})
		_, _ = w.Write([]byte("x"))
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(3 * time.Second):
		}
	})
	mux.HandleFunc("/404", http.NotFound)
	f, _ := newFake(t, mux)
	c := New(Options{Resolver: f, Dial: f.dial, Timeout: 300 * time.Millisecond})
	ctx := context.Background()
	if _, err := c.Get(ctx, Request{URL: "http://public.example/big"}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big: %v", err)
	}
	if _, err := c.Get(ctx, Request{URL: "http://public.example/big", Max: MaxImage}); err != nil {
		t.Errorf("big under the image cap: %v", err)
	}
	if _, err := c.Get(ctx, Request{URL: "http://public.example/declared", Max: MaxImage}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("declared: %v", err)
	}
	if _, err := c.Get(ctx, Request{URL: "http://public.example/404"}); !errors.Is(err, ErrBadStatus) {
		t.Errorf("404: %v", err)
	}
	start := time.Now()
	if _, err := c.Get(ctx, Request{URL: "http://public.example/slow"}); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("slow: %v after %v", err, time.Since(start))
	}
	for range 2 {
		if _, err := c.Get(ctx, Request{URL: "http://public.example/ua"}); err != nil {
			t.Fatal(err)
		}
	}
	if ua.Load() != UserAgent {
		t.Errorf("user agent %q", ua.Load())
	}
	if cookie.Load() != "" {
		t.Errorf("cookie sent back: %q", cookie.Load())
	}
	if _, err := c.Get(ctx, Request{URL: "http://public.example/ua", UserAgent: "facebookexternalhit/1.1"}); err != nil || ua.Load() != "facebookexternalhit/1.1" {
		t.Errorf("override: %v %q", err, ua.Load())
	}
	if New(Options{}).HTTP.Transport.(*http.Transport).Proxy != nil {
		t.Error("the transport uses a proxy")
	}
}
