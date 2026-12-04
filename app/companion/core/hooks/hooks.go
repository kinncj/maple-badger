// Package hooks turns coding-agent harness hook events (Claude Code, Copilot
// CLI, Codex, Kiro, Maple Harness, Gemini CLI, and the opencode and pi shims)
// into badge statuses and, for permission prompts, badge approvals.
//
// Every harness invokes `maple-badger hook --from <harness>` with an event payload
// on stdin. Most use the Claude Code shape (snake_case session_id,
// hook_event_name, tool_name); Copilot's native hooks use camelCase and omit
// the event name, so its config passes --event. See docs/hooks.md.
package hooks

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// Kind is a harness-neutral lifecycle event.
type Kind int

const (
	Ignore     Kind = iota
	Start           // session started
	Prompt          // user sent a prompt; the agent is thinking
	Tool            // the agent is running a tool
	Attention       // the agent is waiting on the user
	Permission      // the harness is about to ask to allow a tool call
	Stop            // the turn ended; the agent waits for the next prompt
	End             // session ended
	Failed          // the turn failed
)

// Event is one parsed hook invocation.
type Event struct {
	Harness string
	Name    string // event name as the harness spells it
	Kind    Kind
	Session string // harness session id
	Cwd     string
	Tool    string
	Detail  string          // tool input summary, notification text or error
	Input   json.RawMessage // raw tool input, for AskUserQuestion answers
}

// Harnesses lists the --from values.
var Harnesses = []string{"claude", "copilot", "codex", "kiro", "maple", "gemini", "opencode", "pi"}

// Known reports whether from is a supported harness.
func Known(from string) bool {
	for _, h := range Harnesses {
		if h == from {
			return true
		}
	}
	return false
}

// payload is the union of the fields badger reads from all harnesses.
type payload struct {
	Event        string          `json:"hook_event_name"`
	SessionID    string          `json:"session_id"`
	SessionCamel string          `json:"sessionId"`
	Cwd          string          `json:"cwd"`
	ToolName     string          `json:"tool_name"`
	ToolCamel    string          `json:"toolName"`
	ToolInput    json.RawMessage `json:"tool_input"`
	ToolArgs     json.RawMessage `json:"toolArgs"`
	Message      string          `json:"message"`
	Title        string          `json:"title"`
	NoticeType   string          `json:"notification_type"`
	Error        json.RawMessage `json:"error"`
	Permission   *struct {
		Command  string   `json:"command"`
		Resource string   `json:"resource"`
		Paths    []string `json:"paths"`
	} `json:"permission"`
}

// Parse reads a hook payload. name overrides the payload's event name (needed
// for Copilot's camelCase hooks and the pi shim, which pass --event).
func Parse(from, name string, body []byte) (Event, error) {
	var p payload
	if strings.TrimSpace(string(body)) != "" {
		if err := json.Unmarshal(body, &p); err != nil {
			return Event{}, fmt.Errorf("hook payload: %w", err)
		}
	}
	if name == "" {
		name = p.Event
	}
	ev := Event{
		Harness: from,
		Name:    name,
		Kind:    classify(name, p.NoticeType),
		Session: first(p.SessionID, p.SessionCamel),
		Cwd:     p.Cwd,
		Tool:    first(p.ToolName, p.ToolCamel),
		Input:   toolInput(p.ToolInput, p.ToolArgs),
	}
	switch ev.Kind {
	case Tool, Permission:
		ev.Detail = summarize(first(string(p.ToolInput), string(p.ToolArgs)))
		if ev.Detail == "" && p.Permission != nil {
			ev.Detail = clip(first(p.Permission.Command, p.Permission.Resource, strings.Join(p.Permission.Paths, " ")))
		}
	case Attention:
		ev.Detail = clip(first(p.Message, p.Title))
	case Failed:
		ev.Detail = first(errorText(p.Error), clip(p.Message))
	}
	return ev, nil
}

// classify maps every harness's event names onto a Kind. Names compare
// case-insensitively so Copilot's camelCase and Claude's PascalCase share rows.
func classify(name, notice string) Kind {
	switch strings.ToLower(name) {
	case "sessionstart", "agentspawn":
		return Start
	case "userpromptsubmit", "userpromptsubmitted", "promptsubmit", "beforeagent", "agentstart":
		return Prompt
	case "pretooluse", "posttooluse", "posttoolusefailure", "beforetool", "aftertool":
		return Tool
	case "permissionrequest":
		return Permission
	case "notification":
		switch notice {
		case "agent_idle", "agent_completed", "idle_prompt":
			return Stop
		case "auth_success", "shell_completed", "shell_detached_completed":
			return Ignore
		}
		return Attention
	case "stop", "agentstop", "afteragent", "agentend":
		return Stop
	case "sessionend":
		return End
	case "stopfailure", "erroroccurred":
		return Failed
	}
	return Ignore
}

