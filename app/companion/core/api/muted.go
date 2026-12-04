package api

import (
	"net/http"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type mutedItem struct {
	Scope string `json:"scope"`
	Label string `json:"label"`
}

// muted lists what has been muted from the badge, plus how many items are
// hidden right now by mute, snooze or dismiss.
func (s *Server) muted(w http.ResponseWriter, _ *http.Request) {
	items := []mutedItem{}
	for _, m := range s.Store.Muted() {
		items = append(items, mutedItem{Scope: m, Label: requests.MuteLabel(m)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"muted": items, "hidden": s.Store.Hidden(), "parked": s.Store.Parked()})
}

func (s *Server) unmute(w http.ResponseWriter, r *http.Request) {
	if !s.Store.Unmute(r.PathValue("scope")) {
		writeErr(w, http.StatusNotFound, "not_found", "not muted")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unpark brings back everything snoozed or dismissed; mutes stay.
func (s *Server) unpark(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]int{"restored": s.Store.Unpark()})
}

// triage snoozes, dismisses or mutes a status from the setup page, the same
// actions the badge offers. The body names the status by its full key.
func (s *Server) triage(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Key    string `json:"key"`
		Action string `json:"action"`
	}
	if !decode(w, r, &b) {
		return
	}
	switch b.Action {
	case requests.ActSnooze, requests.ActDismiss, requests.ActMute:
	default:
		writeErr(w, http.StatusBadRequest, "bad_request", "action must be snooze, dismiss or mute")
		return
	}
	st, err := s.Store.Triage(requests.ShortKey(b.Key), b.Action)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "that item is no longer on the list")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": st, "scope": requests.MuteLabel(requests.MuteScope(st))})
}
