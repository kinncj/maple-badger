package requests

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTriageHidesUntilChange(t *testing.T) {
	now := time.Unix(1000, 0)
	s := NewStore(func() time.Time { return now })
	pr := Status{Key: "github:u1", Agent: "web#1", State: "blocked", Text: "Checks failing", Kind: KindPR, URL: "https://x/1"}
	other := Status{Key: "github:u2", Agent: "web#2", State: "working", Text: "Checks running", Kind: KindPR}
	s.SyncSource("github", []Status{pr, other})
	agent := Status{Agent: "claude", State: "working", Source: "api"}
	if err := s.SetStatus(agent); err != nil {
		t.Fatal(err)
	}
	visible := func() int { return len(s.Statuses()) }

	if _, err := s.Triage(ShortKey(pr.Key), ActSnooze); err != nil {
		t.Fatal(err)
	}
	if visible() != 2 {
		t.Fatalf("snoozed item still visible")
	}
	now = now.Add(SnoozeFor + time.Second)
	_ = s.SetStatus(agent) // api statuses expire; keep it reporting
	if visible() != 3 {
		t.Fatalf("snooze did not expire")
	}

	if _, err := s.Triage(ShortKey(pr.Key), ActDismiss); err != nil {
		t.Fatal(err)
	}
	s.SyncSource("github", []Status{pr, other})
	if visible() != 2 {
		t.Fatalf("dismissed item back without a change")
	}
	pr.State, pr.Text = "done", "Ready to merge"
	s.SyncSource("github", []Status{pr, other})
	if visible() != 3 {
		t.Fatalf("dismissed item hidden after its state changed")
	}

	var saved []string
	s.OnMuteChange(func(m []string) { saved = m })
	if _, err := s.Triage(ShortKey(other.Key), ActMute); err != nil {
		t.Fatal(err)
	}
	if visible() != 1 || len(saved) != 1 || saved[0] != "repo:web" {
		t.Fatalf("mute repo: visible %d saved %v", visible(), saved)
	}
	if !s.Unmute("repo:web") || visible() != 3 || len(saved) != 0 {
		t.Fatalf("unmute: visible %d saved %v", visible(), saved)
	}
	if _, err := s.Triage("nope", ActSnooze); err != ErrNotFound {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestSinceTracksStateChanges(t *testing.T) {
	now := time.Unix(1000, 0)
	s := NewStore(func() time.Time { return now })
	st := Status{Agent: "claude", State: "working", Source: "api"}
	_ = s.SetStatus(st)
	now = now.Add(time.Minute)
	_ = s.SetStatus(st)
	if got := s.Statuses()[0].Since; !got.Equal(time.Unix(1000, 0)) {
		t.Fatalf("since moved on a repeat: %v", got)
	}
	st.State = "blocked"
	_ = s.SetStatus(st)
	if got := s.Statuses()[0].Since; !got.Equal(now) {
		t.Fatalf("since did not move on change: %v", got)
	}
}

func TestUnparkKeepsMutes(t *testing.T) {
	s := NewStore(nil)
	a := Status{Key: "github:a", Agent: "web#1", State: "blocked", Text: "x", Kind: KindPR}
	b := Status{Key: "github:b", Agent: "api#2", State: "blocked", Text: "y", Kind: KindPR}
	c := Status{Key: "github:c", Agent: "ops#3", State: "blocked", Text: "z", Kind: KindPR}
	s.SyncSource("github", []Status{a, b, c})
	for key, act := range map[string]string{a.Key: ActSnooze, b.Key: ActDismiss, c.Key: ActMute} {
		if _, err := s.Triage(ShortKey(key), act); err != nil {
			t.Fatal(err)
		}
	}
	if s.Parked() != 2 || len(s.Statuses()) != 0 {
		t.Fatalf("parked %d visible %d", s.Parked(), len(s.Statuses()))
	}
	if n := s.Unpark(); n != 2 || len(s.Statuses()) != 2 || s.Parked() != 0 || len(s.Muted()) != 1 {
		t.Fatalf("unpark %d visible %d muted %v", n, len(s.Statuses()), s.Muted())
	}
}

func TestParkStateSurvivesRestart(t *testing.T) {
	now := time.Unix(1000, 0)
	clock := func() time.Time { return now }
	a := Status{Key: "github:u1", Agent: "web#1", State: "blocked", Text: "Checks failing", Kind: KindPR}
	b := Status{Key: "github:u2", Agent: "web#2", State: "working", Text: "Checks running", Kind: KindPR}
	c := Status{Key: "github:u3", Agent: "web#3", State: "working", Text: "Review requested", Kind: KindPR}

	s := NewStore(clock)
	var saved ParkState
	s.OnParkChange(func(p ParkState) { saved = p })
	s.SyncSource("github", []Status{a, b, c})
	if _, err := s.Triage(ShortKey(a.Key), ActSnooze); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Triage(ShortKey(b.Key), ActDismiss); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}

	var loaded ParkState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		t.Fatal(err)
	}
	r := NewStore(clock)
	r.SetParkState(loaded)
	r.SyncSource("github", []Status{a, b, c})
	if got := len(r.Statuses()); got != 1 {
		t.Fatalf("after restart %d visible, want 1", got)
	}

	now = now.Add(DismissKeep + time.Second)
	r = NewStore(clock)
	r.SetParkState(loaded)
	r.SyncSource("github", []Status{a, b, c})
	if got := len(r.Statuses()); got != 3 {
		t.Fatalf("stale park state still hides %d", 3-got)
	}
}
