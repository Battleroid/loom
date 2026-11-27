// Package netguard is the HTTP client loom uses to fetch other people's
// URLs (link unfurls). It only ever talks to public addresses on ports 80
// and 443: every resolved IP is checked at dial time, in net.Dialer.Control,
// so a DNS answer that changes between lookup and connect (rebinding) is
// still caught, and so is every redirect hop.
//
// Refused: loopback, RFC 1918, link-local (169.254.169.254 included),
// CGNAT 100.64/10, ULA fc00::/7, multicast, unspecified and the other
// special-purpose ranges, plus IPv4-mapped, -compatible, -translated
// (NAT64) and 6to4 forms of any of them. Responses are capped by size and
// the whole request by time; the User-Agent is generic and the client never
// sends cookies or the user's identity.
package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Limits for fetched bodies.
const (
	MaxHTML      = 2 << 20  // HTML and JSON documents
	MaxImage     = 10 << 20 // images
	MaxRedirects = 5
	Timeout      = 5 * time.Second // whole request, redirects and body included
	UserAgent    = "loom/1 (+link preview)"
)

// Errors the client returns (wrapped).
var (
	ErrBlocked     = errors.New("netguard: address not allowed")
	ErrPort        = errors.New("netguard: port not allowed")
	ErrScheme      = errors.New("netguard: scheme not allowed")
	ErrRedirects   = errors.New("netguard: too many redirects")
	ErrTooLarge    = errors.New("netguard: response too large")
	ErrBadStatus   = errors.New("netguard: unexpected status")
	ErrCredentials = errors.New("netguard: URLs with credentials are not allowed")
)

// Resolver looks up a host's addresses. *net.Resolver satisfies it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Options configure a client. The zero value is production.
type Options struct {
	Resolver Resolver // nil: net.DefaultResolver
	// Dial replaces the final connect, after an address passed every check
	// (tests point public test addresses at a local listener). nil: a
	// net.Dialer whose Control re-checks the address.
	Dial      func(ctx context.Context, network, addr string) (net.Conn, error)
	Timeout   time.Duration // 0: Timeout
	UserAgent string        // "": UserAgent
}

// Client fetches public URLs.
type Client struct {
	HTTP *http.Client
	ua   string
}

// New builds a client.
func New(o Options) *Client {
	res := o.Resolver
	if res == nil {
		res = net.DefaultResolver
	}
	if o.Timeout == 0 {
		o.Timeout = Timeout
	}
	if o.UserAgent == "" {
		o.UserAgent = UserAgent
	}
	d := &dialer{res: res, dial: o.Dial}
	tr := &http.Transport{
		Proxy:                  nil, // a proxy would make the address check look at the proxy
		DialContext:            d.dialContext,
		ForceAttemptHTTP2:      true,
		MaxIdleConns:           16,
		IdleConnTimeout:        30 * time.Second,
		TLSHandshakeTimeout:    o.Timeout,
		ResponseHeaderTimeout:  o.Timeout,
		MaxResponseHeaderBytes: 64 << 10,
	}
	hc := &http.Client{
		Transport: tr,
		Timeout:   o.Timeout,
		Jar:       nil,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > MaxRedirects {
				return ErrRedirects
			}
			return CheckURL(req.URL)
		},
	}
	return &Client{HTTP: hc, ua: o.UserAgent}
}

// CheckURL rejects URLs the client will never fetch: other schemes,
// credentials, and explicit ports other than 80 and 443. Addresses are
// checked later, at dial time.
func CheckURL(u *url.URL) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w: %q", ErrScheme, u.Scheme)
	}
	if u.User != nil {
		return ErrCredentials
	}
	if u.Hostname() == "" {
		return fmt.Errorf("%w: no host", ErrBlocked)
	}
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		return fmt.Errorf("%w: %s", ErrPort, p)
	}
	return nil
}

