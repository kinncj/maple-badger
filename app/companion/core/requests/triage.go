package requests

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"
)

// Triage actions the badge can take on a status.
const (
	ActSnooze  = "snooze"
	ActDismiss = "dismiss"
	ActMute    = "mute"
	ActUnmute  = "unmute"
)

// SnoozeFor is how long a snoozed status stays hidden.
const SnoozeFor = time.Hour

// KindPR marks a status that is a pull request rather than an agent.
const KindPR = "pr"

// ShortKey is the compact handle the badge uses to refer to a status.
func ShortKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:4])
}

// MuteScope is what muting a status silences: a whole repository for pull
// requests, every session of an agent otherwise.
func MuteScope(st Status) string {
	if st.Kind == KindPR {
		repo, _, _ := strings.Cut(st.Agent, "#")
		return "repo:" + repo
	}
	return "agent:" + st.Agent
}

// MuteLabel is the scope as a person reads it, e.g. "repo web".
func MuteLabel(scope string) string {
	kind, name, _ := strings.Cut(scope, ":")
	return kind + " " + name
}

func fingerprint(st Status) string { return st.State + "\x00" + st.Text }

// hiddenLocked reports whether triage hides st, forgetting expired snoozes and
// dismissals of statuses that changed since.
func (s *Store) hiddenLocked(st Status, now time.Time) bool {
	if s.muted[MuteScope(st)] {
		return true
	}
	if until, ok := s.snoozed[st.Key]; ok {
		if now.Before(until) {
			return true
		}
		delete(s.snoozed, st.Key)
	}
	if d, ok := s.dismissed[st.Key]; ok {
		if d.Fingerprint == fingerprint(st) {
			return true
		}
		delete(s.dismissed, st.Key)
	}
	return false
}

// Lookup finds a visible status by its ShortKey.
func (s *Store) Lookup(short string) (Status, bool) {
	for _, st := range s.Statuses() {
		if ShortKey(st.Key) == short {
			return st, true
		}
	}
	return Status{}, false
}

// Triage snoozes, dismisses or mutes the status with the given ShortKey and
// returns it. Dismissed statuses come back when their state or text changes.
func (s *Store) Triage(short, action string) (Status, error) {
	st, ok := s.Lookup(short)
	if !ok {
		return Status{}, ErrNotFound
	}
	s.mu.Lock()
	switch action {
	case ActSnooze:
		s.snoozed[st.Key] = s.now().Add(SnoozeFor)
	case ActDismiss:
		s.dismissed[st.Key] = Dismissal{Fingerprint: fingerprint(st), At: s.now()}
	case ActMute:
		s.muted[MuteScope(st)] = true
	default:
		s.mu.Unlock()
		return Status{}, ErrInvalid
	}
	mutes, park := s.mutedLocked(), s.parkStateLocked()
	s.notifyLocked()
	s.mu.Unlock()
	if action == ActMute && s.onMute != nil {
		s.onMute(mutes)
	}
	if action != ActMute && s.onPark != nil {
		s.onPark(park)
	}
	return st, nil
}

func (s *Store) mutedLocked() []string {
	out := make([]string, 0, len(s.muted))
	for k := range s.muted {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Muted lists the muted scopes.
func (s *Store) Muted() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mutedLocked()
}

// SetMuted replaces the muted scopes, e.g. when loading them from disk.
func (s *Store) SetMuted(scopes []string) {
	s.mu.Lock()
	s.muted = map[string]bool{}
	for _, m := range scopes {
		s.muted[m] = true
	}
	s.notifyLocked()
	s.mu.Unlock()
}

// Unmute lifts a mute. It reports whether the scope was muted.
func (s *Store) Unmute(scope string) bool {
	s.mu.Lock()
	was := s.muted[scope]
	delete(s.muted, scope)
	mutes := s.mutedLocked()
	if was {
		s.notifyLocked()
	}
	s.mu.Unlock()
	if was && s.onMute != nil {
		s.onMute(mutes)
	}
	return was
}

// UnmuteShort lifts the mute whose scope has the given ShortKey, for the
// badge, which only knows scopes by their short id.
func (s *Store) UnmuteShort(short string) bool {
	for _, m := range s.Muted() {
		if ShortKey(m) == short {
			return s.Unmute(m)
		}
	}
	return false
}

// OnMuteChange registers fn to receive the muted scopes after each change, so
// they can be persisted. Call it before serving.
func (s *Store) OnMuteChange(fn func([]string)) { s.onMute = fn }

// Hidden counts statuses currently hidden by triage.
func (s *Store) Hidden() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, n := s.now(), 0
	for _, st := range s.statuses {
		if s.hiddenLocked(st, now) {
			n++
		}
	}
	return n
}

// Parked counts statuses hidden by snooze or dismiss (not by mute), the ones
// Unpark can bring back.
func (s *Store) Parked() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, n := s.now(), 0
	for _, st := range s.statuses {
		if !s.muted[MuteScope(st)] && s.hiddenLocked(st, now) {
			n++
		}
	}
	return n
}

// Unpark clears every snooze and dismissal so those statuses show again.
// Mutes stay. It returns how many statuses came back.
func (s *Store) Unpark() int {
	n := s.Parked()
	s.mu.Lock()
	clear(s.snoozed)
	clear(s.dismissed)
	park := s.parkStateLocked()
	s.notifyLocked()
	s.mu.Unlock()
	if s.onPark != nil {
		s.onPark(park)
	}
	return n
}

// DismissKeep is how long a dismissal is remembered for a status that has
// not been seen since, e.g. a merged pull request.
const DismissKeep = 30 * 24 * time.Hour

// Dismissal remembers which version of a status was dismissed.
type Dismissal struct {
	Fingerprint string    `json:"fp"`
	At          time.Time `json:"at"`
}

// ParkState is the snoozes and dismissals, saved so they survive restarts.
type ParkState struct {
	Snoozed   map[string]time.Time `json:"snoozed"`
	Dismissed map[string]Dismissal `json:"dismissed"`
}

// parkStateLocked copies the live snoozes and recent dismissals.
func (s *Store) parkStateLocked() ParkState {
	now := s.now()
	p := ParkState{Snoozed: map[string]time.Time{}, Dismissed: map[string]Dismissal{}}
	for k, until := range s.snoozed {
		if now.Before(until) {
			p.Snoozed[k] = until
		}
	}
	for k, d := range s.dismissed {
		if now.Sub(d.At) < DismissKeep {
			p.Dismissed[k] = d
		}
	}
	return p
}

// SetParkState restores saved snoozes and dismissals, dropping stale ones.
func (s *Store) SetParkState(p ParkState) {
	s.mu.Lock()
	now := s.now()
	s.snoozed = map[string]time.Time{}
	s.dismissed = map[string]Dismissal{}
	for k, until := range p.Snoozed {
		if now.Before(until) {
			s.snoozed[k] = until
		}
	}
	for k, d := range p.Dismissed {
		if now.Sub(d.At) < DismissKeep {
			s.dismissed[k] = d
		}
	}
	s.notifyLocked()
	s.mu.Unlock()
}

// OnParkChange registers fn to receive the snoozes and dismissals after each
// change, so they can be persisted. Call it before serving.
func (s *Store) OnParkChange(fn func(ParkState)) { s.onPark = fn }
