package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/pairing"
)

// BadgeSetup pairs and provisions the USB-connected badge.
// *pairing.Service satisfies it.
type BadgeSetup interface {
	Status(ctx context.Context) pairing.Status
	Pair(ctx context.Context, r pairing.Request) (pairing.Pairing, error)
	Unpair(ctx context.Context, id string) error
	InstallApp(ctx context.Context) error
}

func (s *Server) registerBadge(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/badge", s.badgeStatus)
	mux.HandleFunc("POST /v1/badge/pair", s.badgePair)
	mux.HandleFunc("DELETE /v1/badge/pair", s.badgeUnpair)
	mux.HandleFunc("POST /v1/badge/install", s.badgeInstall)
}

func (s *Server) badgeSetup(w http.ResponseWriter) bool {
	if s.Setup.Badge == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", "badge setup is not enabled")
		return false
	}
	return true
}

func badgeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, badge.ErrNoAccess):
		writeErr(w, http.StatusConflict, "no_access", "the badge is on USB, but the companion may not open its port: "+badge.NoAccessFix)
	case errors.Is(err, badge.ErrNoUSB):
		writeErr(w, http.StatusConflict, "no_usb", "connect the badge over USB and start `maple-badger serve` with a badge port")
	case errors.Is(err, pairing.ErrNoTransport), errors.Is(err, pairing.ErrNoNetwork), errors.Is(err, pairing.ErrNoHosts):
		writeErr(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	case errors.Is(err, badge.ErrNoVolume):
		writeErr(w, http.StatusGatewayTimeout, "no_volume", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "timeout", "the badge did not answer in time")
	default:
		writeErr(w, http.StatusBadGateway, "badge", err.Error())
	}
}

func (s *Server) badgeStatus(w http.ResponseWriter, r *http.Request) {
	if !s.badgeSetup(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if r.URL.Query().Has("refresh") {
		ctx = badge.Fresh(ctx)
	}
	writeJSON(w, http.StatusOK, s.Setup.Badge.Status(ctx))
}

func (s *Server) badgePair(w http.ResponseWriter, r *http.Request) {
	if !s.badgeSetup(w) {
		return
	}
	var req pairing.Request
	if !decode(w, r, &req) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	p, err := s.Setup.Badge.Pair(ctx, req)
	if err != nil {
		badgeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) badgeUnpair(w http.ResponseWriter, r *http.Request) {
	if !s.badgeSetup(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.Setup.Badge.Unpair(ctx, r.URL.Query().Get("id")); err != nil {
		badgeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) badgeInstall(w http.ResponseWriter, r *http.Request) {
	if !s.badgeSetup(w) {
		return
	}
	// Covers the reboot into USB-disk mode, the copy, and the eject.
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	if err := s.Setup.Badge.InstallApp(ctx); err != nil {
		badgeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"installed": true})
}
