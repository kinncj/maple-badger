package hooks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Install actions reported per harness.
const (
	Created   = "created"
	Updated   = "updated"
	Unchanged = "unchanged"
	Removed   = "removed"
	Skipped   = "skipped"
)

// ownedMarker starts every shim file badger writes, so we only ever replace our own.
const ownedMarker = "// badger:"

// Target is where a harness's user-level hooks live.
type Target struct {
	Harness string
	Path    string
	Owned   bool     // the whole file is badger's; otherwise merge into the "hooks" key
	Dirs    []string // any of these existing means the harness is installed
	Bins    []string // or any of these on PATH
	Note    string   // shown after install
}

// Targets lists the user-level hook locations under home. Kiro has no
// user-level hooks, so it is not here; use `maple-badger hooks print --for kiro`.
func Targets(home string) []Target {
	j := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }
	return []Target{
		{Harness: "claude", Path: j(".claude", "settings.json"), Dirs: []string{j(".claude")}, Bins: []string{"claude"}},
		{Harness: "copilot", Path: j(".copilot", "hooks", "badger.json"), Owned: true, Dirs: []string{j(".copilot")}, Bins: []string{"copilot"}},
		{Harness: "codex", Path: j(".codex", "hooks.json"), Dirs: []string{j(".codex")}, Bins: []string{"codex"}, Note: "approve the hooks with /hooks in Codex"},
		{Harness: "maple", Path: j(".config", "maple-harness", "hooks.json"), Dirs: []string{j(".config", "maple-harness")}, Bins: []string{"maple-harness", "maple"}},
		{Harness: "gemini", Path: j(".gemini", "settings.json"), Dirs: []string{j(".gemini")}, Bins: []string{"gemini"}},
		{Harness: "opencode", Path: j(".config", "opencode", "plugins", "badger.js"), Owned: true, Dirs: []string{j(".config", "opencode")}, Bins: []string{"opencode"}},
		{Harness: "pi", Path: j(".pi", "agent", "extensions", "badger.ts"), Owned: true, Dirs: []string{j(".pi")}, Bins: []string{"pi"}},
	}
}

// Detect returns the targets whose harness looks installed: its config
// directory exists or its command is on PATH.
func Detect(targets []Target, lookPath func(string) (string, error)) []Target {
	var out []Target
	for _, t := range targets {
		if installed(t, lookPath) {
			out = append(out, t)
		}
	}
	return out
}

func installed(t Target, lookPath func(string) (string, error)) bool {
	for _, d := range t.Dirs {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			return true
		}
	}
	for _, b := range t.Bins {
		if _, err := lookPath(b); err == nil {
			return true
		}
	}
	return false
}

// Result is what happened to one harness.
type Result struct {
	Harness string `json:"harness"`
	Path    string `json:"path"`
	Action  string `json:"action"`
	Note    string `json:"note,omitempty"`
	Err     error  `json:"-"`
}

// Install wires each target to `bin hook`. It is safe to run repeatedly:
// earlier badger entries are replaced, never duplicated, and everything else
// in the file is kept as it was.
func Install(targets []Target, bin string, gate, dryRun bool) []Result {
	var out []Result
	for _, t := range targets {
		r := Result{Harness: t.Harness, Path: t.Path, Note: t.Note}
		s, err := Config(t.Harness, bin, gate)
		if err == nil {
			if t.Owned {
				r.Action, err = writeOwned(t, []byte(s.Content), dryRun)
			} else {
				r.Action, err = mergeFile(t, []byte(s.Content), dryRun)
			}
		}
		if err != nil {
			r.Action, r.Err = Skipped, err
		}
		out = append(out, r)
	}
	return out
}

// Uninstall removes badger's entries and files and leaves everything else.
func Uninstall(targets []Target, dryRun bool) []Result {
	var out []Result
	for _, t := range targets {
		r := Result{Harness: t.Harness, Path: t.Path}
		var err error
		if t.Owned {
			r.Action, err = removeOwned(t, dryRun)
		} else {
			r.Action, err = mergeFile(t, nil, dryRun)
		}
		if err != nil {
			r.Action, r.Err = Skipped, err
		}
		out = append(out, r)
	}
	return out
}