// Status is the badge status an event implies; ok is false for events that
// do not change what the badge shows.
func Status(ev Event) (state, text string, ok bool) {
	switch ev.Kind {
	case Start:
		return "idle", "Session started", true
	case Prompt:
		return "working", "Thinking", true
	case Tool:
		if IsQuestion(ev) {
			return "blocked", "Has a question for you", true
		}
		if ev.Tool == "" {
			return "working", "Working", true
		}
		return "working", "Running " + ev.Tool, true
	case Attention:
		return "blocked", first(ev.Detail, "Needs your attention"), true
	case Permission:
		if IsQuestion(ev) {
			return "blocked", "Has a question for you", true
		}
		return "blocked", "Wants to run " + first(ev.Tool, "a tool"), true
	case Stop:
		return "done", "Waiting for you", true
	case End:
		return "done", "Session ended", true
	case Failed:
		return "blocked", "Error: " + first(ev.Detail, "the turn failed"), true
	}
	return "", "", false
}

// Agent is the label shown on the badge: harness and project folder.
func Agent(ev Event) string {
	name := ev.Harness
	if ev.Cwd != "" {
		if base := filepath.Base(ev.Cwd); base != "." && base != string(filepath.Separator) {
			name += " · " + base
		}
	}
	return name
}

// SessionKey namespaces the harness session id so two harnesses never collide.
func SessionKey(ev Event, fallback string) string {
	if ev.Session == "" {
		return fallback
	}
	id := ev.Session
	if len(id) > 40 {
		id = id[len(id)-40:]
	}
	return ev.Harness + ":" + id
}

// Approval is the badge's answer to a permission prompt.
type Approval int

const (
	Defer Approval = iota // let the harness show its normal prompt
	Allow
	Deny
)

// ApprovalChoices are the badge buttons for a permission prompt, in order of
// the Approval values they map to (Allow, Deny, Defer).
var ApprovalChoices = []string{"Allow", "Deny", "Ask at the computer"}

// FromChoice maps an ApprovalChoices index to an Approval.
func FromChoice(i int) Approval {
	switch i {
	case 0:
		return Allow
	case 1:
		return Deny
	}
	return Defer
}

// Question is the badge prompt for a permission request.
func Question(ev Event) string {
	q := "Allow " + first(ev.Tool, "this tool")
	if ev.Detail != "" {
		q += ": " + ev.Detail
	}
	return Fit(q, 279) + "?"
}

// Fit cuts s to at most n bytes on a rune boundary, marking the cut with "…".
func Fit(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n - len("…")
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// CanDecide reports whether the harness accepts a hook decision on its
// permission event. Codex has no permission hook, Maple's PermissionRequest
// is notice-only, and the opencode and pi shims only report status.
func CanDecide(from string) bool {
	switch from {
	case "claude", "copilot", "kiro":
		return true
	}
	return false
}

// Decision renders an approval in the harness's stdout format. It returns nil
// for Defer so the harness falls back to its own prompt.
func Decision(from string, ev Event, a Approval) []byte {
	if a == Defer {
		return nil
	}
	behavior, msg := "allow", "Approved on the badge"
	if a == Deny {
		behavior, msg = "deny", "Denied on the badge"
	}
	var v any
	if from == "copilot" && ev.Name != "PermissionRequest" {
		// Copilot's native camelCase permissionRequest takes a bare decision;
		// its PascalCase (Claude-compatible) form takes Claude's shape.
		v = map[string]any{"behavior": behavior, "message": msg}
	} else {
		v = map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "PermissionRequest",
			"decision":      map[string]any{"behavior": behavior, "message": msg},
		}}
	}
	out, _ := json.Marshal(v)
	return out
}

// summarize turns a tool input into one short line: the command, path or
// first string field.
func summarize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "null" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		// Copilot sends toolArgs as a JSON string holding JSON.
		if t := strings.TrimSpace(s); strings.HasPrefix(t, "{") {
			return summarize(t)
		}
		return clip(s)
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) != nil {
		return clip(raw)
	}
	for _, k := range []string{"command", "cmd", "file_path", "filePath", "path", "url", "pattern", "query", "description", "prompt"} {
		if v, ok := m[k].(string); ok && v != "" {
			return clip(v)
		}
	}
	return ""
}

func errorText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return clip(s)
	}
	var e struct{ Message string }
	if json.Unmarshal(raw, &e) == nil {
		return clip(e.Message)
	}
	return ""
}

const maxDetail = 160

func clip(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxDetail {
		return string(r[:maxDetail-1]) + "…"
	}
	return s
}

func first(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
