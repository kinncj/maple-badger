package api

import (
	"net/http"

	"github.com/kinncj/maple-badger/app/companion/core/hooks"
)

// hookConfig renders the harness hook config for the setup page. It only
// returns text; the user pastes it into their harness config.
func (s *Server) hookConfig(w http.ResponseWriter, r *http.Request) {
	from := r.URL.Query().Get("for")
	if !hooks.Known(from) {
		writeErr(w, http.StatusBadRequest, "unknown_harness", "pick one of the listed harnesses")
		return
	}
	bin := s.Setup.Bin
	if bin == "" {
		bin = "badger"
	}
	gate := r.URL.Query().Get("gate") == "1"
	sn, err := hooks.Config(from, bin, gate)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "render_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path": sn.Path, "content": sn.Content, "can_gate": hooks.CanDecide(from),
	})
}