func ours(t Target, b []byte) bool {
	if strings.HasSuffix(t.Path, ".json") {
		// A JSON file badger owns has only maple-badger hook commands in it.
		return len(bytes.TrimSpace(b)) == 0 || (bytes.Contains(b, []byte("hook --from "+t.Harness)) && !hasForeignCommand(t.Harness, b))
	}
	return bytes.HasPrefix(b, []byte(ownedMarker))
}

var commandField = regexp.MustCompile(`"(?:command|bash)"\s*:\s*"((?:[^"\\]|\\.)*)"`)

func hasForeignCommand(harness string, b []byte) bool {
	for _, m := range commandField.FindAllSubmatch(b, -1) {
		var cmd string
		if json.Unmarshal(append(append([]byte{'"'}, m[1]...), '"'), &cmd) == nil && !isOurs(harness, cmd) {
			return true
		}
	}
	return false
}

func writeOwned(t Target, want []byte, dryRun bool) (string, error) {
	old, err := os.ReadFile(t.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if !dryRun {
			err = writeAtomic(t.Path, want, 0o644)
		} else {
			err = nil
		}
		return Created, err
	case err != nil:
		return "", err
	case bytes.Equal(old, want):
		return Unchanged, nil
	case !ours(t, old):
		return "", fmt.Errorf("%s exists and was not written by badger; leaving it alone", t.Path)
	}
	if dryRun {
		return Updated, nil
	}
	return Updated, writeAtomic(t.Path, want, modeOf(t.Path))
}

func removeOwned(t Target, dryRun bool) (string, error) {
	old, err := os.ReadFile(t.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Unchanged, nil
	}
	if err != nil {
		return "", err
	}
	if !ours(t, old) {
		return "", fmt.Errorf("%s was not written by badger; leaving it alone", t.Path)
	}
	if !dryRun {
		if err := os.Remove(t.Path); err != nil {
			return "", err
		}
	}
	return Removed, nil
}

