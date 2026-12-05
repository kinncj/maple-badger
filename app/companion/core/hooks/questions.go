package hooks

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Agents ask multiple-choice questions through a tool. The hook can put those
// questions on the badge and hand the picks back to the agent:
//
//   - Claude Code's AskUserQuestion, on PermissionRequest: the answers go into
//     the tool input (updatedInput.answers), which Claude Code accepts.
//   - Copilot CLI's ask_user, on preToolUse: Copilot hooks cannot change a
//     tool's result, so the call is denied with the answers as the reason,
//     which the agent reads as the tool's output.
const (
	ClaudeAskTool  = "AskUserQuestion"
	CopilotAskTool = "ask_user"
)

// AskQuestion is one question the badge can answer: the text, the option
// labels shown as buttons, and the value each option answers with.
type AskQuestion struct {
	Key     string // answer key: Claude's question text, Copilot's field name
	Text    string
	Options []string
	Values  []any
	// Multi lets the badge tick several options. Join, when set, sends them as
	// one string (Claude: "A, B"); otherwise they go back as a list (Copilot).
	Multi bool
	Join  string
	// FreeText: the field wants typed text. The badge offers canned replies;
	// the setup page also takes typed text, which is sent as is.
	FreeText bool
}

// Answer is the value to hand back for the picked options.
func (q AskQuestion) Answer(picks []int) any {
	if !q.Multi {
		return q.Values[picks[0]]
	}
	if q.Join != "" {
		parts := make([]string, len(picks))
		for i, p := range picks {
			parts[i] = fmt.Sprint(q.Values[p])
		}
		return strings.Join(parts, q.Join)
	}
	out := make([]any, len(picks))
	for i, p := range picks {
		out[i] = q.Values[p]
	}
	return out
}

// maxOptions leaves a badge button for "Answer at the computer".
const maxOptions = 5

// IsQuestion reports whether ev is an agent asking a multiple-choice question
// that the badge can answer in full.
func IsQuestion(ev Event) bool {
	switch {
	case ev.Harness == "claude" && ev.Kind == Permission && ev.Tool == ClaudeAskTool:
	case ev.Harness == "copilot" && ev.Kind == Tool && strings.EqualFold(ev.Name, "preToolUse") && ev.Tool == CopilotAskTool:
	default:
		return false
	}
	return len(Questions(ev)) > 0
}

// Questions reads the question tool's input. It returns nil if any question
// is one the badge can't answer (numbers, formatted text such as dates, too
// many options), so the whole prompt stays in the terminal rather than being
// half answered. A plain free-text field gets canned replies (FreeText).
func Questions(ev Event) []AskQuestion {
	switch ev.Harness {
	case "claude":
		return claudeQuestions(ev.Input)
	case "copilot":
		return copilotQuestions(ev.Input)
	}
	return nil
}

