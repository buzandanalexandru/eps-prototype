package httpx

import (
	"strings"
	"testing"
)

// Step 7 review sec L2: the access log never writes a ticket link's token.
func TestLogPathFoldsTicketLinks(t *testing.T) {
	tok := "eyJvcmRlciI6IjEyMyJ9." + strings.Repeat("A", 43)
	got := LogPath("/v1/ticket-links/" + tok + "/tickets/6f1c1a3e-9b7a-4c55-b1b0-3d1f2e4a5b6c/codes")
	if strings.Contains(got, "eyJ") || strings.Contains(got, "6f1c1a3e") {
		t.Fatalf("log path %q carries the token or ids", got)
	}
	if LogPath("/v1/me/trip") != "/v1/me/trip" {
		t.Fatal("other paths changed")
	}
}

// Step 8: a squad seat link's token is folded in the log and in the route label.
func TestLogPathFoldsSquadLinks(t *testing.T) {
	got := LogPath("/v1/shop/squad-links/AbCdEfGhIjKlMnOpQrStUv/join")
	if got != "/v1/shop/squad-links/:token/join" {
		t.Fatalf("log path %q", got)
	}
	if Route("/v1/shop/squad-links/AbCdEfGhIjKlMnOpQrStUv") != "/v1/shop/squad-links/:token" {
		t.Fatal("route label carries the token")
	}
}
