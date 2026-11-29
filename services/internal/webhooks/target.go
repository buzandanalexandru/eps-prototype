// Package webhooks sends organisers' systems a signed notice of what happens on EPS (step 10, G5,
// design D4): endpoints with their event types and an encrypted signing secret, one delivery per
// event and endpoint (at least once, an id receivers deduplicate on), signed POSTs with retries and
// backoff, a bounded delivery log and the sample organisers' built-in demo receiver. Every address
// is checked against SSRF when it is saved and again before every attempt, after DNS resolution,
// and the connection goes to the address that was checked.
package webhooks

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Target errors.
var (
	ErrScheme  = errors.New("webhooks: the address must start with https://")
	ErrAddress = errors.New("webhooks: the address is not a valid URL")
	ErrPrivate = errors.New("webhooks: the address resolves to a private, loopback, link-local or reserved IP")
	ErrResolve = errors.New("webhooks: the host name does not resolve")
)

// Policy is where deliveries may go. In production only https and public addresses; AllowPrivate
// (EPS_ENV=dev and tests only) also allows http and private or loopback addresses.
type Policy struct {
	AllowPrivate bool
	// Platform are the platform's own ingress addresses: refused except for the demo receiver's
	// path (step 10 review: a webhook never calls EPS's own services).
	Platform []netip.Addr
	Resolver interface {
		LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	}
}

// Blocked are the ranges a delivery never goes to (besides loopback, private, link-local, multicast
// and unspecified addresses): carrier-grade NAT, "this network", IETF protocol assignments,
// benchmarking, documentation, reserved, NAT64 and 6to4 relay prefixes.
var Blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:20::/28"),
}

// globalUnicast6 is the only IPv6 range deliveries may reach (step 10 review).
var globalUnicast6 = netip.MustParsePrefix("2000::/3")

// SinkPath is the demo receiver's path prefix, the one platform address allowed.
const SinkPath = "/v1/public/webhook-sink/"

// ErrPort is an address on a port other than 443 or 8443.
var ErrPort = errors.New("webhooks: only ports 443 and 8443 are allowed")

// PublicIP reports whether an address is one deliveries may reach.
func PublicIP(a netip.Addr) bool {
	a = a.Unmap()
	if a.Is6() && !globalUnicast6.Contains(a) {
		return false
	}
	if !a.IsValid() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		a.IsMulticast() || a.IsUnspecified() {
		return false
	}
	for _, p := range Blocked {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// Parse checks an endpoint address's form: https (http only when private addresses are allowed),
// a host, no credentials or fragment, at most 500 characters.
func (p Policy) Parse(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) < 8 || len(raw) > 500 {
		return nil, ErrAddress
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, ErrAddress
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !p.AllowPrivate {
			return nil, ErrScheme
		}
	default:
		return nil, ErrScheme
	}
	if port := u.Port(); !p.AllowPrivate && port != "" && port != "443" && port != "8443" {
		return nil, ErrPort
	}
	return u, nil
}

// CheckURL resolves a parsed address and applies every rule, the platform's own addresses
// included (allowed only for the demo receiver's path).
func (p Policy) CheckURL(ctx context.Context, u *url.URL) error {
	addrs, err := p.Resolve(ctx, u.Hostname())
	if err != nil {
		return err
	}
	if !strings.HasPrefix(u.EscapedPath(), SinkPath) {
		for _, a := range addrs {
			for _, own := range p.Platform {
				if a.Unmap() == own.Unmap() {
					return ErrPrivate
				}
			}
		}
	}
	return nil
}

// PlatformFrom reads EPS_INGRESS_IPS (comma-separated).
func PlatformFrom(v string) []netip.Addr {
	var out []netip.Addr
	for _, f := range strings.Split(v, ",") {
		if a, err := netip.ParseAddr(strings.TrimSpace(f)); err == nil {
			out = append(out, a)
		}
	}
	return out
}

// Resolve returns the addresses of a host that deliveries may reach (an IP literal is checked as
// is); any non-public address among them refuses the whole host (a name that resolves to one
// public and one private address is refused).
func (p Policy) Resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		addrs = []netip.Addr{a}
	} else {
		r := p.Resolver
		if r == nil {
			r = net.DefaultResolver
		}
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		addrs, err = r.LookupNetIP(rctx, "ip", host)
		if err != nil || len(addrs) == 0 {
			return nil, ErrResolve
		}
	}
	if p.AllowPrivate {
		// Development: loopback and private networks are allowed (local receivers), link-local and
		// the cloud metadata address never.
		for _, a := range addrs {
			if u := a.Unmap(); u.IsLinkLocalUnicast() || u.IsLinkLocalMulticast() || u.IsUnspecified() {
				return nil, ErrPrivate
			}
		}
		return addrs, nil
	}
	for _, a := range addrs {
		if !PublicIP(a) {
			return nil, ErrPrivate
		}
	}
	return addrs, nil
}

// Check is the save-time check: the form and the resolved addresses.
func (p Policy) Check(ctx context.Context, raw string) (*url.URL, error) {
	u, err := p.Parse(raw)
	if err != nil {
		return nil, err
	}
	if err := p.CheckURL(ctx, u); err != nil {
		return nil, err
	}
	return u, nil
}

// Limits of one attempt.
const (
	AttemptTimeout  = 5 * time.Second
	MaxResponseRead = 64 << 10
	MaxPayload      = 64 << 10
)

// Client is an HTTP client for one checked address: it resolves the host itself, refuses
// non-public addresses, connects to the address it checked (no second lookup for a rebinding name),
// never follows a redirect (a 3xx is a failed attempt) and gives up after 5 seconds.
func (p Policy) Client() *http.Client {
	dialer := &net.Dialer{Timeout: 3 * time.Second}
	tr := &http.Transport{
		Proxy: nil, // straight to the checked address: an environment proxy would resolve again
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			addrs, err := p.Resolve(ctx, host)
			if err != nil {
				return nil, err
			}
			var last error
			for _, a := range addrs {
				c, err := dialer.DialContext(ctx, network, net.JoinHostPort(a.String(), port))
				if err == nil {
					return c, nil
				}
				last = err
			}
			return nil, fmt.Errorf("webhooks: connect: %w", last)
		},
		TLSHandshakeTimeout:    3 * time.Second,
		ResponseHeaderTimeout:  AttemptTimeout,
		MaxIdleConns:           20,
		IdleConnTimeout:        30 * time.Second,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
	}
	return &http.Client{
		Transport: tr,
		Timeout:   AttemptTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
