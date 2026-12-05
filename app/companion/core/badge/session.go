// Package badge bridges the request store to a physical badge over a byte
// stream (USB serial today; BLE/Wi-Fi later reuse the same line protocol).
package badge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// LinePrefix marks protocol lines from the badge so stray prints are ignored.
const LinePrefix = "@B "

const (
	maxReqs       = 5
	maxAgents     = 8
	maxMuted      = 64 // the hidden view scrolls; ~60 bytes each keeps a sync well under the badge's 32 KB line
	maxStatusText = 60
	heartbeat     = 3 * time.Second
)

type wireReq struct {
	ID      string   `json:"id"`
	Version int      `json:"v"`
	Session string   `json:"s"`
	Agent   string   `json:"a"`
	Q       string   `json:"q"`
	Choices []string `json:"c"`
	Multi   int      `json:"m,omitempty"` // 1: tick several, then send
	TTL     int      `json:"ttl"`
	Total   int      `json:"tot"`
}

type wireAgent struct {
	Agent string `json:"a"`
	State string `json:"st"`
	Text  string `json:"tx,omitempty"`
	// Source is where the status came from: herdr, rex or api.
	Source string `json:"src,omitempty"`
	// ID is the short handle the badge sends back in "act" messages.
	ID string `json:"id"`
	// Kind is "pr" for pull requests; omitted for agents.
	Kind string `json:"k,omitempty"`
	// Open is 1 when "Open on Mac" is available.
	Open int `json:"o,omitempty"`
	// Age is seconds since the item entered its current state.
	Age int `json:"ag"`
	// Mute names what muting this item silences, e.g. "repo web".
	Mute string `json:"mu"`
}

// LightPrefs are the case-light settings: Mode is all, questions or off, and
// DND keeps them on while the badge lies face-down.
type LightPrefs struct {
	Mode string
	DND  bool
}

type syncMsg struct {
	T      string      `json:"t"`
	Seq    int         `json:"seq"`
	Reqs   []wireReq   `json:"reqs"`
	Agents []wireAgent `json:"ag"`
	// Muted lists muted scopes so the badge can lift them; omitted when none.
	Muted []wireMuted `json:"mu,omitempty"`
	// Parked counts snoozed and dismissed items the badge can bring back.
	Parked int    `json:"pk,omitempty"`
	Lights string `json:"lt,omitempty"`
	// DNDLights keeps the case lights on while the badge is face-down.
	DNDLights *bool `json:"dl,omitempty"`
}

type wireMuted struct {
	ID    string `json:"id"`
	Label string `json:"l"`
}

type resultMsg struct {
	T   string `json:"t"`
	ID  string `json:"id"`
	OK  bool   `json:"ok"`
	Why string `json:"why,omitempty"`
	// Act echoes the action of an "act" message; empty for answers.
	Act string `json:"act,omitempty"`
}

type inbound struct {
	T       string `json:"t"`
	ID      string `json:"id"`
	Version int    `json:"v"`
	Session string `json:"s"`
	Choice  int    `json:"c"`
	Choices []int  `json:"cs"`  // ans on a multi-select request: every pick
	Action  string `json:"a"`   // act: open, snooze, dismiss or mute
	MemFree *int   `json:"mf"`  // ping: free heap bytes after a collection
	Err     string `json:"err"` // hello: traceback saved by an earlier run
	// hello/ping desk readings (see Device)
	Battery   *int  `json:"b"`
	Charging  *bool `json:"ch"`
	DND       *bool `json:"dnd"`
	Light     *int  `json:"lx"`
	Backlight *int  `json:"bl"`
}

// lowMemory is the free heap below which the companion warns. The badge heap
// is ~8 MB of PSRAM and the app normally uses well under 1 MB.
const lowMemory = 1 << 20

// memLogEvery spaces the routine "badge memory" log lines.
const memLogEvery = 5 * time.Minute

// memWatch follows the badge's free heap across one app run to spot a leak.
type memWatch struct {
	first, low int
	loggedAt   time.Time
	warned     bool
}

