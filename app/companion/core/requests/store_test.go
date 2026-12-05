package requests

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newStore() (*Store, *fakeClock) {
	c := &fakeClock{t: time.Unix(1_800_000_000, 0)}
	return NewStore(c.Now), c
}

func ask(t *testing.T, s *Store, session string) Request {
	t.Helper()
	r, err := s.Create(NewRequest{SessionID: session, Agent: "copilot", Question: "Pick a colour", Choices: []string{"red", "blue"}, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAnswerValidation(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*Store, *fakeClock, Request) Request
		version int
		session string
		choice  int
		want    error
	}{
		{name: "accepted", choice: 1},
		{name: "expired", mutate: func(_ *Store, c *fakeClock, r Request) Request { c.Add(61 * time.Second); return r }, want: ErrExpired},
		{name: "changed version", mutate: func(s *Store, _ *fakeClock, r Request) Request {
			if _, err := s.Update(r.ID, r.SessionID, "Pick a shade", nil); err != nil {
				panic(err)
			}
			return r
		}, want: ErrChanged},
		{name: "superseded", mutate: func(s *Store, _ *fakeClock, r Request) Request {
			ask(t, s, r.SessionID)
			return r
		}, want: ErrChanged},
		{name: "wrong session", session: "other", want: ErrSessionMismatch},
		{name: "invalid choice", choice: 5, want: ErrInvalidChoice},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, c := newStore()
			r := ask(t, s, "sess")
			if tc.mutate != nil {
				tc.mutate(s, c, r)
			}
			session := tc.session
			if session == "" {
				session = r.SessionID
			}
			got, err := s.Answer(r.ID, r.Version, session, tc.choice, "test")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want == nil && (got.State != Answered || got.Answer.Choice != "blue") {
				t.Fatalf("unexpected result %+v", got)
			}
		})
	}
}

func TestAnswerIsSingleUse(t *testing.T) {
	s, _ := newStore()
	r := ask(t, s, "sess")
	if _, err := s.Answer(r.ID, 1, "sess", 0, "badge"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(r.ID, 1, "sess", 1, "badge"); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("second answer err = %v", err)
	}
}

func TestWaitReturnsAnswer(t *testing.T) {
	s := NewStore(nil)
	r, err := s.Create(NewRequest{SessionID: "s", Question: "q", Choices: []string{"a", "b"}, TTL: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = s.Answer(r.ID, 1, "s", 0, "badge")
	}()
	got, err := s.Wait(r.ID, 2*time.Second, nil)
	if err != nil || got.State != Answered || got.Answer.Choice != "a" {
		t.Fatalf("wait = %+v, %v", got, err)
	}
}

func TestCreateRejectsBadInput(t *testing.T) {
	s, _ := newStore()
	bad := []NewRequest{
		{SessionID: "s", Question: "q", Choices: []string{"only"}},
		{SessionID: "", Question: "q", Choices: []string{"a", "b"}},
		{SessionID: "s", Question: "q", Choices: []string{"a", "b"}, TTL: time.Second},
		{SessionID: "s", Question: "q", Choices: []string{"a", "b", "c", "d", "e", "f", "g"}},
	}
	for i, n := range bad {
		if _, err := s.Create(n); !errors.Is(err, ErrInvalid) {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
}

func TestConfiguredDefaultTTL(t *testing.T) {
	s, c := newStore()
	s.SetDefaultTTL(30 * time.Second)
	r, err := s.Create(NewRequest{SessionID: "s", Question: "q", Choices: []string{"a", "b"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.ExpiresAt.Sub(c.Now()); got != 30*time.Second {
		t.Fatalf("ttl %v", got)
	}
}

func TestAnswerManyNeedsMulti(t *testing.T) {
	s := NewStore(nil)
	one, _ := s.Create(NewRequest{SessionID: "a", Question: "Q?", Choices: []string{"A", "B", "C"}})
	if _, err := s.AnswerMany(one.ID, 1, "a", []int{0, 1}, "t"); err != ErrInvalidChoice {
		t.Fatalf("two picks on a single-choice request: %v", err)
	}
	multi, _ := s.Create(NewRequest{SessionID: "b", Question: "Q?", Choices: []string{"A", "B", "C"}, Multi: true})
	for _, bad := range [][]int{{}, {0, 0}, {3}, {-1}} {
		if _, err := s.AnswerMany(multi.ID, 1, "b", bad, "t"); err != ErrInvalidChoice {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	r, err := s.AnswerMany(multi.ID, 1, "b", []int{2, 0}, "t")
	if err != nil || r.Answer.Choice != "C, A" || r.Answer.ChoiceIndex != 2 || len(r.Answer.ChoiceIndexes) != 2 {
		t.Fatalf("answer = %+v, %v", r.Answer, err)
	}
}

func TestAnswerTextNeedsFreeText(t *testing.T) {
	s := NewStore(nil)
	plain, _ := s.Create(NewRequest{SessionID: "a", Question: "Q?", Choices: []string{"Yes", "No"}})
	if _, err := s.AnswerText(plain.ID, 1, "a", "hello", "page"); err != ErrInvalidChoice {
		t.Fatalf("typed answer to a choice-only question: %v", err)
	}
	free, _ := s.Create(NewRequest{SessionID: "b", Question: "Notes?", Choices: []string{"Yes", "No"}, FreeText: true})
	if _, err := s.AnswerText(free.ID, 1, "b", "   ", "page"); err != ErrInvalid {
		t.Fatalf("blank text: %v", err)
	}
	if _, err := s.AnswerText(free.ID, 1, "b", strings.Repeat("x", MaxTextLen+1), "page"); err != ErrInvalid {
		t.Fatalf("long text: %v", err)
	}
	if _, err := s.AnswerText(free.ID, 1, "other", "hi", "page"); err != ErrSessionMismatch {
		t.Fatalf("wrong session: %v", err)
	}
	r, err := s.AnswerText(free.ID, 1, "b", "  Mention the cache change.\nThanks ", "page")
	if err != nil || r.Answer.Text != "Mention the cache change.\nThanks" || r.Answer.ChoiceIndex != -1 || r.State != Answered {
		t.Fatalf("answer = %+v, %v", r.Answer, err)
	}
	if _, err := s.AnswerText(free.ID, 1, "b", "again", "page"); err != ErrAlreadyAnswered {
		t.Fatalf("second answer: %v", err)
	}
}
