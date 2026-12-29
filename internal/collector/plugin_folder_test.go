package collector

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
	"missioncontrol/providers/contracts"
)

func writeAll(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (w *pluginWorld) found() plugin.Folder {
	w.Helper()
	b, _ := json.Marshal(w.d.Status(w.Context()))
	var h struct {
		Health struct {
			Folder *plugin.Folder `json:"plugin_folder"`
		} `json:"health"`
	}
	if err := json.Unmarshal(b, &h); err != nil || h.Health.Folder == nil {
		w.Fatalf("no report of the folder: %v", err)
	}
	return *h.Health.Folder
}

func byKey(a plugin.Ack) map[string]plugin.Installed {
	out := map[string]plugin.Installed{}
	for _, x := range a.Installed {
		out[x.Key] = x
	}
	return out
}

const testSkill = "---\nname: tidy\ndescription: Use when a query is hard to read.\n---\nThe text.\n"

func TestPluginsComeFromTheFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeAll(t, filepath.Join(dir, "hello"), helloFiles(t, nil))
	writeAll(t, filepath.Join(dir, "tidy"), map[string]string{"SKILL.md": testSkill, "run.sh": "echo"})
	writeAll(t, filepath.Join(dir, "broken"), map[string]string{".mcp.json": "{}"})
	writeAll(t, filepath.Join(dir, "twice"), helloFiles(t, nil))
	writeAll(t, filepath.Join(dir, "tests"), map[string]string{"a.py": "x"})
	w := newPluginWorld(t, dir)
	l := byKey(w.ask(plugin.Command{Op: plugin.OpList}, nil))
	if len(l) != 2 || l["hello"].Status != plugin.Pending || l["tidy"].Status != plugin.Pending || !l["tidy"].Manifest.IsSkill() {
		t.Fatalf("after the start: %+v", l)
	}
	f := w.found()
	if f.Path != dir || len(f.Found) != 2 || len(f.Problems) != 2 || f.Problems[0].Folder != "broken" || f.Problems[1].Issues[0].Code != plugin.DuplicateName || !slices.Equal(f.Skipped, []string{"tests"}) {
		t.Errorf("report: %+v", f)
	}

	// Settings and secrets survive a change of the code, the approval does not. Both connections
	// of the plugin get it.
	hello := l["hello"]
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: hello.ID, Config: map[string]any{"greeting": "Chào"}, Secrets: plugin.Secrets{"sample_secret": ptr(canary)}}, nil)
	w.ask(plugin.Command{Op: plugin.OpCopy, ID: uuid.New(), From: hello.ID, Key: "hello-two"}, nil)
	if a := w.ask(plugin.Command{Op: plugin.OpApprove, ID: hello.ID, Digest: hello.Digest}, nil); byKey(a)["hello"].Status != plugin.Approved {
		t.Fatalf("%+v", a)
	}
	if l = byKey(w.ask(plugin.Command{Op: plugin.OpScan}, nil)); l["hello"].Status != plugin.Approved || len(l) != 3 {
		t.Errorf("a look without a change: %+v", l)
	}
	writeAll(t, filepath.Join(dir, "hello"), edited(t, ".claude-plugin/plugin.json", `"1.0.0"`, `"1.1.0"`))
	l = byKey(w.ask(plugin.Command{Op: plugin.OpScan}, nil))
	if x := l["hello"]; x.ID != hello.ID || x.Version != "1.1.0" || x.Status != plugin.Pending || x.Config["greeting"] != "Chào" || len(x.SecretsSet) != 1 || l["hello-two"].Version != "1.1.0" {
		t.Errorf("after a change: %+v", l)
	}

	// The documents can be read before the approval.
	a := w.ask(plugin.Command{Op: plugin.OpDocs, ID: l["tidy"].ID}, nil)
	if len(a.Docs) != 1 || a.Docs[0].Text != testSkill {
		t.Errorf("documents: %+v", a.Docs)
	}

	// Without its last connection a plugin of the folder has an empty one. Without its folder a
	// connection stays.
	w.ask(plugin.Command{Op: plugin.OpRemove, ID: l["hello-two"].ID}, nil)
	now := byKey(w.ask(plugin.Command{Op: plugin.OpRemove, ID: hello.ID}, nil))["hello"]
	if now.ID == hello.ID || now.ID == uuid.Nil || len(now.Config) != 0 || len(now.SecretsSet) != 0 {
		t.Errorf("after the removal: %+v", now)
	}
	if err := os.RemoveAll(filepath.Join(dir, "tidy")); err != nil {
		t.Fatal(err)
	}
	if l = byKey(w.ask(plugin.Command{Op: plugin.OpScan}, nil)); l["tidy"].ID == uuid.Nil {
		t.Error("the skill is gone with its folder")
	}
}