// mergeFile strips badger's handlers from the "hooks" object of t.Path and,
// when snippet is non-nil, adds the snippet's handlers. Nothing is written
// when the result is byte-for-byte what is already there.
func mergeFile(t Target, snippet []byte, dryRun bool) (string, error) {
	old, err := os.ReadFile(t.Path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if !exists && snippet == nil {
		return Unchanged, nil
	}
	doc, err := parseObject(old)
	if err != nil {
		return "", fmt.Errorf("%s is not plain JSON (%v); merge `maple-badger hooks print --for %s` by hand", t.Path, err, t.Harness)
	}
	var add []pair
	if snippet != nil {
		top, err := parseObject(snippet)
		if err != nil {
			return "", err
		}
		if add, err = parseObject(get(top, "hooks")); err != nil {
			return "", err
		}
	}
	events, err := parseObject(get(doc, "hooks"))
	if err != nil {
		return "", fmt.Errorf("%s: \"hooks\" is not an object: %v", t.Path, err)
	}
	if events, err = stripOurs(t.Harness, events); err != nil {
		return "", fmt.Errorf("%s: %v", t.Path, err)
	}
	for _, a := range add {
		events = appendMatchers(events, a)
	}
	if len(events) == 0 {
		doc = del(doc, "hooks")
	} else {
		doc = set(doc, "hooks", marshalObject(events))
	}
	ind := detectIndent(old)
	want, err := indent(marshalObject(doc), ind)
	if err != nil {
		return "", err
	}
	if exists && bytes.Equal(bytes.TrimSpace(old), bytes.TrimSpace(want)) {
		return Unchanged, nil
	}
	if exists {
		if cmp, err := indent(old, ind); err == nil && bytes.Equal(bytes.TrimSpace(cmp), bytes.TrimSpace(want)) {
			return Unchanged, nil // same content, the user just formats it differently
		}
	}
	action := Updated
	switch {
	case !exists:
		action = Created
	case snippet == nil:
		action = Removed
	}
	if dryRun {
		return action, nil
	}
	mode := os.FileMode(0o644)
	if exists {
		mode = modeOf(t.Path)
		if err := os.WriteFile(t.Path+".badger.bak", old, mode); err != nil {
			return "", err
		}
	}
	return action, writeAtomic(t.Path, want, mode)
}

// isOurs reports whether a hook command runs `<badger> hook --from harness`,
// whatever the binary is called or where it lives.
func isOurs(harness, cmd string) bool {
	re := regexp.MustCompile(`^\s*('[^']*'|"[^"]*"|\S+)\s+hook\s+--from\s+` + regexp.QuoteMeta(harness) + `(\s|$)`)
	return re.MatchString(cmd)
}

// stripOurs removes badger handlers from every event, dropping matchers and
// events left empty by that. Entries without badger handlers keep their bytes.
func stripOurs(harness string, events []pair) ([]pair, error) {
	var out []pair
	for _, ev := range events {
		var matchers []json.RawMessage
		if err := json.Unmarshal(ev.Val, &matchers); err != nil {
			out = append(out, ev) // not a shape we know; leave it
			continue
		}
		kept := make([]json.RawMessage, 0, len(matchers))
		changed := false
		for _, m := range matchers {
			nm, drop, err := stripMatcher(harness, m)
			if err != nil {
				return nil, err
			}
			if drop {
				changed = true
				continue
			}
			if !bytes.Equal(nm, m) {
				changed = true
			}
			kept = append(kept, nm)
		}
		switch {
		case !changed:
			out = append(out, ev)
		case len(kept) > 0:
			b := marshalArray(kept)
			out = append(out, pair{ev.Key, b})
		}
	}
	return out, nil
}

func stripMatcher(harness string, m json.RawMessage) (json.RawMessage, bool, error) {
	obj, err := parseObject(m)
	if err != nil {
		return m, false, nil
	}
	var handlers []json.RawMessage
	if err := json.Unmarshal(get(obj, "hooks"), &handlers); err != nil || handlers == nil {
		return m, false, nil
	}
	kept := handlers[:0:0]
	for _, h := range handlers {
		var cmd struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(h, &cmd)
		if !isOurs(harness, cmd.Command) {
			kept = append(kept, h)
		}
	}
	if len(kept) == len(handlers) {
		return m, false, nil
	}
	if len(kept) == 0 {
		return nil, true, nil
	}
	b := marshalArray(kept)
	return marshalObject(set(obj, "hooks", b)), false, nil
}

func appendMatchers(events []pair, add pair) []pair {
	var extra []json.RawMessage
	_ = json.Unmarshal(add.Val, &extra)
	for i, ev := range events {
		if ev.Key != add.Key {
			continue
		}
		var cur []json.RawMessage
		if json.Unmarshal(ev.Val, &cur) != nil {
			return events // the user's own shape; don't touch it
		}
		b := marshalArray(append(cur, extra...))
		events[i].Val = b
		return events
	}
	return append(events, add)
}

// pair is one member of a JSON object; a []pair keeps the file's key order.
type pair struct {
	Key string
	Val json.RawMessage
}

func parseObject(b []byte) ([]pair, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out []pair
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out = append(out, pair{tok.(string), raw})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON object")
	}
	return out, nil
}

// marshalArray joins raw elements as-is; json.Marshal would HTML-escape
// characters such as & inside the user's own commands.
func marshalArray(vs []json.RawMessage) []byte {
	parts := make([][]byte, len(vs))
	for i, v := range vs {
		parts[i] = v
	}
	return append(append([]byte{'['}, bytes.Join(parts, []byte{','})...), ']')
}

func marshalObject(ps []pair) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, p := range ps {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(p.Key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(p.Val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func get(ps []pair, k string) []byte {
	for _, p := range ps {
		if p.Key == k {
			return p.Val
		}
	}
	return nil
}

func set(ps []pair, k string, v []byte) []pair {
	for i, p := range ps {
		if p.Key == k {
			ps[i].Val = v
			return ps
		}
	}
	return append(ps, pair{k, v})
}

func del(ps []pair, k string) []pair {
	out := ps[:0:0]
	for _, p := range ps {
		if p.Key != k {
			out = append(out, p)
		}
	}
	return out
}

// detectIndent keeps the file's own indentation (two spaces when unknown).
func detectIndent(b []byte) string {
	for _, line := range bytes.Split(b, []byte("\n"))[1:] {
		trimmed := bytes.TrimLeft(line, " \t")
		if len(trimmed) == 0 {
			continue
		}
		if ws := line[:len(line)-len(trimmed)]; len(ws) > 0 {
			return string(ws)
		}
		break
	}
	return "  "
}

func indent(b []byte, ind string) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", ind); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

func modeOf(path string) os.FileMode {
	if fi, err := os.Stat(path); err == nil {
		return fi.Mode().Perm()
	}
	return 0o644
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	// Write through symlinks (dotfile managers) instead of replacing them.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