func (m *memWatch) observe(log *slog.Logger, free int) {
	now := time.Now()
	if m.loggedAt.IsZero() {
		m.first, m.low, m.loggedAt = free, free, now
		log.Info("badge memory", "free_kb", free>>10)
		return
	}
	m.low = min(m.low, free)
	log.Debug("badge memory", "free_kb", free>>10)
	if free < lowMemory && !m.warned {
		m.warned = true
		log.Warn("badge memory low", "free_kb", free>>10, "at_start_kb", m.first>>10)
	}
	if now.Sub(m.loggedAt) >= memLogEvery {
		m.loggedAt = now
		log.Info("badge memory", "free_kb", free>>10, "lowest_kb", m.low>>10, "change_kb", (free-m.first)>>10)
	}
}

// ErrBadgeCrashed is returned when the badge app prints a traceback or exits.
var ErrBadgeCrashed = errors.New("badge app exited")

// ErrBadgeSilent is returned when the badge sent nothing for Session.Silence.
var ErrBadgeSilent = errors.New("badge went silent")

// Session runs the protocol over an established stream until ctx ends or the stream fails.
type Session struct {
	Store  *requests.Store
	Log    *slog.Logger
	OnLink func(connected bool)
	// OnDevice receives each desk reading (battery, do-not-disturb, light).
	OnDevice func(Device)
	// Open opens a URL on the computer for the badge's "Open on Mac" action.
	Open   func(url string) error
	Lights func() LightPrefs // case-light preferences sent with every sync; nil leaves the badge default
	// Silence ends the session when no badge message arrives for this long
	// (no hello after launch, app exited, badge reset). Zero disables it.
	Silence time.Duration

	mu     sync.Mutex
	seq    int
	lastRx atomic.Int64
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-3] + "..."
}

func (s *Session) snapshot() syncMsg {
	now := time.Now()
	s.seq++
	msg := syncMsg{T: "sync", Seq: s.seq, Reqs: []wireReq{}, Agents: []wireAgent{}}
	if s.Lights != nil {
		p := s.Lights()
		msg.Lights, msg.DNDLights = p.Mode, &p.DND
	}
	for _, r := range s.Store.Pending() {
		if len(msg.Reqs) == maxReqs {
			break
		}
		ttl := int(r.ExpiresAt.Sub(now).Seconds())
		if ttl < 0 {
			ttl = 0
		}
		msg.Reqs = append(msg.Reqs, wireReq{
			ID: r.ID, Version: r.Version, Session: r.SessionID, Agent: r.Agent, Q: r.Question,
			Choices: r.Choices, Multi: b2i(r.Multi), TTL: ttl, Total: int(r.ExpiresAt.Sub(r.CreatedAt).Seconds()),
		})
	}
	for _, st := range s.Store.Statuses() {
		if len(msg.Agents) == maxAgents {
			break
		}
		a := wireAgent{
			Agent: truncate(st.Agent, 24), State: st.State, Text: truncate(st.Text, maxStatusText), Source: st.Source,
			ID: requests.ShortKey(st.Key), Kind: st.Kind, Mute: truncate(requests.MuteLabel(requests.MuteScope(st)), 30),
		}
		if st.URL != "" && s.Open != nil {
			a.Open = 1
		}
		if !st.Since.IsZero() {
			a.Age = max(0, int(now.Sub(st.Since).Seconds()))
		}
		msg.Agents = append(msg.Agents, a)
	}
	for _, m := range s.Store.Muted() {
		if len(msg.Muted) == maxMuted {
			break
		}
		msg.Muted = append(msg.Muted, wireMuted{ID: requests.ShortKey(m), Label: truncate(requests.MuteLabel(m), 30)})
	}
	msg.Parked = s.Store.Parked()
	return msg
}

func (s *Session) send(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = w.Write(append(b, '\n'))
	return err
}

// Run blocks, syncing state to the badge and applying answers coming back.
func (s *Session) Run(ctx context.Context, rw io.ReadWriter) error {
	if s.Log == nil {
		s.Log = slog.Default()
	}
	changes, unsub := s.Store.Subscribe()
	defer unsub()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	errc := make(chan error, 3)
	s.lastRx.Store(time.Now().UnixNano())
	go func() { errc <- s.readLoop(ctx, rw) }()
	if s.Silence > 0 {
		go func() {
			t := time.NewTicker(s.Silence / 4)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if time.Since(time.Unix(0, s.lastRx.Load())) > s.Silence {
						errc <- ErrBadgeSilent
						return
					}
				}
			}
		}()
	}
	go func() {
		t := time.NewTicker(heartbeat)
		defer t.Stop()
		for {
			if err := s.send(rw, s.snapshot()); err != nil {
				errc <- err
				return
			}
			select {
			case <-ctx.Done():
				errc <- ctx.Err()
				return
			case <-changes:
			case <-t.C:
			}
		}
	}()
	err := <-errc
	if s.OnLink != nil {
		s.OnLink(false)
	}
	return err
}