func TestGuidesOfARun(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	host := "db.invalid"
	files := helloFiles(t, map[string]string{"docs/more.md": "More"})
	writeAll(t, filepath.Join(dir, "hello"), files)
	writeAll(t, filepath.Join(dir, "tidy"), map[string]string{"SKILL.md": testSkill, "run.sh": "echo"})
	w := newPluginWorld(t, dir)
	l := byKey(w.ask(plugin.Command{Op: plugin.OpList}, nil))
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: l["hello"].ID, Config: map[string]any{"greeting": "https://" + host + ":8443/x"}}, nil)
	var refs []contracts.PluginRef
	for _, x := range byKey(w.ask(plugin.Command{Op: plugin.OpList}, nil)) {
		w.ask(plugin.Command{Op: plugin.OpApprove, ID: x.ID, Digest: x.Digest}, nil)
		refs = append(refs, ref(x))
	}
	run := func(prompt string, f func(*contracts.ExecSpec)) (contracts.ExecSpec, contracts.RunHooks) {
		t.Helper()
		s := w.run(prompt, f)
		w.srv.WaitEvent(t, "end", func(e event.Event) bool {
			return e.Type == event.ExecutionUpdated && *e.ExecutionID == s.ExecutionID && strings.Contains(string(e.Payload), event.StatusCompleted)
		})
		w.agent.mu.Lock()
		defer w.agent.mu.Unlock()
		return w.agent.spec[s.ExecutionID], w.agent.runs[s.ExecutionID]
	}
	spec, hooks := run("one", func(s *contracts.ExecSpec) {
		s.Plugins, s.DataThroughPlugins, s.Instructions, s.Agents = refs, true, "Before.", []contracts.AgentDef{{Key: "a", Prompt: "Role."}}
	})
	guide := filepath.Join(hooks.Dir, "plugins")
	for _, want := range []string{"Before.", "amc-plugin-hello", "say_hello", filepath.Join(guide, "hello", "README.md"), filepath.Join(guide, "tidy", "SKILL.md"), "only through the tools", "Use when a query is hard to read."} {
		if !strings.Contains(spec.Instructions, want) || want != "Before." && !strings.Contains(spec.Agents[0].Prompt, want) {
			t.Errorf("%q is not in the instructions:\n%s", want, spec.Instructions)
		}
	}
	if !slices.Contains(spec.AddDirs, guide) || len(hooks.Servers) != 1 || !slices.Contains(hooks.Servers[0].Reads, "say_hello") {
		t.Errorf("%q %+v", spec.AddDirs, hooks.Servers)
	}
	if hooks.Guard == nil || !slices.Contains(hooks.Guard.Hosts, host) {
		t.Errorf("guard: %+v", hooks.Guard)
	}
	if spec, hooks = run("two", func(s *contracts.ExecSpec) {}); spec.Instructions != "" || hooks.Guard != nil || len(spec.AddDirs) != 0 {
		t.Errorf("a run without plugins: %+v %+v", spec, hooks.Guard)
	}
	if spec, _ = run("three", func(s *contracts.ExecSpec) { s.DataThroughPlugins = true }); !strings.Contains(spec.Instructions, "which plugin or which connection is missing") {
		t.Errorf("the rule without a plugin: %q", spec.Instructions)
	}
}

func TestWriteGuides(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := helloFiles(t, map[string]string{"skills/x/SKILL.md": strings.Replace(testSkill, "tidy", "x", 1), "skills/x/a.txt": "a"})
	writeAll(t, filepath.Join(dir, "hello"), files)
	w := newPluginWorld(t, dir)
	p := w.one(w.ask(plugin.Command{Op: plugin.OpList}, nil))
	x := &run{ctx: t.Context(), spec: contracts.ExecSpec{Plugins: []contracts.PluginRef{ref(p)}}}
	out := t.TempDir()
	if l := w.d.runner.writeGuides(x, out); len(l) != 0 {
		t.Errorf("a plugin without approval gives a guide: %+v", l)
	}
	w.approve(p.ID)
	if l := w.d.runner.writeGuides(x, out); len(l) != 1 || len(l[0].docs) != 1 {
		t.Fatalf("%+v", l)
	}
	var got []string
	for name := range maps.Keys(files) {
		if fileExists(filepath.Join(out, "hello", filepath.FromSlash(name))) {
			got = append(got, name)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"README.md", "skills/x/SKILL.md", "skills/x/a.txt"}) {
		t.Errorf("the agent sees %q", got)
	}
}

func TestHostsIn(t *testing.T) {
	t.Parallel()
	for _, x := range []struct{ name, value, want string }{
		{"base_url", "https://ui.example.com/x", "ui.example.com"},
		{"brokers", "a.example.com:9092, B.example.com:9092", "a.example.com b.example.com"},
		{"anything", "db.example.com:1521/SVC", "db.example.com"},
		{"dsn", "jdbc:oracle:thin:@db.example.com:1521:SVC", "db.example.com"},
		{"dsn", "mongodb://a.example.com:27017,b.example.com:27017/x", "a.example.com b.example.com"},
		{"host", "10.1.2.3", "10.1.2.3"},
		{"host", "db.example.com", "db.example.com"},
		{"host", "localhost", ""},
		{"url", "http://127.0.0.1:8080", ""},
		{"topics", "orders.v1.xml", ""},
		{"schema", "T1", ""},
	} {
		if got := strings.Join(hostsIn(x.name, x.value), " "); got != x.want {
			t.Errorf("%s %q: %q, want %q", x.name, x.value, got, x.want)
		}
	}
}
