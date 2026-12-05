// Package api exposes the companion's loopback HTTP API used by agents, skills,
// the CLI, and (later) the configuration web UI.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

const maxBody = 16 << 10

// LinkState reports badge transport health for /v1/health.
type LinkState interface {
	Link() (transport string, connected bool)
}

// DeviceState is optionally implemented by a LinkState to report the
// connected badge's desk reading (battery, do-not-disturb, light).
type DeviceState interface {
	Device() (badge.Device, bool)
}

// LinkProblem explains why the badge isn't connected, when there is a known reason.
type LinkProblem interface {
	Problem() string
}

type Server struct {
	Store *requests.Store
	Token string
	Link  LinkState
	Setup Setup

	auth uiAuth
}

func (s *Server) Handler() http.Handler {
	mux := s.agentMux()
	s.registerUI(mux)
	return s.guard(mux)
}

// RemoteHandler serves only the agent API (requests, statuses, health) for
// agents on other machines, e.g. over a tailnet. It accepts the bearer token
// only: no setup page, no browser sessions, no settings.
func (s *Server) RemoteHandler() http.Handler {
	mux := s.agentMux()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && !s.bearerOK(r) {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		mux.ServeHTTP(w, r)
	})
}

func (s *Server) agentMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /v1/health", s.health)
	mux.HandleFunc("POST /v1/requests", s.create)
	mux.HandleFunc("GET /v1/requests", s.list)
	mux.HandleFunc("GET /v1/requests/{id}", s.get)
	mux.HandleFunc("PATCH /v1/requests/{id}", s.update)
	mux.HandleFunc("GET /v1/requests/{id}/wait", s.wait)
	mux.HandleFunc("POST /v1/requests/{id}/answer", s.answer)
	mux.HandleFunc("POST /v1/requests/{id}/cancel", s.cancel)
	mux.HandleFunc("POST /v1/status", s.status)
	mux.HandleFunc("GET /v1/status", s.statuses)
	return mux
}

func (s *Server) bearerOK(r *http.Request) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
}

// guard enforces loopback Host headers (DNS-rebinding defence) and auth:
// a bearer token (CLI, agents) or a browser session (configuration page).
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			writeErr(w, http.StatusForbidden, "forbidden_host", "requests must target a loopback host")
			return
		}
		if isPublic(r.URL.Path) {
			w.Header().Set("Content-Security-Policy", uiCSP)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Referrer-Policy", "no-referrer")
		} else if !s.bearerOK(r) && !s.cookieOK(r) {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		next.ServeHTTP(w, r)
	})
}

type createBody struct {
	SessionID  string   `json:"session_id"`
	Agent      string   `json:"agent"`
	HerdrPane  string   `json:"herdr_pane"`
	Question   string   `json:"question"`
	Choices    []string `json:"choices"`
	Multi      bool     `json:"multi"`
	FreeText   bool     `json:"free_text"`
	TTLSeconds int      `json:"ttl_seconds"`
}

