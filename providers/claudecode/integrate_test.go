package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const userSettings = `{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls:*)"], "note": "a < b && c"},
  "hooks": {
    "Stop": [{"matcher": "", "hooks": [{"type": "command", "command": "say done"}]}],
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "check.sh", "timeout": 5}]}]
  },
  "big": 12345678901234567890
}
`

func TestIntegrate(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "settings.json")
	read := func() string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if err := os.WriteFile(path, []byte(userSettings), 0o640); err != nil {
		t.Fatal(err)
	}
	backup, err := Integrate(path, "/opt/a b/amc", false)
	if err != nil || backup == "" {
		t.Fatal(backup, err)
	}
	if b, _ := os.ReadFile(backup); string(b) != userSettings {
		t.Error("the backup differs from the original")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	first := read()
	for _, want := range []string{"say done", "check.sh", "a < b && c", "12345678901234567890", `'/opt/a b/amc' hook claude-code`} {
		if !strings.Contains(first, want) {
			t.Errorf("%q is missing", want)
		}
	}
	if strings.Index(first, `"model"`) > strings.Index(first, `"permissions"`) || strings.Index(first, `"hooks"`) > strings.Index(first, `"big"`) {
		t.Error("the order of the keys changed")
	}
	var s struct {
		Hooks map[string][]hookGroup `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(first), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Hooks) != len(hookEvents) || len(s.Hooks["Stop"]) != 2 {
		t.Errorf("hooks: %+v", s.Hooks)
	}
	for e, g := range s.Hooks {
		if h := g[len(g)-1].Hooks[0]; !h.Async {
			t.Errorf("%s is not asynchronous", e)
		}
	}
	if backup, err = Integrate(path, "/opt/a b/amc", false); err != nil || backup != "" || read() != first {
		t.Error("the second call changed something", backup, err)
	}
	// A new location replaces the old entries.
	if _, err = Integrate(path, "/usr/local/bin/amc", false); err != nil || strings.Contains(read(), "/opt/a b") || strings.Count(read(), "hook claude-code") != len(hookEvents) {
		t.Error("the old location is still there", err)
	}
	if _, err = Integrate(path, "", true); err != nil {
		t.Fatal(err)
	}
	var got, orig any
	_ = json.Unmarshal([]byte(read()), &got)
	_ = json.Unmarshal([]byte(userSettings), &orig)
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(orig)
	if string(a) != string(b) {
		t.Errorf("after remove:\n%s\nwant\n%s", a, b)
	}
}

func TestIntegrateSpecialFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "new.json")
	if backup, err := Integrate(path, "/opt/amc", false); err != nil || backup != "" {
		t.Fatal(backup, err)
	}
	if _, err := Integrate(path, "", true); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.TrimSpace(string(b)) != "{}" {
		t.Errorf("%s", b)
	}
	for _, bad := range []string{`// comment
{}`, `[]`, `{"hooks":[]}`, `{"hooks":{"Stop":{}}}`, `{} {}`} {
		p := filepath.Join(dir, "bad.json")
		_ = os.WriteFile(p, []byte(bad), 0o600)
		if _, err := Integrate(p, "/opt/amc", false); err == nil {
			t.Errorf("%s was changed", bad)
		}
		if b, _ := os.ReadFile(p); string(b) != bad {
			t.Errorf("%s became %s", bad, b)
		}
	}
	// A linked settings file stays a link.
	real, link := filepath.Join(dir, "real.json"), filepath.Join(dir, "link.json")
	_ = os.WriteFile(real, []byte("{}"), 0o600)
	if os.Symlink(real, link) == nil {
		if _, err := Integrate(link, "/opt/amc", false); err != nil {
			t.Fatal(err)
		}
		if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
			t.Error("the link was replaced")
		}
	}
	if _, err := Integrate(filepath.Join(dir, "x.json"), "/tmp/cli.test", false); err == nil {
		t.Error("a command that cannot be recognized later was accepted")
	}
}