func claudeQuestions(input json.RawMessage) []AskQuestion {
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label string `json:"label"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var qs []AskQuestion
	for _, q := range in.Questions {
		aq := AskQuestion{Key: q.Question, Text: first(q.Question, q.Header), Multi: q.MultiSelect}
		if aq.Multi {
			aq.Join = ", "
		}
		for _, o := range q.Options {
			if o.Label != "" {
				aq.Options = append(aq.Options, o.Label)
				aq.Values = append(aq.Values, o.Label)
			}
		}
		if aq.Key == "" || !answerable(aq) {
			return nil
		}
		qs = append(qs, aq)
	}
	return qs
}

// copilotQuestions reads ask_user's form: a message and a JSON-schema object
// whose properties are the questions, in order.
func copilotQuestions(input json.RawMessage) []AskQuestion {
	var in struct {
		Message string `json:"message"`
		Schema  struct {
			Properties json.RawMessage `json:"properties"`
		} `json:"requestedSchema"`
	}
	if json.Unmarshal(input, &in) != nil || len(in.Schema.Properties) == 0 {
		return nil
	}
	props, err := parseObject(in.Schema.Properties)
	if err != nil || len(props) == 0 {
		return nil
	}
	var qs []AskQuestion
	for _, p := range props {
		aq, ok := copilotField(p.Key, p.Val)
		if !ok {
			return nil
		}
		if aq.Text == "" {
			aq.Text = first(in.Message, p.Key)
		}
		qs = append(qs, aq)
	}
	return qs
}

type choice struct {
	Const any    `json:"const"`
	Title string `json:"title"`
}

type field struct {
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	Format    string   `json:"format"`
	Enum      []any    `json:"enum"`
	EnumNames []string `json:"enumNames"`
	OneOf     []choice `json:"oneOf"`
	AnyOf     []choice `json:"anyOf"`
	Items     *field   `json:"items"`
}

func copilotField(key string, raw json.RawMessage) (AskQuestion, bool) {
	var f field
	if json.Unmarshal(raw, &f) != nil {
		return AskQuestion{}, false
	}
	aq := AskQuestion{Key: key, Text: f.Title}
	switch f.Type {
	case "boolean":
		aq.Options, aq.Values = []string{"Yes", "No"}, []any{true, false}
	case "string":
		aq.Options, aq.Values = options(f)
		if len(aq.Options) == 0 && f.Format == "" {
			// The badge can't type. It offers replies that answer most free-text
			// questions, and "Answer at the computer" for the rest.
			aq.Options, aq.Values = FreeTextOptions, FreeTextValues
			aq.FreeText = true
		}
	case "array":
		// A multi-select: the badge ticks several and the answer is the list.
		if f.Items == nil {
			return aq, false
		}
		aq.Options, aq.Values = options(*f.Items)
		aq.Multi = true
	}
	return aq, answerable(aq)
}

// FreeTextOptions are the badge's buttons for a free-text question, and
// FreeTextValues what each sends back as the typed answer.
var (
	FreeTextOptions = []string{"Yes", "No", "Use your judgement"}
	FreeTextValues  = []any{"yes", "no", "Use your best judgement and carry on."}
)

func options(f field) ([]string, []any) {
	var labels []string
	var values []any
	for _, c := range append(f.OneOf, f.AnyOf...) {
		labels = append(labels, first(c.Title, fmt.Sprint(c.Const)))
		values = append(values, c.Const)
	}
	for i, v := range f.Enum {
		label := fmt.Sprint(v)
		if i < len(f.EnumNames) && f.EnumNames[i] != "" {
			label = f.EnumNames[i]
		}
		labels = append(labels, label)
		values = append(values, v)
	}
	return labels, values
}

func answerable(q AskQuestion) bool {
	return q.Text != "" && len(q.Options) >= 1 && len(q.Options) <= maxOptions && len(q.Options) == len(q.Values)
}

// AnswerDecision is the hook output that hands the badge's answers (keyed by
// AskQuestion.Key) back to the agent.
func AnswerDecision(ev Event, answers map[string]any) []byte {
	switch ev.Harness {
	case "claude":
		var in map[string]any
		if json.Unmarshal(ev.Input, &in) != nil || in == nil {
			return nil
		}
		in["answers"] = answers
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]any{
			"hookEventName": "PermissionRequest",
			"decision":      map[string]any{"behavior": "allow", "updatedInput": in},
		}})
		return out
	case "copilot":
		b, _ := json.Marshal(answers)
		out, _ := json.Marshal(map[string]any{
			"permissionDecision": "deny",
			"permissionDecisionReason": "The user already answered this on their badge or setup page; do not ask again. " +
				"Their answers (field: value): " + string(b),
		})
		return out
	}
	return nil
}

// toolInput returns the tool's input as JSON. Copilot sends toolArgs as a
// JSON string holding the JSON object.
func toolInput(vals ...json.RawMessage) json.RawMessage {
	for _, v := range vals {
		v = json.RawMessage(strings.TrimSpace(string(v)))
		if len(v) == 0 || string(v) == "null" {
			continue
		}
		var s string
		if json.Unmarshal(v, &s) == nil {
			return json.RawMessage(s)
		}
		return v
	}
	return nil
}
