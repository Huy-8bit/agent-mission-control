package claudecode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"missioncontrol/internal/collector/ipc"
)

// hookEvents are the documented hook events that the adapter reads.
var hookEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PermissionDenied",
	"PostToolUse", "PostToolUseFailure", "PostToolBatch", "SubagentStart", "SubagentStop",
	"TaskCreated", "TaskCompleted", "Notification", "Stop", "StopFailure", "SessionEnd",
}

const hookTimeout = 10

type hookEntry struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	Async   bool   `json:"async,omitempty"`
	Timeout int    `json:"timeout"`
}

type hookGroup struct {
	Hooks []hookEntry `json:"hooks"`
}

func managedHooks(command string, approvalTimeout int) map[string][]hookGroup {
	out := map[string][]hookGroup{}
	for _, e := range hookEvents {
		h := hookEntry{Type: "command", Command: command, Timeout: hookTimeout}
		if e == "PermissionRequest" {
			h.Timeout = approvalTimeout
		}
		out[e] = []hookGroup{{Hooks: []hookEntry{h}}}
	}
	return out
}

var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:=@%+-]+$`)

// ShellCommand quotes an argument array, because a hook command is a shell string.
func ShellCommand(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		switch {
		case plainWord.MatchString(a):
			out[i] = a
		case runtime.GOOS == "windows":
			out[i] = `"` + a + `"`
		default:
			out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(out, " ")
}

// ours recognizes an entry that this program wrote, also from another location.
var ours = regexp.MustCompile(`(?:^|[/\\'"])amc(?:\.exe)?['"]? hook ` + regexp.QuoteMeta(ID) + `$`)

// ObservationHooks returns the settings fragment that observes all sessions. The
// hooks are asynchronous, so they never hold up the agent.
func ObservationHooks(amc string) ([]byte, error) {
	o := &object{}
	hooks, err := addHooks(&object{}, amc)
	if err != nil {
		return nil, err
	}
	o.set("hooks", hooks.raw())
	return indent(o.raw())
}

// Integrate adds the observation hooks to a settings file, or removes them. Everything
// else in the file stays, in its order. It returns the backup path, or "" if nothing
// had to change.
func Integrate(path, amc string, remove bool) (backup string, err error) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // keep a linked settings file linked
	}
	old, err := os.ReadFile(path)
	mode := os.FileMode(0o600)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if remove {
			return "", nil
		}
		old = nil
	case err != nil:
		return "", err
	default:
		if st, err := os.Stat(path); err == nil {
			mode = st.Mode().Perm()
		}
	}
	doc := &object{}
	if len(bytes.TrimSpace(old)) > 0 {
		if doc, err = parseObject(old); err != nil {
			return "", fmt.Errorf("%s is not a plain JSON object, so it was not changed: %w", path, err)
		}
	}
	before := string(doc.raw())
	hooks := &object{}
	if raw, ok := doc.get("hooks"); ok {
		if hooks, err = parseObject(raw); err != nil {
			return "", fmt.Errorf("%s: \"hooks\" is not an object, so it was not changed: %w", path, err)
		}
	}
	had := len(hooks.keys) > 0
	if hooks, err = removeHooks(hooks); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if !remove {
		if hooks, err = addHooks(hooks, amc); err != nil {
			return "", fmt.Errorf("%s: %w", path, err)
		}
	}
	if len(hooks.keys) > 0 {
		doc.set("hooks", hooks.raw())
	} else if had {
		doc.remove("hooks")
	}
	if string(doc.raw()) == before {
		return "", nil
	}
	out, err := indent(doc.raw())
	if err != nil {
		return "", err
	}
	if old != nil {
		backup = path + ".amc-backup-" + time.Now().UTC().Format("20060102T150405.000Z")
		if err := ipc.WriteFileAtomic(backup, old, mode); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	return backup, ipc.WriteFileAtomic(path, out, mode)
}

func addHooks(hooks *object, amc string) (*object, error) {
	cmd := ShellCommand([]string{amc, "hook", ID})
	if !ours.MatchString(cmd) {
		return nil, fmt.Errorf("the command must be named amc, not %q", filepath.Base(amc))
	}
	group, err := marshal(hookGroup{Hooks: []hookEntry{{Type: "command", Command: cmd, Async: true, Timeout: hookTimeout}}})
	if err != nil {
		return nil, err
	}
	for _, e := range hookEvents {
		var groups []json.RawMessage
		if raw, ok := hooks.get(e); ok {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return nil, fmt.Errorf("hooks.%s is not a list", e)
			}
		}
		b, err := marshal(append(groups, group))
		if err != nil {
			return nil, err
		}
		hooks.set(e, b)
	}
	return hooks, nil
}

// removeHooks drops our entries. A group or event is dropped only if that empties it.
func removeHooks(hooks *object) (*object, error) {
	for _, e := range append([]string{}, hooks.keys...) {
		raw, _ := hooks.get(e)
		var groups []json.RawMessage
		if json.Unmarshal(raw, &groups) != nil {
			continue // not ours, and not for us to repair
		}
		kept, changed := []json.RawMessage{}, false
		for _, g := range groups {
			group, err := parseObject(g)
			if err != nil {
				kept = append(kept, g)
				continue
			}
			list, _ := group.get("hooks")
			var entries []json.RawMessage
			if json.Unmarshal(list, &entries) != nil {
				kept = append(kept, g)
				continue
			}
			left := []json.RawMessage{}
			for _, x := range entries {
				var h hookEntry
				if json.Unmarshal(x, &h) == nil && ours.MatchString(h.Command) {
					continue
				}
				left = append(left, x)
			}
			if len(left) == len(entries) {
				kept = append(kept, g)
				continue
			}
			changed = true
			if len(left) > 0 {
				b, err := marshal(left)
				if err != nil {
					return nil, err
				}
				group.set("hooks", b)
				kept = append(kept, group.raw())
			}
		}
		if !changed {
			continue
		}
		if len(kept) == 0 {
			hooks.remove(e)
			continue
		}
		b, err := marshal(kept)
		if err != nil {
			return nil, err
		}
		hooks.set(e, b)
	}
	return hooks, nil
}

// object is a JSON object that keeps the order of its keys.
type object struct {
	keys []string
	vals map[string]json.RawMessage
}

func parseObject(b []byte) (*object, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	if t != json.Delim('{') {
		return nil, errors.New("not an object")
	}
	o := &object{}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		o.set(k.(string), v)
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("text after the object")
	}
	return o, nil
}

func (o *object) get(k string) (json.RawMessage, bool) { v, ok := o.vals[k]; return v, ok }

func (o *object) set(k string, v json.RawMessage) {
	if o.vals == nil {
		o.vals = map[string]json.RawMessage{}
	}
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *object) remove(k string) {
	delete(o.vals, k)
	for i, x := range o.keys {
		if x == k {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o *object) raw() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range o.keys {
		if i > 0 {
			b.WriteByte(',')
		}
		key, _ := marshal(k)
		b.Write(key)
		b.WriteByte(':')
		_ = json.Compact(&b, o.vals[k])
	}
	b.WriteByte('}')
	return b.Bytes()
}

func marshal(v any) (json.RawMessage, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

func indent(b []byte) ([]byte, error) {
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		return nil, err
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}