func (s *Session) readLoop(ctx context.Context, rw io.ReadWriter) error {
	sc := bufio.NewScanner(rw)
	sc.Buffer(make([]byte, 4096), 64<<10)
	var trace []string
	var mem memWatch
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		line = strings.TrimLeft(line, "\x04")
		if strings.HasPrefix(line, "Traceback") || len(trace) > 0 {
			trace = append(trace, line)
			if !strings.HasPrefix(line, " ") && len(trace) > 1 {
				if ctx.Err() != nil {
					// Our own Ctrl-C during shutdown, not a crash.
					return ctx.Err()
				}
				s.Log.Error("badge app crashed", "trace", strings.Join(trace, "\n"))
				return ErrBadgeCrashed
			}
			continue
		}
		if !strings.HasPrefix(line, LinePrefix) {
			if line != "" {
				s.Log.Debug("badge output", "line", line)
			}
			continue
		}
		s.lastRx.Store(time.Now().UnixNano())
		var m inbound
		if err := json.Unmarshal([]byte(line[len(LinePrefix):]), &m); err != nil {
			s.Log.Warn("bad badge message", "line", line, "err", err)
			continue
		}
		if m.T == "hello" || m.T == "ping" {
			if d, ok := m.device(time.Now()); ok && s.OnDevice != nil {
				s.OnDevice(d)
			}
		}
		switch m.T {
		case "hello":
			s.Log.Info("badge connected")
			if m.Err != "" {
				s.Log.Warn("badge app hit an error in an earlier run", "traceback", m.Err)
			}
			if s.OnLink != nil {
				s.OnLink(true)
			}
		case "ping":
			if m.MemFree != nil {
				mem.observe(s.Log, *m.MemFree)
			}
		case "ans":
			res := resultMsg{T: "res", ID: m.ID, OK: true}
			picks := m.Choices
			if picks == nil {
				picks = []int{m.Choice}
			}
			if _, err := s.Store.AnswerMany(m.ID, m.Version, m.Session, picks, "badge"); err != nil {
				res.OK, res.Why = false, reason(err)
				s.Log.Info("badge answer rejected", "id", m.ID, "why", res.Why)
			} else {
				s.Log.Info("badge answer accepted", "id", m.ID, "choices", picks)
			}
			if err := s.send(rw, res); err != nil {
				return err
			}
		case "act":
			res := s.act(m.ID, m.Action)
			if err := s.send(rw, res); err != nil {
				return err
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.EOF
}

// actUnpark brings back every snoozed and dismissed item.
const actUnpark = "unpark"

// act runs a triage action from the badge's item detail.
func (s *Session) act(id, action string) resultMsg {
	res := resultMsg{T: "res", ID: id, OK: true, Act: action}
	var err error
	if action == actUnpark {
		if s.Store.Unpark() == 0 {
			err = requests.ErrNotFound
		}
	} else if action == requests.ActUnmute {
		if !s.Store.UnmuteShort(id) {
			err = requests.ErrNotFound
		}
	} else if action == "open" {
		st, ok := s.Store.Lookup(id)
		switch {
		case !ok:
			err = requests.ErrNotFound
		case st.URL == "" || s.Open == nil:
			err = requests.ErrInvalid
		default:
			err = s.Open(st.URL)
		}
	} else {
		_, err = s.Store.Triage(id, action)
	}
	if err != nil {
		res.OK, res.Why = false, reason(err)
	}
	s.Log.Info("badge action", "id", id, "action", action, "ok", res.OK, "why", res.Why)
	return res
}

func reason(err error) string {
	switch {
	case errors.Is(err, requests.ErrExpired):
		return "expired"
	case errors.Is(err, requests.ErrAlreadyAnswered):
		return "answered"
	case errors.Is(err, requests.ErrChanged):
		return "changed"
	case errors.Is(err, requests.ErrNotFound):
		return "gone"
	default:
		return "rejected"
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
