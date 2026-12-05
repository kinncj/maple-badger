package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/config"
)

const (
	uiCookie     = "badger_ui"
	uiHeader     = "X-Badger-UI"
	loginCodeTTL = 15 * time.Minute
	uiSessionTTL = 12 * time.Hour
	uiCSP        = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"
)

// Setup holds what the configuration page needs beyond the request store.
// Nil fields disable the matching endpoint.
type Setup struct {
	Settings    *config.SettingsStore
	RunningPort string   // badge port in effect for this process
	Overrides   []string // settings pinned by explicit serve flags this run
	Ports       func() (any, error)
	Projects    func(ctx context.Context) ([]string, error)
	Install     func(dir string) ([]string, error)
	Installed   func(dir string) bool
	Badge       BadgeSetup
	Bin         string // badger path written into harness hook configs
	Assets      fs.FS  // files served under / and /ui/
	// Tailnet reports the remote agent API: its URL when serving, or why not.
	Tailnet func() (url string, err error)
	// Service is the start-at-login switch; nil where there is no service manager.
	Service LoginService
	// Stop ends this companion (maple-badger stop); nil disables POST /v1/stop.
	Stop func()
}

// uiAuth issues single-use login codes (handed out only to bearer holders)
// and exchanges them for HttpOnly session cookies.
type uiAuth struct {
	mu       sync.Mutex
	codes    map[string]time.Time
	sessions map[string]time.Time
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *uiAuth) mint(now time.Time) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.codes == nil {
		a.codes = map[string]time.Time{}
	}
	for c, exp := range a.codes {
		if now.After(exp) {
			delete(a.codes, c)
		}
	}
	c := randHex(24)
	a.codes[c] = now.Add(loginCodeTTL)
	return c
}

func (a *uiAuth) redeem(code string, now time.Time) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.codes[code]
	delete(a.codes, code)
	if !ok || now.After(exp) {
		return "", false
	}
	if a.sessions == nil {
		a.sessions = map[string]time.Time{}
	}
	s := randHex(32)
	a.sessions[s] = now.Add(uiSessionTTL)
	return s, true
}

func (a *uiAuth) valid(session string, now time.Time) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for s, exp := range a.sessions {
		if subtle.ConstantTimeCompare([]byte(s), []byte(session)) == 1 {
			return now.Before(exp)
		}
	}
	return false
}

// MintLoginCode returns a one-time path that signs a browser into the page.
func (s *Server) MintLoginCode() string {
	return "/ui/login?code=" + s.auth.mint(time.Now())
}

// cookieOK accepts a browser session only on requests carrying the custom
// header (forces a CORS preflight cross-site) from a same-origin page.
func (s *Server) cookieOK(r *http.Request) bool {
	if r.Header.Get(uiHeader) != "1" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" && o != "http://"+r.Host {
		return false
	}
	c, err := r.Cookie(uiCookie)
	return err == nil && s.auth.valid(c.Value, time.Now())
}

func isPublic(p string) bool {
	return p == "/healthz" || p == "/" || strings.HasPrefix(p, "/ui/")
}

