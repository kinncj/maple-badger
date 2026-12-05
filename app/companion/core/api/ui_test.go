package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kinncj/maple-badger/app/companion/core/config"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

func setupUI(t *testing.T) (*Client, *httptest.Server, *config.SettingsStore) {
	t.Helper()
	st, err := config.LoadSettings(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer((&Server{Store: requests.NewStore(nil), Token: "secret-token", Setup: Setup{
		Settings: st, RunningPort: "auto",
		Assets: fstest.MapFS{"index.html": {Data: []byte("<html>")}},
	}}).Handler())
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Token: "secret-token"}, srv, st
}

func browserClient(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func uiReq(t *testing.T, hc *http.Client, method, url, origin string, body string) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("X-Badger-UI", "1")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	resp, err := hc.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestUILoginIsSingleUseAndCookieNeedsHeaderAndOrigin(t *testing.T) {
	c, srv, _ := setupUI(t)
	hc := browserClient(t)

	if code := uiReq(t, hc, http.MethodGet, srv.URL+"/v1/settings", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("before login: %d", code)
	}
	resp, err := hc.Get(srv.URL + "/")
	if err != nil || resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("page: %v %v", resp, err)
	}
	resp.Body.Close()

	path, err := c.LoginPath(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err = hc.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Request.URL.RawQuery != "" {
		t.Fatalf("login should land on / without the code, got %s", resp.Request.URL)
	}
	if code := uiReq(t, hc, http.MethodGet, srv.URL+"/v1/settings", srv.URL, ""); code != http.StatusOK {
		t.Fatalf("after login: %d", code)
	}
	// Cookie alone (no custom header) and cross-origin requests are refused.
	resp, _ = hc.Get(srv.URL + "/v1/settings")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no header: %d", resp.StatusCode)
	}
	if code := uiReq(t, hc, http.MethodGet, srv.URL+"/v1/settings", "http://evil.example", ""); code != http.StatusUnauthorized {
		t.Fatalf("cross origin: %d", code)
	}
	// A browser session cannot mint further login codes.
	if code := uiReq(t, hc, http.MethodPost, srv.URL+"/v1/ui/login-code", srv.URL, ""); code != http.StatusForbidden {
		t.Fatalf("cookie minting: %d", code)
	}
	// Reusing the code fails and does not sign a fresh browser in.
	other := browserClient(t)
	resp, _ = other.Get(srv.URL + path)
	resp.Body.Close()
	if !strings.Contains(resp.Request.URL.RawQuery, "login=expired") {
		t.Fatalf("reused code landed on %s", resp.Request.URL)
	}
}

func TestSettingsValidateAndPersist(t *testing.T) {
	c, srv, st := setupUI(t)
	put := func(body string) int {
		req, _ := http.NewRequest(http.MethodPut, srv.URL+"/v1/settings", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+c.Token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := put(`{"badge_port":"auto","herdr_enabled":true,"herdr_interval_seconds":0,"default_ttl_seconds":60}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("bad interval: %d", code)
	}
	if code := put(`{"badge_port":"/dev/cu.usbmodem1","herdr_enabled":false,"herdr_interval_seconds":5,"default_ttl_seconds":60}`); code != http.StatusOK {
		t.Fatalf("valid: %d", code)
	}
	if got := st.Get(); got.HerdrEnabled || got.DefaultTTLSeconds != 60 {
		t.Fatalf("not applied: %+v", got)
	}
	// Pairing elsewhere turns Wi-Fi on; a page that saves only its own change must leave it on.
	cur := st.Saved()
	cur.WiFiEnabled = true
	if err := st.Save(cur); err != nil {
		t.Fatal(err)
	}
	if code := put(`{"tailnet_enabled":false}`); code != http.StatusOK {
		t.Fatalf("partial: %d", code)
	}
	if got := st.Saved(); !got.WiFiEnabled || got.DefaultTTLSeconds != 60 {
		t.Fatalf("partial save changed other fields: %+v", got)
	}
}

func TestHookConfigRendersKnownHarnessAndRejectsOthers(t *testing.T) {
	_, srv, _ := setupUI(t)
	get := func(q string) (int, map[string]any) {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/hooks?"+q, nil)
		req.Header.Set("Authorization", "Bearer secret-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	code, out := get("for=claude&gate=1")
	if code != http.StatusOK || out["can_gate"] != true || !strings.Contains(out["content"].(string), "PermissionRequest") {
		t.Fatalf("claude: %d %v", code, out)
	}
	if code, out = get("for=codex"); code != http.StatusOK || out["can_gate"] != false {
		t.Fatalf("codex: %d %v", code, out)
	}
	if code, _ = get("for=nope"); code != http.StatusBadRequest {
		t.Fatalf("unknown: %d", code)
	}
}

func TestTriageFromPageHidesStatus(t *testing.T) {
	store := requests.NewStore(nil)
	srv := httptest.NewServer((&Server{Store: store, Token: "secret-token"}).Handler())
	t.Cleanup(srv.Close)
	store.SyncSource("github", []requests.Status{
		{Key: "github:u1", Agent: "web#1", State: "blocked", Text: "Checks failing", Kind: requests.KindPR},
		{Key: "github:u2", Agent: "web#2", State: "working", Text: "Checks running", Kind: requests.KindPR},
		{Key: "github:u3", Agent: "api#3", State: "working", Text: "Review requested", Kind: requests.KindPR},
	})
	post := func(body string) int {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/triage", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret-token")
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := post(`{"key":"github:u3","action":"dismiss"}`); code != http.StatusOK {
		t.Fatalf("dismiss: %d", code)
	}
	if code := post(`{"key":"github:u1","action":"mute"}`); code != http.StatusOK {
		t.Fatalf("mute: %d", code)
	}
	if n := len(store.Statuses()); n != 0 {
		t.Fatalf("%d still visible after dismiss and repo mute", n)
	}
	if code := post(`{"key":"github:u1","action":"snooze"}`); code != http.StatusNotFound {
		t.Fatalf("hidden item: %d", code)
	}
	if code := post(`{"key":"github:u2","action":"open"}`); code != http.StatusBadRequest {
		t.Fatalf("bad action: %d", code)
	}
}
