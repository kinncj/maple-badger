package api

import (
	"errors"
	"net/http"
	"time"
)

// LoginService is the setup page's view of the start-at-login service. serve fills it in from
// core/service; nil means this platform has none.
type LoginService interface {
	State() (ServiceState, error)
	// SetEnabled changes only what happens at the next login. It never stops or starts the
	// companion that is serving this page.
	SetEnabled(on bool) (ServiceState, error)
}

// ServiceState is what GET /v1/service returns.
type ServiceState struct {
	Supported   bool   `json:"supported"`
	Enabled     bool   `json:"enabled"`      // the service file is installed
	Running     bool   `json:"running"`      // the service manager reports it running
	ThisProcess bool   `json:"this_process"` // the companion serving this page is the service
	Path        string `json:"path,omitempty"`
	Log         string `json:"log,omitempty"`
}

func (s *Server) getService(w http.ResponseWriter, _ *http.Request) {
	if s.Setup.Service == nil {
		writeJSON(w, http.StatusOK, ServiceState{})
		return
	}
	st, err := s.Setup.Service.State()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "service", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) putService(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &body) {
		return
	}
	if body.Enabled == nil {
		writeErr(w, http.StatusUnprocessableEntity, "invalid", errors.New("enabled is required").Error())
		return
	}
	if s.Setup.Service == nil {
		writeErr(w, http.StatusNotImplemented, "unsupported", "starting at login is supported on macOS and Linux only")
		return
	}
	st, err := s.Setup.Service.SetEnabled(*body.Enabled)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "service", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// stop ends this companion after answering, for `maple-badger stop` when it
// was started from a terminal. Local only, like the rest of the setup API.
func (s *Server) stop(w http.ResponseWriter, _ *http.Request) {
	if s.Setup.Stop == nil {
		writeErr(w, http.StatusNotImplemented, "unavailable", "this companion cannot be stopped over the API")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"stopping": true})
	go func() {
		time.Sleep(100 * time.Millisecond) // let the reply go out
		s.Setup.Stop()
	}()
}
