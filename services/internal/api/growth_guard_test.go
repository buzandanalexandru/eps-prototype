package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/buzandanalexandru/eps-prototype/services/internal/coreapi"
	"github.com/buzandanalexandru/eps-prototype/services/internal/growth"
	"github.com/buzandanalexandru/eps-prototype/services/internal/redisx"
	"github.com/buzandanalexandru/eps-prototype/services/internal/testdb"
)

// Step 10 review: the code check answers 429 EPS-CODE-RATE once the session is over the guessing
// limit, before any code is looked up.
func TestCodeCheckAnswers429WhenOverTheGuessLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Redis")
	}
	rdb, err := redisx.Open(testdb.RedisURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	_ = rdb.FlushAll(t.Context()).Err()
	g := &growth.Guard{Redis: rdb, Window: time.Minute}
	h, tok := newCoreWith(t, &coreapi.Server{Service: "core", Growth: &coreapi.Growth{Svc: &growth.Service{}, Guard: g}})
	session := strings.Repeat("s", 20)
	for i := 0; i < 10; i++ {
		a, _ := g.Begin(t.Context(), "", session, "0e000000-0000-4000-8000-000000000001")
		a.Settle(t.Context(), true)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/shop/codes/check", strings.NewReader(`{"eventId":"0e000000-0000-4000-8000-000000000001","code":"GUESS1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-EPS-Session", session)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "EPS-CODE-RATE") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
