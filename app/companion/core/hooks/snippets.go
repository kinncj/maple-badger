package hooks

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Snippet is a ready-to-paste hook config for one harness.
type Snippet struct {
	Path    string // where it goes (merge into it when it already exists)
	Content string
}

// Config renders the hook config that wires a harness to `bin hook`. gate adds
// the permission hook that puts approvals on the badge.
func Config(from, bin string, gate bool) (Snippet, error) {
	cmd := func(extra ...string) string {
		return strings.Join(append([]string{shellQuote(bin), "hook", "--from", from}, extra...), " ")
	}
	switch from {
	case "claude", "codex", "maple", "gemini":
		return claudeShape(from, cmd, gate)
	case "copilot":
		return copilot(cmd, gate)
	case "kiro":
		return kiro(cmd, gate)
	case "opencode":
		return Snippet{Path: ".opencode/plugins/badger.js (or ~/.config/opencode/plugins/badger.js)",
			Content: strings.ReplaceAll(opencodePlugin, "BADGER_BIN", jsString(bin))}, nil
	case "pi":
		return Snippet{Path: "~/.pi/agent/extensions/badger.ts",
			Content: strings.ReplaceAll(piExtension, "BADGER_BIN", jsString(bin))}, nil
	}
	return Snippet{}, fmt.Errorf("unknown harness %q (want one of %s)", from, strings.Join(Harnesses, ", "))
}

type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Timeout int    `json:"timeout,omitempty"`
}

type matcher struct {
	Matcher string    `json:"matcher,omitempty"`
	Hooks   []handler `json:"hooks"`
}

func claudeShape(from string, cmd func(...string) string, gate bool) (Snippet, error) {
	// Each harness names the same moments differently and supports a subset.
	var events []string
	path := ""
	statusTimeout, gateTimeout := 10, 600
	switch from {
	case "claude":
		path = "~/.claude/settings.json (or .claude/settings.json in a project)"
		events = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "Notification", "Stop", "StopFailure", "SessionEnd"}
	case "codex":
		path = "~/.codex/hooks.json (approve it with /hooks in Codex)"
		events = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "Stop"}
	case "maple":
		path = "~/.config/maple-harness/hooks.json (project hooks need `maple-harness trust approve`)"
		events = []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "Stop", "AgentEnd"}
	case "gemini":
		path = "~/.gemini/settings.json (merge the hooks key)"
		events = []string{"SessionStart", "BeforeAgent", "BeforeTool", "Notification", "AfterAgent", "SessionEnd"}
		statusTimeout, gateTimeout = 10000, 600000 // Gemini timeouts are milliseconds
	}
	hooks := map[string][]matcher{}
	for _, e := range events {
		m := matcher{Hooks: []handler{{Type: "command", Command: cmd(), Timeout: statusTimeout}}}
		if e == "PreToolUse" || e == "BeforeTool" {
			m.Matcher = "*"
		}
		hooks[e] = []matcher{m}
	}
	if gate && CanDecide(from) {
		hooks["PermissionRequest"] = []matcher{{Matcher: "*", Hooks: []handler{{Type: "command", Command: cmd("--gate"), Timeout: gateTimeout}}}}
	} else if from == "claude" {
		// Claude's multiple-choice questions go to the badge even without --gate.
		hooks["PermissionRequest"] = []matcher{{Matcher: ClaudeAskTool, Hooks: []handler{{Type: "command", Command: cmd(), Timeout: gateTimeout}}}}
	}
	if from == "claude" {
		// Claude shows its own prompt alongside the badge. When the tool runs,
		// the user answered (somewhere), so the badge prompt is withdrawn.
		after := ClaudeAskTool
		if gate {
			after = "*"
		}
		hooks["PostToolUse"] = []matcher{{Matcher: after, Hooks: []handler{{Type: "command", Command: cmd(), Timeout: statusTimeout}}}}
	}
	return render(path, map[string]any{"hooks": hooks})
}

