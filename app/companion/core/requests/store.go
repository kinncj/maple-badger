// Package requests owns agent questions and statuses. It is the single source
// of truth for whether an answer is still valid; transports and UIs never
// decide that themselves.
package requests

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

type State string

const (
	Pending    State = "pending"
	Answered   State = "answered"
	Expired    State = "expired"
	Cancelled  State = "cancelled"
	Superseded State = "superseded"
)

const (
	MaxChoices     = 6
	MaxQuestionLen = 280
	MaxChoiceLen   = 40
	MaxTextLen     = 2000 // a typed answer
	MinTTL         = 5 * time.Second
	MaxTTL         = time.Hour
	DefaultTTL     = 5 * time.Minute
	statusTTL      = 30 * time.Minute
)

var (
	ErrNotFound        = errors.New("request not found")
	ErrExpired         = errors.New("request expired")
	ErrChanged         = errors.New("request changed or no longer pending")
	ErrAlreadyAnswered = errors.New("request already answered")
	ErrInvalidChoice   = errors.New("invalid choice")
	ErrSessionMismatch = errors.New("session does not match request")
	ErrInvalid         = errors.New("invalid request")
)

// Answer is the pick. On a multi-select request ChoiceIndexes lists every
// pick in order, ChoiceIndex is the first and Choice joins the labels with ", ".
type Answer struct {
	ChoiceIndex   int   `json:"choice_index"`
	ChoiceIndexes []int `json:"choice_indexes,omitempty"`
	// Text is a typed answer to a free-text question. ChoiceIndex is then -1
	// and Choice repeats the text.
	Text   string    `json:"text,omitempty"`
	Choice string    `json:"choice"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
}

type Request struct {
	ID        string   `json:"id"`
	Version   int      `json:"version"`
	SessionID string   `json:"session_id"`
	Agent     string   `json:"agent"`
	HerdrPane string   `json:"herdr_pane,omitempty"`
	Question  string   `json:"question"`
	Choices   []string `json:"choices"`
	// Multi lets the answer pick several choices.
	Multi bool `json:"multi,omitempty"`
	// FreeText lets the answer be typed text instead of a choice (the setup
	// page offers a text box; the badge only has the choices).
	FreeText  bool      `json:"free_text,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	State     State     `json:"state"`
	Answer    *Answer   `json:"answer,omitempty"`
}

type NewRequest struct {
	SessionID string        `json:"session_id"`
	Agent     string        `json:"agent"`
	HerdrPane string        `json:"herdr_pane,omitempty"`
	Question  string        `json:"question"`
	Choices   []string      `json:"choices"`
	Multi     bool          `json:"multi,omitempty"`
	FreeText  bool          `json:"free_text,omitempty"`
	TTL       time.Duration `json:"-"`
}