func (s *Server) create(w http.ResponseWriter, r *http.Request) {
	var b createBody
	if !decode(w, r, &b) {
		return
	}
	req, err := s.Store.Create(requests.NewRequest{
		SessionID: b.SessionID, Agent: b.Agent, HerdrPane: b.HerdrPane,
		Question: b.Question, Choices: b.Choices, Multi: b.Multi, FreeText: b.FreeText, TTL: time.Duration(b.TTLSeconds) * time.Second,
	})
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) list(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("state") == "all" {
		writeJSON(w, http.StatusOK, map[string]any{"requests": s.Store.All()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"requests": s.Store.Pending()})
}

func (s *Server) get(w http.ResponseWriter, r *http.Request) {
	req, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) update(w http.ResponseWriter, r *http.Request) {
	var b struct {
		SessionID string   `json:"session_id"`
		Question  string   `json:"question"`
		Choices   []string `json:"choices"`
	}
	if !decode(w, r, &b) {
		return
	}
	req, err := s.Store.Update(r.PathValue("id"), b.SessionID, b.Question, b.Choices)
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) wait(w http.ResponseWriter, r *http.Request) {
	timeout := 30 * time.Second
	if v := r.URL.Query().Get("timeout"); v != "" {
		secs, err := strconv.Atoi(v)
		if err != nil || secs < 0 || secs > 120 {
			writeErr(w, http.StatusBadRequest, "bad_timeout", "timeout must be 0-120 seconds")
			return
		}
		timeout = time.Duration(secs) * time.Second
	}
	req, err := s.Store.Wait(r.PathValue("id"), timeout, r.Context().Done())
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

type answerBody struct {
	SessionID     string `json:"session_id"`
	Version       int    `json:"version"`
	ChoiceIndex   *int   `json:"choice_index"`
	ChoiceIndexes []int  `json:"choice_indexes"`
	Text          string `json:"text"`
	By            string `json:"by"`
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	var b answerBody
	if !decode(w, r, &b) {
		return
	}
	if (b.ChoiceIndex == nil && b.ChoiceIndexes == nil && b.Text == "") || b.Version == 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "version and one of choice_index, choice_indexes or text are required")
		return
	}
	by := b.By
	if by == "" {
		by = "api"
	}
	if b.Text != "" {
		req, err := s.Store.AnswerText(r.PathValue("id"), b.Version, b.SessionID, b.Text, by)
		if err != nil {
			storeErr(w, err, req)
			return
		}
		writeJSON(w, http.StatusOK, req)
		return
	}
	picks := b.ChoiceIndexes
	if picks == nil {
		picks = []int{*b.ChoiceIndex}
	}
	req, err := s.Store.AnswerMany(r.PathValue("id"), b.Version, b.SessionID, picks, by)
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	var b struct {
		SessionID string `json:"session_id"`
	}
	if !decode(w, r, &b) {
		return
	}
	req, err := s.Store.Cancel(r.PathValue("id"), b.SessionID)
	if err != nil {
		storeErr(w, err, req)
		return
	}
	writeJSON(w, http.StatusOK, req)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	var b requests.Status
	if !decode(w, r, &b) {
		return
	}
	b.Source = "api"
	b.Key = ""
	if err := s.Store.SetStatus(b); err != nil {
		storeErr(w, err, requests.Request{})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) statuses(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"statuses": s.Store.Statuses()})
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	out := map[string]any{"ok": true, "pending": len(s.Store.Pending())}
	if s.Link != nil {
		t, c := s.Link.Link()
		b := map[string]any{"transport": t, "connected": c}
		if ds, ok := s.Link.(DeviceState); ok {
			if d, ok := ds.Device(); ok {
				b["device"] = d
			}
		}
		if lp, ok := s.Link.(LinkProblem); ok && !c {
			if p := lp.Problem(); p != "" {
				b["problem"] = p
			}
		}
		out["badge"] = b
	}
	writeJSON(w, http.StatusOK, out)
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_json", err.Error())
		return false
	}
	return true
}

func storeErr(w http.ResponseWriter, err error, req requests.Request) {
	code, kind := http.StatusInternalServerError, "internal"
	switch {
	case errors.Is(err, requests.ErrNotFound):
		code, kind = http.StatusNotFound, "not_found"
	case errors.Is(err, requests.ErrExpired):
		code, kind = http.StatusGone, "expired"
	case errors.Is(err, requests.ErrChanged):
		code, kind = http.StatusConflict, "changed"
	case errors.Is(err, requests.ErrAlreadyAnswered):
		code, kind = http.StatusConflict, "already_answered"
	case errors.Is(err, requests.ErrSessionMismatch):
		code, kind = http.StatusConflict, "session_mismatch"
	case errors.Is(err, requests.ErrInvalidChoice):
		code, kind = http.StatusUnprocessableEntity, "invalid_choice"
	case errors.Is(err, requests.ErrInvalid):
		code, kind = http.StatusUnprocessableEntity, "invalid"
	}
	body := map[string]any{"error": kind, "message": err.Error()}
	if req.ID != "" {
		body["state"] = req.State
		body["version"] = req.Version
	}
	writeJSON(w, code, body)
}

func writeErr(w http.ResponseWriter, code int, kind, msg string) {
	writeJSON(w, code, map[string]any{"error": kind, "message": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