// Request describes one fetch.
type Request struct {
	URL       string
	Accept    string
	UserAgent string        // "": the client's
	Max       int64         // body cap; 0: MaxHTML
	Timeout   time.Duration // 0: the client's (a longer budget for video)
}

// Response is a fetched body.
type Response struct {
	URL         *url.URL // the final URL, after redirects
	Status      int
	ContentType string
	Body        []byte
}

// Get fetches r.URL and reads at most r.Max bytes of a 2xx body. A larger
// body is ErrTooLarge; a non-2xx status is ErrBadStatus.
func (c *Client) Get(ctx context.Context, r Request) (*Response, error) {
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, fmt.Errorf("netguard: %w", err)
	}
	if err := CheckURL(u); err != nil {
		return nil, err
	}
	if r.Max == 0 {
		r.Max = MaxHTML
	}
	hc := c.HTTP
	if r.Timeout > 0 {
		cp := *c.HTTP
		cp.Timeout = r.Timeout
		hc = &cp
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("netguard: %w", err)
	}
	ua := r.UserAgent
	if ua == "" {
		ua = c.ua
	}
	req.Header.Set("User-Agent", ua)
	if r.Accept != "" {
		req.Header.Set("Accept", r.Accept)
	}
	req.Header.Set("Accept-Language", "en")
	res, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode < 200 || res.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4<<10))
		return nil, fmt.Errorf("%w: %d", ErrBadStatus, res.StatusCode)
	}
	if res.ContentLength > r.Max {
		return nil, ErrTooLarge
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, r.Max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > r.Max {
		return nil, ErrTooLarge
	}
	return &Response{URL: res.Request.URL, Status: res.StatusCode, ContentType: res.Header.Get("Content-Type"), Body: body}, nil
}

type dialer struct {
	res  Resolver
	dial func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (d *dialer) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if port != "80" && port != "443" {
		return nil, fmt.Errorf("%w: %s", ErrPort, port)
	}
	ips, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	var firstErr error
	for _, ip := range ips {
		if err := CheckAddr(ip); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		target := net.JoinHostPort(ip.Unmap().String(), port)
		var c net.Conn
		if d.dial != nil {
			c, err = d.dial(ctx, network, target)
		} else {
			nd := &net.Dialer{Timeout: Timeout, Control: control}
			c, err = nd.DialContext(ctx, network, target)
		}
		if err == nil {
			return c, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = fmt.Errorf("%w: %s has no addresses", ErrBlocked, host)
	}
	return nil, firstErr
}

// lookup resolves host. Literal addresses, including the legacy IPv4 forms
// that inet_aton (and so some resolvers and browsers) accept such as
// "127.1", "0x7f.1" and "2130706433", are parsed here and never reach DNS.
func (d *dialer) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if a, ok := ParseLegacyIPv4(host); ok {
		return []netip.Addr{a}, nil
	}
	ips, err := d.res.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	return ips, nil
}

// control runs on the socket just before connect: the last word on where
// the connection goes.
func control(network, address string, _ syscall.RawConn) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if port != "80" && port != "443" {
		return fmt.Errorf("%w: %s", ErrPort, port)
	}
	a, err := netip.ParseAddr(host)
	if err != nil {
		return fmt.Errorf("%w: %q", ErrBlocked, host)
	}
	return CheckAddr(a)
}

// ParseLegacyIPv4 parses the inet_aton forms of an IPv4 address: one to
// four parts, each decimal, octal (leading 0) or hex (0x), the last part
// filling the remaining bytes ("127.1" is 127.0.0.1).
func ParseLegacyIPv4(s string) (netip.Addr, bool) {
	if s == "" || strings.HasSuffix(s, ".") {
		return netip.Addr{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	vals := make([]uint64, len(parts))
	for i, p := range parts {
		base := 10
		switch {
		case strings.HasPrefix(p, "0x") || strings.HasPrefix(p, "0X"):
			base, p = 16, p[2:]
		case len(p) > 1 && p[0] == '0':
			base, p = 8, p[1:]
		}
		if p == "" && base != 8 {
			return netip.Addr{}, false
		}
		if p == "" {
			p = "0"
		}
		v, err := strconv.ParseUint(p, base, 32)
		if err != nil {
			return netip.Addr{}, false
		}
		vals[i] = v
	}
	var n uint64
	last := len(vals) - 1
	for i := 0; i < last; i++ {
		if vals[i] > 255 {
			return netip.Addr{}, false
		}
		n = n<<8 | vals[i]
	}
	rest := uint(4 - last)
	if vals[last] >= 1<<(8*rest) {
		return netip.Addr{}, false
	}
	n = n<<(8*rest) | vals[last]
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}), true
}