type Status struct {
	Key       string `json:"key"`
	Agent     string `json:"agent"`
	SessionID string `json:"session_id,omitempty"`
	State     string `json:"state"`
	Text      string `json:"text,omitempty"`
	Source    string `json:"source"`
	// Kind is "pr" for pull requests; empty means a coding agent.
	Kind string `json:"kind,omitempty"`
	// URL, when set, is what "Open on Mac" opens.
	URL       string    `json:"url,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
	// Since is when the status entered its current state and text.
	Since time.Time `json:"since"`
}

type Store struct {
	mu       sync.Mutex
	now      func() time.Time
	reqs     map[string]*Request
	order    []string
	done     map[string]chan struct{}
	statuses map[string]Status
	subs     map[chan struct{}]struct{}
	ttl      time.Duration

	snoozed   map[string]time.Time
	dismissed map[string]Dismissal
	muted     map[string]bool
	onMute    func([]string)
	onPark    func(ParkState)
}

// SetDefaultTTL changes the TTL applied when a request does not specify one.
func (s *Store) SetDefaultTTL(d time.Duration) {
	s.mu.Lock()
	s.ttl = d
	s.mu.Unlock()
}

func NewStore(now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{
		now:      now,
		reqs:     map[string]*Request{},
		done:     map[string]chan struct{}{},
		statuses: map[string]Status{},
		subs:     map[chan struct{}]struct{}{},

		snoozed:   map[string]time.Time{},
		dismissed: map[string]Dismissal{},
		muted:     map[string]bool{},
	}
}

// Subscribe returns a channel signalled (coalesced) whenever state changes.
func (s *Store) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		delete(s.subs, ch)
		s.mu.Unlock()
	}
}

func (s *Store) notifyLocked() {
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "r" + hex.EncodeToString(b)
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func (s *Store) Create(n NewRequest) (Request, error) {
	n.Question = clean(n.Question)
	n.SessionID = strings.TrimSpace(n.SessionID)
	if n.Question == "" || len(n.Question) > MaxQuestionLen || n.SessionID == "" {
		return Request{}, ErrInvalid
	}
	if len(n.Choices) < 2 || len(n.Choices) > MaxChoices {
		return Request{}, ErrInvalid
	}
	choices := make([]string, len(n.Choices))
	for i, c := range n.Choices {
		c = clean(c)
		if c == "" || len(c) > MaxChoiceLen {
			return Request{}, ErrInvalid
		}
		choices[i] = c
	}
	ttl := n.TTL
	if ttl == 0 {
		s.mu.Lock()
		ttl = s.ttl
		s.mu.Unlock()
	}
	if ttl == 0 {
		ttl = DefaultTTL
	}
	if ttl < MinTTL || ttl > MaxTTL {
		return Request{}, ErrInvalid
	}
	agent := clean(n.Agent)
	if agent == "" {
		agent = "agent"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireLocked(now)
	// One open question per session: a new question supersedes the old one so a
	// stale badge selection can never answer the wrong prompt.
	for _, id := range s.order {
		r := s.reqs[id]
		if r.State == Pending && r.SessionID == n.SessionID {
			s.finishLocked(r, Superseded)
		}
	}
	r := &Request{
		ID: newID(), Version: 1, SessionID: n.SessionID, Agent: agent, HerdrPane: n.HerdrPane,
		Question: n.Question, Choices: choices, Multi: n.Multi, FreeText: n.FreeText, CreatedAt: now, ExpiresAt: now.Add(ttl), State: Pending,
	}
	s.reqs[r.ID] = r
	s.order = append(s.order, r.ID)
	s.done[r.ID] = make(chan struct{})
	s.notifyLocked()
	return *r, nil
}

// Update changes the question or choices and bumps the version, invalidating
// any answer chosen against the previous version.
func (s *Store) Update(id, sessionID, question string, choices []string) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	r, ok := s.reqs[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	if r.SessionID != sessionID {
		return Request{}, ErrSessionMismatch
	}
	if r.State != Pending {
		return Request{}, ErrChanged
	}
	if q := clean(question); q != "" {
		if len(q) > MaxQuestionLen {
			return Request{}, ErrInvalid
		}
		r.Question = q
	}
	if len(choices) > 0 {
		if len(choices) < 2 || len(choices) > MaxChoices {
			return Request{}, ErrInvalid
		}
		cs := make([]string, len(choices))
		for i, c := range choices {
			c = clean(c)
			if c == "" || len(c) > MaxChoiceLen {
				return Request{}, ErrInvalid
			}
			cs[i] = c
		}
		r.Choices = cs
	}
	r.Version++
	s.notifyLocked()
	return *r, nil
}

func (s *Store) Answer(id string, version int, sessionID string, choice int, by string) (Request, error) {
	return s.AnswerMany(id, version, sessionID, []int{choice}, by)
}

// AnswerMany answers with one or more choices: exactly one unless the request
// is multi-select, each in range and none twice.
// AnswerText answers a free-text question with typed text.
func (s *Store) AnswerText(id string, version int, sessionID, text, by string) (Request, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > MaxTextLen {
		r, err := s.Get(id)
		if err != nil {
			return r, err
		}
		return r, ErrInvalid
	}
	return s.answer(id, version, sessionID, nil, text, by)
}

func (s *Store) AnswerMany(id string, version int, sessionID string, picks []int, by string) (Request, error) {
	return s.answer(id, version, sessionID, picks, "", by)
}

func (s *Store) answer(id string, version int, sessionID string, picks []int, text, by string) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	r, ok := s.reqs[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	if r.State == Pending && !now.Before(r.ExpiresAt) {
		s.finishLocked(r, Expired)
	}
	switch {
	case r.SessionID != sessionID:
		return *r, ErrSessionMismatch
	case r.State == Expired:
		return *r, ErrExpired
	case r.State == Answered:
		return *r, ErrAlreadyAnswered
	case r.State != Pending || r.Version != version:
		return *r, ErrChanged
	case text != "" && !r.FreeText:
		return *r, ErrInvalidChoice
	case text != "":
		r.Answer = &Answer{ChoiceIndex: -1, Choice: text, Text: text, By: by, At: now}
		s.finishLocked(r, Answered)
		return *r, nil
	case len(picks) == 0 || (len(picks) > 1 && !r.Multi):
		return *r, ErrInvalidChoice
	}
	labels := make([]string, len(picks))
	for i, c := range picks {
		if c < 0 || c >= len(r.Choices) || slices.Contains(picks[:i], c) {
			return *r, ErrInvalidChoice
		}
		labels[i] = r.Choices[c]
	}
	r.Answer = &Answer{ChoiceIndex: picks[0], Choice: strings.Join(labels, ", "), By: by, At: now}
	if r.Multi {
		r.Answer.ChoiceIndexes = slices.Clone(picks)
	}
	s.finishLocked(r, Answered)
	return *r, nil
}

func (s *Store) Cancel(id, sessionID string) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.reqs[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	if r.SessionID != sessionID {
		return *r, ErrSessionMismatch
	}
	if r.State == Pending {
		s.finishLocked(r, Cancelled)
	}
	return *r, nil
}

func (s *Store) Get(id string) (Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	r, ok := s.reqs[id]
	if !ok {
		return Request{}, ErrNotFound
	}
	return *r, nil
}

// Wait blocks until the request leaves Pending, the timeout elapses, or done closes.
func (s *Store) Wait(id string, timeout time.Duration, done <-chan struct{}) (Request, error) {
	s.mu.Lock()
	ch, ok := s.done[id]
	r, exists := s.reqs[id]
	if !ok || !exists {
		s.mu.Unlock()
		return Request{}, ErrNotFound
	}
	remaining := r.ExpiresAt.Sub(s.now())
	s.mu.Unlock()
	if remaining < timeout {
		timeout = remaining + 50*time.Millisecond
	}
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		select {
		case <-ch:
		case <-t.C:
		case <-done:
		}
	}
	return s.Get(id)
}

func (s *Store) Pending() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	out := []Request{}
	for _, id := range s.order {
		if r := s.reqs[id]; r.State == Pending {
			out = append(out, *r)
		}
	}
	return out
}

func (s *Store) All() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	out := make([]Request, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, *s.reqs[id])
	}
	return out
}

// SetStatus upserts an agent status. Mirror sources (herdr, rex) are replaced wholesale by SyncSource.
func (s *Store) SetStatus(st Status) error {
	st.Agent, st.State, st.Text = clean(st.Agent), clean(st.State), clean(st.Text)
	if st.Agent == "" || st.State == "" || len(st.Text) > MaxQuestionLen {
		return ErrInvalid
	}
	if st.Key == "" {
		st.Key = st.Source + ":" + st.SessionID + ":" + st.Agent
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st.UpdatedAt = s.now()
	st.Since = st.UpdatedAt
	if old, ok := s.statuses[st.Key]; ok && old.State == st.State && old.Text == st.Text {
		st.Since = old.Since
		s.statuses[st.Key] = st
		return nil
	}
	s.statuses[st.Key] = st
	s.notifyLocked()
	return nil
}

// mirrored reports whether a status source is a terminal mirror whose entries
// live until the next sync rather than expiring.
func mirrored(source string) bool { return source == "herdr" || source == "rex" || source == "github" }

func (s *Store) SyncHerdr(list []Status) { s.SyncSource("herdr", list) }

// SyncSource replaces every status from a mirror source with list.
func (s *Store) SyncSource(source string, list []Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	seen := map[string]bool{}
	changed := false
	for _, st := range list {
		st.Source = source
		st.UpdatedAt = now
		st.Since = now
		seen[st.Key] = true
		old, ok := s.statuses[st.Key]
		if ok && old.State == st.State && old.Text == st.Text {
			st.Since = old.Since
		}
		if !ok || old.State != st.State || old.Text != st.Text || old.Agent != st.Agent || old.URL != st.URL {
			changed = true
		}
		s.statuses[st.Key] = st
	}
	for k, st := range s.statuses {
		if st.Source == source && !seen[k] {
			delete(s.statuses, k)
			changed = true
		}
	}
	if changed {
		s.notifyLocked()
	}
}

func (s *Store) Statuses() []Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	out := make([]Status, 0, len(s.statuses))
	for k, st := range s.statuses {
		if !mirrored(st.Source) && now.Sub(st.UpdatedAt) > statusTTL {
			delete(s.statuses, k)
			continue
		}
		if s.hiddenLocked(st, now) {
			continue
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if rank(out[i].State) != rank(out[j].State) {
			return rank(out[i].State) < rank(out[j].State)
		}
		return out[i].Agent < out[j].Agent
	})
	return out
}

func rank(state string) int {
	switch state {
	case "blocked":
		return 0
	case "working":
		return 1
	case "done":
		return 2
	default:
		return 3
	}
}

// Sweep expires overdue requests; call periodically so waiters and the badge update promptly.
func (s *Store) Sweep() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireLocked(s.now())
	// Bound memory: drop finished requests older than an hour.
	cutoff := s.now().Add(-time.Hour)
	kept := s.order[:0]
	for _, id := range s.order {
		r := s.reqs[id]
		if r.State != Pending && r.ExpiresAt.Before(cutoff) {
			delete(s.reqs, id)
			delete(s.done, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

func (s *Store) expireLocked(now time.Time) {
	for _, id := range s.order {
		if r := s.reqs[id]; r.State == Pending && !now.Before(r.ExpiresAt) {
			s.finishLocked(r, Expired)
		}
	}
}

func (s *Store) finishLocked(r *Request, st State) {
	r.State = st
	if ch, ok := s.done[r.ID]; ok {
		select {
		case <-ch:
		default:
			close(ch)
		}
	}
	s.notifyLocked()
}
