package webhooks_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/buzandanalexandru/eps-prototype/services/internal/webhooks"
)

type fakeResolver map[string][]string

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	var out []netip.Addr
	for _, a := range f[host] {
		out = append(out, netip.MustParseAddr(a))
	}
	if len(out) == 0 {
		return nil, errors.New("no such host")
	}
	return out, nil
}

// Scenario "Private address refused": http://, and any address that is (or resolves to) a private,
// loopback, link-local, metadata, carrier-grade NAT or reserved IP is refused at save time; a name
// with one public and one private address is refused too.
func TestTargetsRefused(t *testing.T) {
	p := webhooks.Policy{Resolver: fakeResolver{
		"crm.example.com":  {"93.184.216.34"},
		"internal.example": {"10.0.0.7"},
		"mixed.example":    {"93.184.216.34", "192.168.1.2"},
		"meta.example":     {"169.254.169.254"},
		"v6local.example":  {"::1"},
		"mapped.example":   {"::ffff:127.0.0.1"},
		"cgnat.example":    {"100.64.0.1"},
	}}
	ctx := context.Background()
	if _, err := p.Check(ctx, "https://crm.example.com/eps"); err != nil {
		t.Fatalf("public: %v", err)
	}
	cases := map[string]error{
		"http://crm.example.com/eps":      webhooks.ErrScheme,
		"ftp://crm.example.com/eps":       webhooks.ErrScheme,
		"https://internal.example/x":      webhooks.ErrPrivate,
		"https://mixed.example/x":         webhooks.ErrPrivate,
		"https://meta.example/latest":     webhooks.ErrPrivate,
		"https://169.254.169.254/latest":  webhooks.ErrPrivate,
		"https://127.0.0.1/x":             webhooks.ErrPrivate,
		"https://[::1]/x":                 webhooks.ErrPrivate,
		"https://v6local.example/x":       webhooks.ErrPrivate,
		"https://mapped.example/x":        webhooks.ErrPrivate,
		"https://cgnat.example/x":         webhooks.ErrPrivate,
		"https://0.0.0.0/x":               webhooks.ErrPrivate,
		"https://nosuch.example/x":        webhooks.ErrResolve,
		"https://user:pw@crm.example.com": webhooks.ErrAddress,
		"not a url":                       webhooks.ErrAddress,
	}
	for u, want := range cases {
		if _, err := p.Check(ctx, u); !errors.Is(err, want) {
			t.Errorf("%s: want %v, got %v", u, want, err)
		}
	}
}

// The check runs again at send time, after DNS resolution, and the client connects only to the
// address it checked: a public name that now resolves to a private address (DNS rebinding) is not
// reached, and a redirect (to the metadata address) is never followed.
func TestClientRefusesPrivateAndNeverFollowsRedirects(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	}))
	defer srv.Close()
	strict := webhooks.Policy{Resolver: fakeResolver{"rebind.example": {"127.0.0.1"}}}
	c := strict.Client()
	if _, err := c.Get("http://rebind.example:" + srv.URL[len("http://127.0.0.1:"):] + "/"); err == nil || hits != 0 {
		t.Fatalf("rebinding name reached: %v (hits %d)", err, hits)
	}
	dev := webhooks.Policy{AllowPrivate: true}
	res, err := dev.Client().Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound || hits != 1 {
		t.Fatalf("redirect followed: status %d, hits %d", res.StatusCode, hits)
	}
}