func copilot(cmd func(...string) string, gate bool) (Snippet, error) {
	type entry struct {
		Type       string `json:"type"`
		Bash       string `json:"bash"`
		TimeoutSec int    `json:"timeoutSec"`
	}
	hooks := map[string][]entry{}
	for _, e := range []string{"sessionStart", "userPromptSubmitted", "preToolUse", "notification", "agentStop", "errorOccurred", "sessionEnd"} {
		hooks[e] = []entry{{Type: "command", Bash: cmd("--event", e), TimeoutSec: 10}}
	}
	// preToolUse also puts ask_user questions on the badge, so it must outlast
	// the badge prompt; every other tool returns at once.
	hooks["preToolUse"][0].TimeoutSec = 600
	if gate {
		// Copilot's default 30 s timeout would fail open before you reach the badge.
		hooks["permissionRequest"] = []entry{{Type: "command", Bash: cmd("--event", "permissionRequest", "--gate"), TimeoutSec: 600}}
	}
	return render("~/.copilot/hooks/badger.json (or .github/hooks/badger.json in a project)", map[string]any{"version": 1, "hooks": hooks})
}

func kiro(cmd func(...string) string, gate bool) (Snippet, error) {
	type action struct {
		Type    string `json:"type"`
		Command string `json:"command"`
	}
	type hook struct {
		Name    string `json:"name"`
		Trigger string `json:"trigger"`
		Matcher string `json:"matcher,omitempty"`
		Action  action `json:"action"`
		Timeout int    `json:"timeout"`
		Enabled bool   `json:"enabled"`
	}
	var hs []hook
	for _, t := range []string{"UserPromptSubmit", "PreToolUse", "Stop"} {
		h := hook{Name: "badger-" + strings.ToLower(t), Trigger: t, Action: action{"command", cmd()}, Timeout: 10, Enabled: true}
		if t == "PreToolUse" {
			h.Matcher = "*"
		}
		hs = append(hs, h)
	}
	if gate {
		hs = append(hs, hook{Name: "badger-permission", Trigger: "PermissionRequest", Matcher: "*", Action: action{"command", cmd("--gate")}, Timeout: 600, Enabled: true})
	}
	return render(".kiro/hooks/badger.json", map[string]any{"version": "v1", "hooks": hs})
}

func render(path string, v any) (Snippet, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return Snippet{}, err
	}
	return Snippet{Path: path, Content: string(b) + "\n"}, nil
}

func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r == '/' || r == '-' || r == '_' || r == '.' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z')
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// opencodePlugin forwards opencode bus events to `maple-badger hook` using Claude
// event names. It never throws, so the badge can never break a session.
const opencodePlugin = `// badger: show opencode sessions on the GitHub Universe badge.
const BIN = BADGER_BIN

export const Badger = async ({ $, directory }) => {
  const send = (event, body) =>
    $` + "`${BIN} hook --from opencode --event ${event} --payload ${JSON.stringify({ cwd: directory, ...body })}`" + `
      .quiet().nothrow().catch(() => {})

  return {
    "chat.message": async (input) => { send("UserPromptSubmit", { session_id: input.sessionID }) },
    "tool.execute.before": async (input, output) => {
      send("PreToolUse", { session_id: input.sessionID, tool_name: input.tool, tool_input: output?.args })
    },
    event: async ({ event }) => {
      const p = event.properties ?? {}
      const sid = p.sessionID ?? p.info?.id
      switch (event.type) {
        case "session.created": return send("SessionStart", { session_id: sid })
        case "session.idle": return send("Stop", { session_id: sid })
        case "session.error": return send("StopFailure", { session_id: sid, error: p.error?.data?.message ?? p.error?.name })
        case "permission.asked":
        case "permission.updated":
          return send("Notification", { session_id: sid, message: "Needs permission: " + (p.title ?? p.type ?? "tool") })
      }
    },
  }
}
`

// piExtension forwards pi agent events to ` + "`maple-badger hook`" + `.
const piExtension = `// badger: show pi sessions on the GitHub Universe badge.
import type { ExtensionAPI } from "@mariozechner/pi-coding-agent"

const BIN = BADGER_BIN
const session = String(process.pid)

export default function (pi: ExtensionAPI) {
  const send = (event: string, body: Record<string, unknown> = {}) => {
    pi.exec(BIN, ["hook", "--from", "pi", "--event", event, "--payload",
      JSON.stringify({ session_id: session, cwd: process.cwd(), ...body })]).catch(() => {})
  }
  pi.on("session_start", () => send("SessionStart"))
  pi.on("agent_start", () => send("UserPromptSubmit"))
  pi.on("tool_call", (e: any) => { send("PreToolUse", { tool_name: e.toolName, tool_input: e.input }) })
  pi.on("agent_end", () => send("Stop"))
  pi.on("session_shutdown", () => send("SessionEnd"))
}
`
