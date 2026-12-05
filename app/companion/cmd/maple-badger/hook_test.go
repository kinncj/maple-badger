package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/hooks"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type fakeAPI struct {
	connected    bool
	answer       *requests.Answer
	state        requests.State
	asked        bool
	multi        bool
	freeText     bool
	cancelled    bool
	cancelledIDs []string
	pending      []requests.Request
}

func (f *fakeAPI) Health(context.Context) (map[string]any, error) {
	return map[string]any{"badge": map[string]any{"connected": f.connected}}, nil
}

func (f *fakeAPI) Create(_ context.Context, n requests.NewRequest) (requests.Request, error) {
	f.asked, f.multi, f.freeText = true, n.Multi, n.FreeText
	return requests.Request{ID: "r1"}, nil
}

func (f *fakeAPI) WaitDone(ctx context.Context, _ string) (requests.Request, error) {
	if f.state == requests.Pending {
		<-ctx.Done()
		return requests.Request{State: requests.Pending}, ctx.Err()
	}
	return requests.Request{State: f.state, Answer: f.answer}, nil
}

func (f *fakeAPI) Cancel(_ context.Context, id, _ string) (requests.Request, error) {
	f.cancelled = true
	f.cancelledIDs = append(f.cancelledIDs, id)
	return requests.Request{}, nil
}

func (f *fakeAPI) List(context.Context, bool) ([]requests.Request, error) {
	return f.pending, nil
}

func TestTerminalAnswerWithdrawsOnlyHookPrompts(t *testing.T) {
	f := &fakeAPI{pending: []requests.Request{
		{ID: "q", SessionID: "s", State: requests.Pending, Choices: []string{"A", "B", answerAtComputer}},
		{ID: "gate", SessionID: "s", State: requests.Pending, Choices: hooks.ApprovalChoices},
		{ID: "agent", SessionID: "s", State: requests.Pending, Choices: []string{"Yes", "No"}},
		{ID: "other", SessionID: "t", State: requests.Pending, Choices: []string{"A", answerAtComputer}},
	}}
	post, err := hooks.Parse("claude", "", []byte(`{"hook_event_name":"PostToolUse","session_id":"x","tool_name":"AskUserQuestion","tool_input":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	pre, _ := hooks.Parse("claude", "", []byte(`{"hook_event_name":"PreToolUse","session_id":"x","tool_name":"Bash"}`))
	if !answeredElsewhere(post) || answeredElsewhere(pre) {
		t.Fatal("PostToolUse should withdraw, PreToolUse should not")
	}
	withdraw(f, "s")
	if strings.Join(f.cancelledIDs, ",") != "q,gate" {
		t.Fatalf("cancelled %v, want q,gate", f.cancelledIDs)
	}
}

func TestApproveUsesTheBadgeAnswerAndOtherwiseDefers(t *testing.T) {
	ev := hooks.Event{Tool: "Bash"}
	approveGrace = 0
	t.Cleanup(func() { approveGrace = 5 * time.Second })

	offline := &fakeAPI{}
	if a := approve(offline, ev, "s", "a", time.Minute); a != hooks.Defer || offline.asked {
		t.Fatalf("no badge: got %v, asked %v; want Defer without asking", a, offline.asked)
	}

	denied := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: 1}}
	if a := approve(denied, ev, "s", "a", time.Minute); a != hooks.Deny {
		t.Fatalf("Deny pressed: got %v", a)
	}

	unanswered := &fakeAPI{connected: true, state: requests.Pending}
	if a := approve(unanswered, ev, "s", "a", 10*time.Millisecond); a != hooks.Defer || !unanswered.cancelled {
		t.Fatalf("timeout: got %v, cancelled %v; want Defer and the badge prompt withdrawn", a, unanswered.cancelled)
	}
}

func TestClaudeQuestionIsAnsweredOnTheBadge(t *testing.T) {
	body := `{"hook_event_name":"PermissionRequest","session_id":"s1","tool_name":"AskUserQuestion",
	"tool_input":{"questions":[{"question":"Which color?","header":"Color","multiSelect":false,
	"options":[{"label":"Red","description":"r"},{"label":"Blue","description":"b"}]}]}}`
	ev, err := hooks.Parse("claude", "", []byte(body))
	if err != nil || !hooks.IsQuestion(ev) {
		t.Fatalf("not a question: %v %+v", err, ev)
	}

	api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: 1}}
	answers, ok := answerQuestions(api, ev, "s", "a", time.Minute)
	if !ok || answers["Which color?"] != "Blue" {
		t.Fatalf("answers = %v, %v", answers, ok)
	}
	out := string(hooks.AnswerDecision(ev, answers))
	for _, want := range []string{`"behavior":"allow"`, `"answers":{"Which color?":"Blue"}`, `"questions":[`} {
		if !strings.Contains(out, want) {
			t.Fatalf("decision missing %s:\n%s", want, out)
		}
	}

	// "Answer at the computer" (the last choice) leaves the question to the terminal.
	api.answer = &requests.Answer{ChoiceIndex: 2}
	if _, ok := answerQuestions(api, ev, "s", "a", time.Minute); ok {
		t.Fatal("deferred answer was sent to Claude")
	}
}

func TestCopilotAskUserIsAnsweredOnTheBadge(t *testing.T) {
	args := `{"message":"Quick check","requestedSchema":{"properties":{
		"role":{"type":"string","title":"What should the badge be?","oneOf":[{"const":"queue","title":"Attention queue"},{"const":"dash","title":"Dashboard"}]},
		"ok":{"type":"boolean","title":"Ship it?"}}}}`
	body, _ := json.Marshal(map[string]any{"sessionId": "s1", "toolName": "ask_user", "toolArgs": args})
	ev, err := hooks.Parse("copilot", "preToolUse", body)
	if err != nil || !hooks.IsQuestion(ev) {
		t.Fatalf("not a question: %v %+v", err, ev)
	}
	if qs := hooks.Questions(ev); qs[0].Key != "role" || qs[1].Key != "ok" {
		t.Fatalf("questions out of order: %+v", qs)
	}

	api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: 1}}
	answers, ok := answerQuestions(api, ev, "s", "a", time.Minute)
	if !ok || answers["role"] != "dash" || answers["ok"] != false {
		t.Fatalf("answers = %v, %v", answers, ok)
	}
	out := string(hooks.AnswerDecision(ev, answers))
	if !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(out, `\"role\":\"dash\"`) {
		t.Fatalf("decision = %s", out)
	}

	// A formatted field (a date, an email) or a number stays in the terminal.
	for _, schema := range []string{
		`{"when":{"type":"string","title":"When?","format":"date"}}`,
		`{"n":{"type":"integer","title":"How many?"}}`,
	} {
		b, _ := json.Marshal(map[string]any{"toolName": "ask_user", "toolArgs": `{"message":"m","requestedSchema":{"properties":` + schema + `}}`})
		if ev, _ := hooks.Parse("copilot", "preToolUse", b); hooks.IsQuestion(ev) {
			t.Fatalf("%s sent to the badge", schema)
		}
	}
}

func TestCopilotFreeTextGetsCannedReplies(t *testing.T) {
	args := `{"message":"Before I push","requestedSchema":{"properties":{"note":{"type":"string","title":"Anything to add to the PR description?"}}}}`
	body, _ := json.Marshal(map[string]any{"sessionId": "s1", "toolName": "ask_user", "toolArgs": args})
	ev, err := hooks.Parse("copilot", "preToolUse", body)
	if err != nil || !hooks.IsQuestion(ev) {
		t.Fatalf("free text not sent to the badge: %v", err)
	}
	q := hooks.Questions(ev)[0]
	if q.Text != "Anything to add to the PR description?" || strings.Join(q.Options, "|") != "Yes|No|Use your judgement" {
		t.Fatalf("question = %+v", q)
	}

	for i, want := range hooks.FreeTextValues {
		api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: i}}
		answers, ok := answerQuestions(api, ev, "s", "a", time.Minute)
		if !ok || answers["note"] != want {
			t.Fatalf("choice %d: answers = %v, %v", i, answers, ok)
		}
	}
	// "Answer at the computer" (the last button) hands the form back to the terminal.
	api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: len(hooks.FreeTextOptions)}}
	if _, ok := answerQuestions(api, ev, "s", "a", time.Minute); ok {
		t.Fatal("answer at the computer was treated as an answer")
	}
}