var blocked4 = mustPrefixes(
	"0.0.0.0/8",       // "this network", unspecified
	"10.0.0.0/8",      // RFC 1918
	"100.64.0.0/10",   // CGNAT
	"127.0.0.0/8",     // loopback
	"169.254.0.0/16",  // link-local, cloud metadata
	"172.16.0.0/12",   // RFC 1918
	"192.0.0.0/24",    // IETF protocol assignments
	"192.0.2.0/24",    // documentation
	"192.88.99.0/24",  // 6to4 relay anycast
	"192.168.0.0/16",  // RFC 1918
	"198.18.0.0/15",   // benchmarking
	"198.51.100.0/24", // documentation
	"203.0.113.0/24",  // documentation
	"224.0.0.0/4",     // multicast
	"240.0.0.0/4",     // reserved, broadcast
)

var blocked6 = mustPrefixes(
	"::/128",        // unspecified
	"::1/128",       // loopback
	"100::/64",      // discard
	"2001::/23",     // IETF protocol assignments (Teredo, ORCHID, …)
	"2001:db8::/32", // documentation
	"fc00::/7",      // ULA
	"fe80::/10",     // link-local
	"fec0::/10",     // site-local (deprecated)
	"ff00::/8",      // multicast
)

// IPv6 prefixes that carry an IPv4 address; the embedded one is checked.
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")    // RFC 6052 well-known NAT64
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")  // RFC 8215 local-use NAT64
	translated = netip.MustParsePrefix("::ffff:0:0:0/96") // RFC 2765 IPv4-translated
	compatible = netip.MustParsePrefix("::/96")           // deprecated IPv4-compatible
	sixToFour  = netip.MustParsePrefix("2002::/16")       // 6to4
	global6    = netip.MustParsePrefix("2000::/3")
)

// CheckAddr returns nil only for a public unicast address.
func CheckAddr(a netip.Addr) error {
	if !a.IsValid() {
		return fmt.Errorf("%w: invalid", ErrBlocked)
	}
	a = a.WithZone("")
	if a.Is4In6() {
		a = a.Unmap()
	}
	if a.Is4() {
		for _, p := range blocked4 {
			if p.Contains(a) {
				return fmt.Errorf("%w: %s", ErrBlocked, a)
			}
		}
		return nil
	}
	b := a.As16()
	switch {
	case nat64.Contains(a), translated.Contains(a), compatible.Contains(a), nat64Local.Contains(a):
		// These reach IPv4 space indirectly. loom never needs them, so they
		// are refused whatever IPv4 address they carry.
		return fmt.Errorf("%w: %s embeds IPv4 %d.%d.%d.%d", ErrBlocked, a, b[12], b[13], b[14], b[15])
	case sixToFour.Contains(a):
		if v4 := netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}); CheckAddr(v4) != nil {
			return fmt.Errorf("%w: %s embeds %s", ErrBlocked, a, v4)
		}
	}
	for _, p := range blocked6 {
		if p.Contains(a) {
			return fmt.Errorf("%w: %s", ErrBlocked, a)
		}
	}
	if !global6.Contains(a) {
		return fmt.Errorf("%w: %s is not global unicast", ErrBlocked, a)
	}
	return nil
}

func mustPrefixes(ss ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(ss))
	for i, s := range ss {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}