func (s *Server) registerUI(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/ui/login-code", s.loginCode)
	mux.HandleFunc("GET /ui/login", s.login)
	mux.HandleFunc("GET /v1/settings", s.getSettings)
	mux.HandleFunc("PUT /v1/settings", s.putSettings)
	mux.HandleFunc("GET /v1/ports", s.ports)
	mux.HandleFunc("GET /v1/projects", s.projects)
	mux.HandleFunc("POST /v1/install-skills", s.installSkills)
	mux.HandleFunc("GET /v1/hooks", s.hookConfig)
	mux.HandleFunc("GET /v1/muted", s.muted)
	mux.HandleFunc("DELETE /v1/muted/{scope}", s.unmute)
	mux.HandleFunc("POST /v1/unpark", s.unpark)
	mux.HandleFunc("POST /v1/triage", s.triage)
	mux.HandleFunc("GET /v1/service", s.getService)
	mux.HandleFunc("PUT /v1/service", s.putService)
	mux.HandleFunc("POST /v1/stop", s.stop)
	s.registerBadge(mux)
	if s.Setup.Assets != nil {
		mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, "index.html") })
		mux.HandleFunc("GET /ui/{file}", func(w http.ResponseWriter, r *http.Request) { s.asset(w, r, r.PathValue("file")) })
	}
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request, name string) {
	name = path.Clean(name)
	if strings.Contains(name, "/") || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	b, err := fs.ReadFile(s.Setup.Assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch path.Ext(name) {
	case ".html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".svg":
		w.Header().Set("Content-Type", "image/svg+xml")
	}
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(b)
}

func (s *Server) loginCode(w http.ResponseWriter, r *http.Request) {
	if !s.bearerOK(r) {
		writeErr(w, http.StatusForbidden, "bearer_required", "login codes are issued to the CLI only")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": s.MintLoginCode()})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.auth.redeem(r.URL.Query().Get("code"), time.Now())
	if !ok {
		http.Redirect(w, r, "/?login=expired", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: uiCookie, Value: sess, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(uiSessionTTL.Seconds()),
	})
	// Redirect so the spent code leaves the address bar and history entry.
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) settingsView() map[string]any {
	cur := s.Setup.Settings.Get()
	return map[string]any{
		// Saved values: the form edits these. Overrides pin the live ones.
		"settings":         s.Setup.Settings.Saved(),
		"defaults":         config.DefaultSettings(),
		"running_port":     s.Setup.RunningPort,
		"restart_required": cur.BadgePort != s.Setup.RunningPort,
		"overrides":        nonNil(s.Setup.Overrides),
		"tailnet":          s.tailnetView(cur.TailnetEnabled),
	}
}

func (s *Server) tailnetView(enabled bool) map[string]string {
	v := map[string]string{"url": "", "error": ""}
	if !enabled || s.Setup.Tailnet == nil {
		return v
	}
	url, err := s.Setup.Tailnet()
	v["url"] = url
	if err != nil {
		v["error"] = err.Error()
	}
	return v
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (s *Server) getSettings(w http.ResponseWriter, _ *http.Request) {
	if s.Setup.Settings == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", "settings are not enabled")
		return
	}
	writeJSON(w, http.StatusOK, s.settingsView())
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	if s.Setup.Settings == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", "settings are not enabled")
		return
	}
	// Fields the client omits keep their current value.
	b := s.Setup.Settings.Saved()
	if !decode(w, r, &b) {
		return
	}
	if err := s.Setup.Settings.Save(b); err != nil {
		if errors.Is(err, config.ErrInvalidSettings) {
			writeErr(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.settingsView())
}

func (s *Server) ports(w http.ResponseWriter, _ *http.Request) {
	if s.Setup.Ports == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ports": []any{}})
		return
	}
	p, err := s.Setup.Ports()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "ports", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ports": p})
}

type project struct {
	Dir       string `json:"dir"`
	Installed bool   `json:"installed"`
}

func (s *Server) projects(w http.ResponseWriter, r *http.Request) {
	out := []project{}
	if s.Setup.Projects != nil {
		dirs, err := s.Setup.Projects(r.Context())
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"projects": out, "herdr": false})
			return
		}
		for _, d := range dirs {
			out = append(out, project{Dir: d, Installed: s.Setup.Installed != nil && s.Setup.Installed(d)})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"projects": out, "herdr": s.Setup.Projects != nil})
}

func (s *Server) installSkills(w http.ResponseWriter, r *http.Request) {
	if s.Setup.Install == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", "install is not enabled")
		return
	}
	var b struct {
		Dir string `json:"dir"`
	}
	if !decode(w, r, &b) {
		return
	}
	files, err := s.Setup.Install(strings.TrimSpace(b.Dir))
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "install_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files})
}
