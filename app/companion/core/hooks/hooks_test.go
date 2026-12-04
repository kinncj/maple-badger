package hooks

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseMapsHarnessEventsToBadgeStatus(t *testing.T) {
	cases := []struct {
		name, from, event, body string
		state, text             string
	}{
		{"claude tool", "claude", "", `{"hook_event_name":"PreToolUse","session_id":"s1","cwd":"/x/badger","tool_name":"Bash","tool_input":{"command":"make ci"}}`, "working", "Running Bash"},
		{"claude needs input", "claude", "", `{"hook_event_name":"Notification","notification_type":"permission_prompt","message":"Claude needs your permission to use Bash"}`, "blocked", "Claude needs your permission to use Bash"},
		{"claude idle notice is not attention", "claude", "", `{"hook_event_name":"Notification","notification_type":"idle_prompt","message":"waiting"}`, "done", "Waiting for you"},
		{"copilot camelCase via --event", "copilot", "preToolUse", `{"sessionId":"c1","toolName":"bash","toolArgs":"{\"command\":\"ls\"}"}`, "working", "Running bash"},
		{"copilot error", "copilot", "errorOccurred", `{"sessionId":"c1","error":{"message":"rate limited"}}`, "blocked", "Error: rate limited"},
		{"gemini after agent", "gemini", "", `{"hook_event_name":"AfterAgent","session_id":"g"}`, "done", "Waiting for you"},
		{"maple agent end", "maple", "", `{"hook_event_name":"AgentEnd","session_id":"m"}`, "done", "Waiting for you"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ev, err := Parse(c.from, c.event, []byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			state, text, ok := Status(ev)
			if !ok || state != c.state || text != c.text {
				t.Fatalf("Status = %q %q %v, want %q %q", state, text, ok, c.state, c.text)
			}
		})
	}
}

func TestParseIgnoresUnknownEventsAndKeepsHarnessesApart(t *testing.T) {
	ev, _ := Parse("claude", "", []byte(`{"hook_event_name":"PreCompact","session_id":"s"}`))
	if _, _, ok := Status(ev); ok {
		t.Fatal("PreCompact should not change the badge")
	}
	a, _ := Parse("claude", "", []byte(`{"hook_event_name":"Stop","session_id":"same"}`))
	b, _ := Parse("copilot", "agentStop", []byte(`{"sessionId":"same"}`))
	if SessionKey(a, "x") == SessionKey(b, "x") {
		t.Fatal("two harnesses with the same session id must not share a badge row")
	}
}

func TestPermissionQuestionAndDecision(t *testing.T) {
	ev, _ := Parse("claude", "", []byte(`{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"Bash","tool_input":{"command":"rm -rf build"}}`))
	if q := Question(ev); q != "Allow Bash: rm -rf build?" {
		t.Fatalf("Question = %q", q)
	}
	if Decision("claude", ev, Defer) != nil {
		t.Fatal("Defer must print nothing so the harness asks as usual")
	}
	var claude struct {
		H struct {
			Decision struct{ Behavior string } `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(Decision("claude", ev, Deny), &claude); err != nil || claude.H.Decision.Behavior != "deny" {
		t.Fatalf("claude deny = %+v %v", claude, err)
	}

	cev, _ := Parse("copilot", "permissionRequest", []byte(`{"sessionId":"c","toolName":"bash"}`))
	var copilot struct{ Behavior string }
	if err := json.Unmarshal(Decision("copilot", cev, Allow), &copilot); err != nil || copilot.Behavior != "allow" {
		t.Fatalf("copilot allow = %s", Decision("copilot", cev, Allow))
	}
}

func TestQuestionFitsTheStoreLimit(t *testing.T) {
	ev := Event{Tool: "Bash", Detail: strings.Repeat("é", 200)}
	if q := Question(ev); len(q) > 280 || !strings.HasSuffix(q, "…?") {
		t.Fatalf("len %d, %q", len(q), q[len(q)-8:])
	}
}

func TestConfigRendersValidJSONForEveryJSONHarness(t *testing.T) {
	for _, h := range []string{"claude", "copilot", "codex", "kiro", "maple", "gemini"} {
		s, err := Config(h, "/opt/bin/maple-badger", true)
		if err != nil {
			t.Fatal(h, err)
		}
		if !json.Valid([]byte(s.Content)) || !strings.Contains(s.Content, "/opt/bin/maple-badger hook --from "+h) {
			t.Fatalf("%s config:\n%s", h, s.Content)
		}
		if strings.Contains(s.Content, "--gate") != CanDecide(h) {
			t.Fatalf("%s: gate hook present = %v, harness can decide = %v", h, !CanDecide(h), CanDecide(h))
		}
	}
}
