package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

func setup(t *testing.T) (*Client, *requests.Store) {
	t.Helper()
	store := requests.NewStore(nil)
	srv := httptest.NewServer((&Server{Store: store, Token: "secret-token"}).Handler())
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Token: "secret-token"}, store
}

func status(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func TestAuthAndHostGuard(t *testing.T) {
	c, _ := setup(t)
	bad := &Client{BaseURL: c.BaseURL, Token: "wrong"}
	if _, err := bad.List(context.Background(), false); status(err) != http.StatusUnauthorized {
		t.Fatalf("bad token: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, c.BaseURL+"/v1/requests", nil)
	req.Host = "evil.example"
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("rebinding host status = %d", resp.StatusCode)
	}
}

func TestAnswerStatusCodes(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	r, err := c.Ask(ctx, "s1", "copilot", "", "Ship it?", []string{"yes", "no"}, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Answer(ctx, r.ID, "s1", r.Version, 9, "test"); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("invalid choice: %v", err)
	}
	if _, err := c.Update(ctx, r.ID, "s1", "Ship it now?", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Answer(ctx, r.ID, "s1", r.Version, 0, "test"); status(err) != http.StatusConflict {
		t.Fatalf("stale version: %v", err)
	}
	got, err := c.Answer(ctx, r.ID, "s1", r.Version+1, 0, "test")
	if err != nil || got.Answer.Choice != "yes" {
		t.Fatalf("accept: %+v %v", got, err)
	}
	if _, err := c.Answer(ctx, r.ID, "s1", r.Version+1, 0, "test"); status(err) != http.StatusConflict {
		t.Fatalf("duplicate: %v", err)
	}
	waited, err := c.WaitDone(ctx, r.ID)
	if err != nil || waited.State != requests.Answered {
		t.Fatalf("wait: %+v %v", waited, err)
	}
}

func TestExpiredIsGone(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	store := requests.NewStore(func() time.Time { return now })
	srv := httptest.NewServer((&Server{Store: store, Token: "t"}).Handler())
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, Token: "t"}
	r, err := c.Ask(context.Background(), "s", "a", "", "q", []string{"a", "b"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Second)
	if _, err := c.Answer(context.Background(), r.ID, "s", 1, 0, "test"); status(err) != http.StatusGone {
		t.Fatalf("expired: %v", err)
	}
}

type deskLink struct{ d *badge.Device }

func (deskLink) Link() (string, bool) { return "usb", true }
func (l deskLink) Device() (badge.Device, bool) {
	if l.d == nil {
		return badge.Device{}, false
	}
	return *l.d, true
}

func TestHealthReportsDeskReading(t *testing.T) {
	pct := 42
	for _, tc := range []struct {
		link deskLink
		want bool
	}{{deskLink{}, false}, {deskLink{&badge.Device{Battery: &pct, DND: true}}, true}} {
		store := requests.NewStore(nil)
		srv := httptest.NewServer((&Server{Store: store, Token: "t", Link: tc.link}).Handler())
		h, err := (&Client{BaseURL: srv.URL, Token: "t"}).Health(context.Background())
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := h["badge"].(map[string]any)
		d, ok := b["device"].(map[string]any)
		if ok != tc.want {
			t.Fatalf("device present = %v, want %v (%v)", ok, tc.want, h)
		}
		if ok && (d["battery"] != float64(42) || d["dnd"] != true) {
			t.Fatalf("device = %v", d)
		}
	}
}

func TestRemoteHandlerServesAgentAPIOnly(t *testing.T) {
	store := requests.NewStore(nil)
	srv := httptest.NewServer((&Server{Store: store, Token: "secret-token", Setup: Setup{Settings: nil}}).RemoteHandler())
	t.Cleanup(srv.Close)
	do := func(method, path, token string) int {
		req, _ := http.NewRequest(method, srv.URL+path, nil)
		req.Host = "laptop.tail1234.ts.net:7341"
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, tc := range []struct {
		method, path, token string
		want                int
	}{
		{"GET", "/healthz", "", http.StatusOK},
		{"GET", "/v1/requests", "", http.StatusUnauthorized},
		{"GET", "/v1/requests", "wrong", http.StatusUnauthorized},
		{"GET", "/v1/requests", "secret-token", http.StatusOK},
		{"GET", "/v1/status", "secret-token", http.StatusOK},
		{"GET", "/v1/settings", "secret-token", http.StatusNotFound},
		{"GET", "/", "secret-token", http.StatusNotFound},
		{"GET", "/ui/login", "", http.StatusUnauthorized},
		{"POST", "/v1/ui/login-code", "secret-token", http.StatusNotFound},
	} {
		if got := do(tc.method, tc.path, tc.token); got != tc.want {
			t.Errorf("%s %s token=%q: got %d, want %d", tc.method, tc.path, tc.token, got, tc.want)
		}
	}
}

func TestTypedAnswer(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	plain, _ := c.Ask(ctx, "s", "a", "", "Q?", []string{"Yes", "No"}, time.Minute)
	if _, err := c.AnswerText(ctx, plain.ID, "s", 1, "hi", "page"); status(err) != http.StatusUnprocessableEntity {
		t.Fatalf("typed answer to a choice question: %v", err)
	}
	free, err := c.Create(ctx, requests.NewRequest{SessionID: "f", Agent: "a", Question: "Notes?", Choices: []string{"Yes", "No"}, FreeText: true, TTL: time.Minute})
	if err != nil || !free.FreeText {
		t.Fatalf("create: %+v %v", free, err)
	}
	r, err := c.AnswerText(ctx, free.ID, "f", 1, "Ship it on Friday", "page")
	if err != nil || r.Answer.Text != "Ship it on Friday" || r.Answer.By != "page" {
		t.Fatalf("answer: %+v %v", r.Answer, err)
	}
}

type blockedLink struct{}

func (blockedLink) Link() (string, bool) { return "usb", false }
func (blockedLink) Problem() string {
	return "the badge is on USB (/dev/ttyACM0), but this user may not open it"
}

func TestHealthReportsWhyTheBadgeIsBlocked(t *testing.T) {
	srv := httptest.NewServer((&Server{Store: requests.NewStore(nil), Token: "t", Link: blockedLink{}}).Handler())
	defer srv.Close()
	h, err := (&Client{BaseURL: srv.URL, Token: "t"}).Health(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := h["badge"].(map[string]any)
	if p, _ := b["problem"].(string); !strings.Contains(p, "may not open") {
		t.Fatalf("health = %v", h)
	}
}