func TestMultiSelectTicksSeveral(t *testing.T) {
	claude, _ := json.Marshal(map[string]any{
		"hook_event_name": "PermissionRequest", "session_id": "s1", "tool_name": "AskUserQuestion",
		"tool_input": map[string]any{"questions": []any{map[string]any{
			"question": "Which checks?", "header": "Checks", "multiSelect": true,
			"options": []any{map[string]any{"label": "Lint"}, map[string]any{"label": "Tests"}, map[string]any{"label": "Build"}},
		}}},
	})
	arr := `{"message":"m","requestedSchema":{"properties":{"os":{"type":"array","title":"Which systems?","items":{"enum":["linux","darwin","windows"]}}}}}`
	copilot, _ := json.Marshal(map[string]any{"sessionId": "s1", "toolName": "ask_user", "toolArgs": arr})
	cases := []struct {
		from string
		body []byte
		key  string
		want string
	}{
		{"claude", claude, "Which checks?", `"Lint, Build"`},
		{"copilot", copilot, "os", `["linux","windows"]`},
	}
	for _, c := range cases {
		event := ""
		if c.from == "copilot" {
			event = "preToolUse"
		}
		ev, err := hooks.Parse(c.from, event, c.body)
		if err != nil || !hooks.IsQuestion(ev) {
			t.Fatalf("%s: not a question: %v", c.from, err)
		}
		api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: 0, ChoiceIndexes: []int{0, 2}}}
		answers, ok := answerQuestions(api, ev, "s", "a", time.Minute)
		if !ok || !api.multi {
			t.Fatalf("%s: ok=%v multi=%v", c.from, ok, api.multi)
		}
		if got, _ := json.Marshal(answers[c.key]); string(got) != c.want {
			t.Fatalf("%s: answer %s, want %s", c.from, got, c.want)
		}
		// Ticking "Answer at the computer" (index 3) hands it back to the terminal.
		api = &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: 0, ChoiceIndexes: []int{0, 3}}}
		if _, ok := answerQuestions(api, ev, "s", "a", time.Minute); ok {
			t.Fatalf("%s: answer at the computer was treated as an answer", c.from)
		}
	}
}

func TestCopilotFreeTextTypedOnThePage(t *testing.T) {
	args := `{"message":"m","requestedSchema":{"properties":{"note":{"type":"string","title":"Anything to add?"}}}}`
	body, _ := json.Marshal(map[string]any{"sessionId": "s1", "toolName": "ask_user", "toolArgs": args})
	ev, _ := hooks.Parse("copilot", "preToolUse", body)
	api := &fakeAPI{connected: true, state: requests.Answered, answer: &requests.Answer{ChoiceIndex: -1, Text: "Mention the cache change"}}
	answers, ok := answerQuestions(api, ev, "s", "a", time.Minute)
	if !ok || !api.freeText || answers["note"] != "Mention the cache change" {
		t.Fatalf("answers = %v, ok=%v, free_text sent=%v", answers, ok, api.freeText)
	}
}
