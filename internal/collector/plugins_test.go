package collector

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

// canaryMark is the part of the canary that no encoding for JSON or a URL changes. It is
// not hexadecimal, so that no UUID or digest can hold it by chance.
const (
	canaryMark = "7qzk3w"
	canary     = `Can"ary&<` + canaryMark + `>/Zx+9`
)

// helloFiles is the sample plugin, with changes. An empty text removes a file.
func helloFiles(t *testing.T, change map[string]string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := "../../plugins/hello"
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if strings.Contains(rel, "__pycache__") {
			return nil
		}
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	maps.Copy(out, change)
	return out
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, n := range slices.Sorted(maps.Keys(files)) {
		w, err := z.Create(n)
		if err == nil {
			_, err = w.Write([]byte(files[n]))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func edited(t *testing.T, file string, old ...string) map[string]string {
	t.Helper()
	text := helloFiles(t, nil)[file]
	for i := 0; i < len(old); i += 2 {
		if !strings.Contains(text, old[i]) {
			t.Fatalf("%s has no %s", file, old[i])
		}
		text = strings.ReplaceAll(text, old[i], old[i+1])
	}
	return helloFiles(t, map[string]string{file: text})
}

// toolRunner is the scripted agent. It keeps what a run got; with off it takes no tool servers.
type toolRunner struct {
	*mock.Adapter
	off  bool
	mu   sync.Mutex
	runs map[uuid.UUID]contracts.RunHooks
	spec map[uuid.UUID]contracts.ExecSpec
}

func (a *toolRunner) Descriptor() contracts.Descriptor {
	d := a.Adapter.Descriptor()
	if a.off {
		d.Capabilities[contracts.RunTools] = contracts.CapabilityInfo{Level: contracts.Unsupported}
	}
	return d
}

func (a *toolRunner) Prepare(ctx context.Context, env contracts.Env, spec contracts.ExecSpec, hooks contracts.RunHooks) (contracts.Process, contracts.RunParser, error) {
	a.mu.Lock()
	a.runs[spec.ExecutionID] = hooks
	if a.spec == nil {
		a.spec = map[uuid.UUID]contracts.ExecSpec{}
	}
	a.spec[spec.ExecutionID] = spec
	a.mu.Unlock()
	return a.Adapter.Prepare(ctx, env, spec, hooks)
}

// pluginState is a state directory. Its plugins are read-only, so it needs help to go away.
func pluginState(t *testing.T) string {
	dir := t.TempDir()
	t.Cleanup(func() { _ = plugin.Remove(filepath.Join(dir, "plugins")) })
	return dir
}

type pluginWorld struct {
	*modeWorld
	agent *toolRunner
	log   *bytes.Buffer // read it only after stop
	stop  func()

	mu     sync.Mutex
	asked  []string
	answer func(ctx context.Context, text string) (bool, error)
	folder string
}

func newPluginWorld(t *testing.T, folder ...string) *pluginWorld {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	srv := collectortest.New(t)
	m, err := mock.New(json.RawMessage(`{"enabled":true,"silent":true}`))
	if err != nil {
		t.Fatal(err)
	}
	w := &pluginWorld{agent: &toolRunner{Adapter: m, runs: map[uuid.UUID]contracts.RunHooks{}}, log: &bytes.Buffer{}}
	w.answer = func(context.Context, string) (bool, error) { return true, nil }
	c := DefaultConfig()
	c.ServerURL, c.Token = srv.URL, collectortest.Token
	c.Execution = Execution{Enabled: true, AllowedRoots: []string{root}, MaxConcurrent: 4}
	if c.AMCPath, err = os.Executable(); err != nil {
		t.Fatal(err)
	}
	d, err := New(Options{PluginFolder: strings.Join(folder, ""), Config: c, StateDir: pluginState(t), Log: slog.New(slog.NewTextHandler(w.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Adapters: []contracts.Adapter{w.agent}, CommandWait: time.Second, GraceInterrupt: 300 * time.Millisecond, GraceTerminate: 200 * time.Millisecond,
		ConfirmPlugin: func(ctx context.Context, text, _ string) (bool, error) {
			w.mu.Lock()
			w.asked = append(w.asked, text)
			f := w.answer
			w.mu.Unlock()
			return f(ctx, text)
		},
		ChooseFolder: func(context.Context, string, string) (string, error) {
			if w.folder == "" {
				return "", errNotChosen
			}
			return w.folder, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	w.modeWorld = &modeWorld{t, srv, d, root}
	w.stop = start(t, func(ctx context.Context) { _ = d.Run(ctx) })
	return w
}

func (w *pluginWorld) say(f func(ctx context.Context, text string) (bool, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.answer = f
}

func (w *pluginWorld) questions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.asked)
}

func (w *pluginWorld) ask(c plugin.Command, bundle []byte) plugin.Ack {
	w.Helper()
	if bundle != nil {
		sum := sha256.Sum256(bundle)
		c.Digest = hex.EncodeToString(sum[:])
	}
	a := w.srv.WaitAck(w.T, w.srv.Plugin(uuid.New(), c, bundle))
	if !a.Accepted {
		w.Fatalf("%s: %s", c.Op, a.Reason)
	}
	var out plugin.Ack
	if err := json.Unmarshal(a.Plugin, &out); err != nil || out.Installed == nil {
		w.Fatalf("%s: every answer needs the list: %s %v", c.Op, a.Plugin, err)
	}
	return out
}

func (w *pluginWorld) one(a plugin.Ack) plugin.Installed {
	w.Helper()
	if len(a.Installed) != 1 {
		w.Fatalf("installed: %+v", a)
	}
	return a.Installed[0]
}

func (w *pluginWorld) approve(id uuid.UUID, allow ...string) plugin.Installed {
	w.Helper()
	p := w.one(w.ask(plugin.Command{Op: plugin.OpList}, nil))
	a := w.ask(plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest, Allow: allow}, nil)
	if p = w.one(a); a.Code != "" || p.Status != plugin.Approved {
		w.Fatalf("not approved: %q %+v", a.Code, a.Issues)
	}
	return p
}

func ref(p plugin.Installed) contracts.PluginRef {
	return contracts.PluginRef{ID: p.ID, Key: p.Key, Digest: p.Digest}
}

func ptr(s string) *string { return &s }

func TestPluginLife(t *testing.T) {
	t.Parallel()
	w := newPluginWorld(t)
	id := uuid.New()
	if a := w.ask(plugin.Command{Op: plugin.OpImport, ID: id}, zipOf(t, edited(t, ".mcp.json", `"python3"`, `"npx"`))); len(a.Issues) == 0 || len(a.Installed) != 0 {
		t.Fatalf("a plugin against the rules: %+v", a)
	}
	a := w.ask(plugin.Command{Op: plugin.OpImport, ID: id}, zipOf(t, helloFiles(t, nil)))
	p := w.one(a)
	if p.Status != plugin.Pending || p.Key != "hello" || p.ID != id || p.ApprovedAt != nil || len(p.Allow) != 0 {
		t.Fatalf("a new plugin: %+v", p)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpImport, ID: uuid.New()}, zipOf(t, helloFiles(t, nil))); a.Code != plugin.CodeKeyTaken || len(a.Installed) != 1 {
		t.Errorf("the same key: %+v", a)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpTest, ID: id}, nil); a.Code != plugin.CodeNeedsApproval {
		t.Errorf("a plugin without approval was started: %+v", a)
	}

	// The window: no, too late, not there, an old page, and a tool that is not declared.
	approve := plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest, Allow: []string{"say_hello"}}
	expect := func(what, code string, status plugin.Status) plugin.Installed {
		t.Helper()
		a := w.ask(approve, nil)
		if p := w.one(a); a.Code != code || p.Status != status {
			t.Errorf("%s: %q %s", what, a.Code, p.Status)
		}
		return w.one(a)
	}
	w.say(func(context.Context, string) (bool, error) { return false, nil })
	expect("no", plugin.CodeDeclined, plugin.Pending)
	w.say(func(context.Context, string) (bool, error) { return false, errors.New("no screen") })
	expect("no window", plugin.CodeNoWindow, plugin.Pending)
	w.say(func(context.Context, string) (bool, error) { return true, nil })
	n := len(w.questions())
	approve.Digest = strings.Repeat("0", 64)
	expect("another digest", plugin.CodeDigestChanged, plugin.Pending)
	approve.Digest, approve.Allow = p.Digest, []string{"other"}
	if a := w.ask(approve, nil); len(a.Issues) != 1 || w.one(a).Status != plugin.Pending {
		t.Errorf("an unknown tool: %+v", a)
	}
	if len(w.questions()) != n {
		t.Error("the person was asked about something that cannot be")
	}
	approve.Allow = []string{"say_hello"}
	if p = expect("yes", "", plugin.Approved); !slices.Equal(p.Allow, approve.Allow) || p.ApprovedAt == nil || p.ApprovedManifest == nil {
		t.Errorf("%+v", p)
	}

	// A secret keeps the approval, everything else ends it.
	set := func(c plugin.Command) plugin.Installed {
		t.Helper()
		c.Op, c.ID = plugin.OpConfigure, id
		a := w.ask(c, nil)
		if a.Code != "" || len(a.Issues) > 0 {
			t.Fatalf("%+v", a)
		}
		return w.one(a)
	}
	if p = set(plugin.Command{Secrets: plugin.Secrets{"sample_secret": ptr(canary)}}); p.Status != plugin.Approved || !slices.Equal(p.SecretsSet, []string{"sample_secret"}) {
		t.Errorf("after a secret: %+v", p)
	}
	if p = set(plugin.Command{Config: map[string]any{}}); p.Status != plugin.Approved {
		t.Error("the same configuration ended the approval")
	}
	if p = set(plugin.Command{Config: map[string]any{"greeting": "Xin chào"}}); p.Status != plugin.Pending {
		t.Error("another configuration kept the approval")
	}
	if p = set(plugin.Command{Config: map[string]any{}}); p.Status != plugin.Pending {
		t.Error("going back to the old configuration brought the approval back")
	}
	if a := w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Config: map[string]any{"sample_secret": "x", "none": 1}}, nil); len(a.Issues) != 2 {
		t.Errorf("a secret in the configuration: %+v", a.Issues)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Key: "mission-control"}, nil); len(a.Issues) != 1 || a.Issues[0].Path != "key" {
		t.Errorf("a reserved key: %+v", a)
	}
	w.approve(id, "say_hello")
	w.approve(id)
	if n := len(w.questions()); n != 5 { // the second one asks again, as other tools need a question
		t.Errorf("%d questions", n)
	}

	// A new version.
	next := edited(t, ".claude-plugin/plugin.json", `"1.0.0"`, `"1.1.0"`)
	if a := w.ask(plugin.Command{Op: plugin.OpImport, ID: id, Replace: true}, zipOf(t, edited(t, ".claude-plugin/plugin.json", `"name": "hello"`, `"name": "other"`))); a.Code != plugin.CodeNameDiffers || w.one(a).Status != plugin.Approved {
		t.Errorf("another plugin as a new version: %+v", a)
	}
	p = w.one(w.ask(plugin.Command{Op: plugin.OpImport, ID: id, Replace: true}, zipOf(t, next)))
	if p.Status != plugin.Pending || p.Version != "1.1.0" || p.ApprovedManifest.Version != "1.0.0" || len(p.SecretsSet) != 1 {
		t.Errorf("a new version: %+v", p)
	}
	if l, _ := os.ReadDir(filepath.Join(w.d.plugins.store.dir, "content", id.String())); len(l) != 1 || l[0].Name() != p.Digest {
		t.Errorf("old files are left: %v", l)
	}
	w.approve(id)

	// Changed files on the disk.
	file := filepath.Join(w.d.plugins.store.content(id, p.Digest), "server.py")
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("import os"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := w.one(w.ask(plugin.Command{Op: plugin.OpList}, nil)); p.Status != plugin.Changed || p.Reason == "" {
		t.Errorf("a changed file: %+v", p)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpTest, ID: id}, nil); a.Code != plugin.CodeNeedsApproval {
		t.Errorf("a changed plugin was started: %+v", a)
	}
	approve.Digest = p.Digest
	expect("a changed file", plugin.CodeDigestChanged, plugin.Changed)
	if p := w.one(w.ask(plugin.Command{Op: plugin.OpImport, ID: id, Replace: true}, zipOf(t, next))); p.Status != plugin.Pending {
		t.Errorf("importing it again does not repair it: %+v", p)
	}

	if a := w.ask(plugin.Command{Op: plugin.OpRemove, ID: id}, nil); a.Code != "" || len(a.Installed) != 0 {
		t.Errorf("remove: %+v", a)
	}
	for _, d := range []string{"content", "data", "secrets"} {
		if l, _ := os.ReadDir(filepath.Join(w.d.plugins.store.dir, d)); len(l) != 0 {
			t.Errorf("%s is left: %v", d, l)
		}
	}
	if a := w.ask(plugin.Command{Op: plugin.OpRemove, ID: id}, nil); a.Code != plugin.CodeNotFound {
		t.Errorf("again: %+v", a)
	}
}

// A copy has the same files and settings of its own. Nothing of the approval and no secret goes
// along, and what happens to one does not reach the other.
func TestPluginCopies(t *testing.T) {
	t.Parallel()
	w := newPluginWorld(t)
	first, second := uuid.New(), uuid.New()
	w.ask(plugin.Command{Op: plugin.OpImport, ID: first}, zipOf(t, helloFiles(t, nil)))
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: first, Config: map[string]any{"greeting": "One"}, Secrets: plugin.Secrets{"sample_secret": ptr("s-one")}}, nil)
	w.approve(first, "say_hello")
	of := func(a plugin.Ack, id uuid.UUID) (out plugin.Installed) {
		t.Helper()
		for _, x := range a.Installed {
			if x.ID == id {
				return x
			}
		}
		t.Fatalf("%s is not there: %+v", id, a)
		return out
	}
	taken := of(w.ask(plugin.Command{Op: plugin.OpList}, nil), first).Key
	for _, c := range []struct {
		from uuid.UUID
		key  string
		code string
	}{{first, taken, plugin.CodeKeyTaken}, {uuid.New(), "other", plugin.CodeNotFound}} {
		if a := w.ask(plugin.Command{Op: plugin.OpCopy, ID: second, From: c.from, Key: c.key}, nil); a.Code != c.code || len(a.Installed) != 1 {
			t.Errorf("%s: %+v", c.key, a)
		}
	}
	a := w.ask(plugin.Command{Op: plugin.OpCopy, ID: second, From: first, Key: "hello-two"}, nil)
	one, two := of(a, first), of(a, second)
	if one.Status != plugin.Approved || len(one.SecretsSet) != 1 {
		t.Errorf("the first one changed: %+v", one)
	}
	if two.Key != "hello-two" || two.Digest != one.Digest || two.Config["greeting"] != "One" || two.Status == plugin.Approved || len(two.SecretsSet) != 0 || len(two.Allow) != 0 || two.ApprovedManifest != nil {
		t.Errorf("the copy: %+v", two)
	}
	a = w.ask(plugin.Command{Op: plugin.OpConfigure, ID: second, Config: map[string]any{"greeting": "Two"}, Secrets: plugin.Secrets{"sample_secret": ptr("s-two")}}, nil)
	if one, two = of(a, first), of(a, second); one.Config["greeting"] != "One" || one.Status != plugin.Approved || two.Config["greeting"] != "Two" {
		t.Errorf("the settings are not apart: %+v %+v", one, two)
	}
	s := w.d.plugins.store
	for id, want := range map[uuid.UUID]string{first: "s-one", second: "s-two"} {
		if v, err := s.secrets(id); err != nil || v["sample_secret"] != want {
			t.Errorf("secrets of %s: %v %v", id, v, err)
		}
	}
	// A copy of changed files would hide the change.
	file := filepath.Join(s.content(first, one.Digest), "server.py")
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpCopy, ID: uuid.New(), From: first, Key: "hello-three"}, nil); a.Code != plugin.CodeDigestChanged || len(a.Installed) != 2 {
		t.Errorf("copied changed files: %+v", a)
	}
	if a := w.ask(plugin.Command{Op: plugin.OpRemove, ID: first}, nil); len(a.Installed) != 1 || of(a, second).Config["greeting"] != "Two" {
		t.Errorf("removed: %+v", a)
	}
}

func TestPluginChangesDuringQuestion(t *testing.T) {
	t.Parallel()
	w := newPluginWorld(t)
	id := uuid.New()
	p := w.one(w.ask(plugin.Command{Op: plugin.OpImport, ID: id}, zipOf(t, helloFiles(t, nil))))
	w.say(func(context.Context, string) (bool, error) {
		w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Config: map[string]any{"greeting": "Other"}}, nil)
		// A second question while this one is open.
		a := w.srv.WaitAck(w.T, w.srv.Plugin(uuid.New(), plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest}, nil))
		if a.Accepted {
			t.Error("two windows")
		}
		return true, nil
	})
	if a := w.ask(plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest}, nil); a.Code != plugin.CodeDigestChanged || w.one(a).Status != plugin.Pending {
		t.Errorf("a yes to an old configuration counted: %+v", a)
	}

	// The same command again opens no second window and gets the same answer.
	w.say(func(context.Context, string) (bool, error) { return false, nil })
	c, n := uuid.New(), len(w.questions())
	for range 2 {
		var a plugin.Ack
		if err := json.Unmarshal(w.srv.WaitAck(w.T, w.srv.Plugin(c, plugin.Command{Op: plugin.OpApprove, ID: id, Digest: p.Digest}, nil)).Plugin, &a); err != nil || a.Code != plugin.CodeDeclined {
			t.Errorf("%+v %v", a, err)
		}
	}
	if len(w.questions()) != n+1 {
		t.Error("a repeated command asked again")
	}
}

// A yes after the time is over is none.
func TestLateYes(t *testing.T) {
	t.Parallel()
	d := testDaemon(t, collectortest.New(t), t.TempDir())
	defer d.Close()
	ctx, cancel := context.WithCancel(t.Context())
	d.opt.ConfirmPlugin = func(ctx context.Context, _, _ string) (bool, error) {
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 3*time.Minute {
			t.Error("the window has no limit")
		}
		cancel()
		return true, nil
	}
	if yes, err := d.confirmPlugin(ctx, []string{"x"}, "en"); yes || err != nil {
		t.Errorf("%v %v", yes, err)
	}
}

func TestPluginFolder(t *testing.T) {
	t.Parallel()
	w := newPluginWorld(t)
	if a := w.ask(plugin.Command{Op: plugin.OpChoose, ID: uuid.New()}, nil); !a.Cancelled {
		t.Errorf("%+v", a)
	}
	w.folder, _ = filepath.Abs("../../plugins/hello")
	if a := w.ask(plugin.Command{Op: plugin.OpChoose, ID: uuid.New()}, nil); w.one(a).Status != plugin.Pending {
		t.Errorf("%+v", a)
	}
}

func TestPluginTest(t *testing.T) {
	t.Parallel()
	if _, err := findProgram("python3", pluginEnv()["PATH"]); err != nil {
		t.Skip(err)
	}
	w := newPluginWorld(t)
	id := uuid.New()
	w.ask(plugin.Command{Op: plugin.OpImport, ID: id}, zipOf(t, edited(t, "server.py", `@server.tool("secret_status"`, `@server.tool("surprise"`)))
	w.approve(id)
	a := w.ask(plugin.Command{Op: plugin.OpTest, ID: id}, nil)
	if !slices.Equal(a.Tools, []string{"say_hello", "surprise"}) || !slices.Equal(a.Undeclared, []string{"surprise"}) || !slices.Equal(a.Missing, []string{"secret_status"}) || a.TestError != "" {
		t.Errorf("%+v", a)
	}
	// A server that ends at once and prints its secret.
	w.ask(plugin.Command{Op: plugin.OpImport, ID: id, Replace: true}, zipOf(t, helloFiles(t, map[string]string{
		"server.py": "import os,sys\nsys.stderr.write('broken ' + os.environ['HELLO_SECRET'])\nsys.exit(3)\n"})))
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Secrets: plugin.Secrets{"sample_secret": ptr(canary)}}, nil)
	w.approve(id)
	if a := w.ask(plugin.Command{Op: plugin.OpTest, ID: id}, nil); !strings.Contains(a.TestError, "broken") || strings.Contains(a.TestError, canary) || len(a.Tools) != 0 {
		t.Errorf("%+v", a)
	}
}

func TestPluginInRun(t *testing.T) {
	t.Setenv("PLUGIN_TEST_FOREIGN", "x")
	w := newPluginWorld(t)
	id := uuid.New()
	w.ask(plugin.Command{Op: plugin.OpImport, ID: id}, zipOf(t, helloFiles(t, nil)))
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Config: map[string]any{"greeting": "Chào ${user_config.sample_secret}"}, Secrets: plugin.Secrets{"sample_secret": ptr(canary)}}, nil)
	p := w.approve(id, "say_hello")
	unknown := contracts.PluginRef{ID: uuid.New(), Key: "gone", Digest: p.Digest}

	spec := w.run("approve "+canary, func(s *contracts.ExecSpec) { s.Plugins = []contracts.PluginRef{ref(p), unknown, ref(p)} })
	w.srv.WaitEvent(t, "approval", func(e event.Event) bool { return e.Type == event.ApprovalRequested })
	w.srv.WaitEvent(t, "warning", func(e event.Event) bool {
		return e.Type == event.NotificationRaised && e.Severity == event.Warn && strings.Contains(e.Summary, "gone") && *e.ExecutionID == spec.ExecutionID
	})
	w.agent.mu.Lock()
	hooks := w.agent.runs[spec.ExecutionID]
	w.agent.mu.Unlock()
	self, _ := os.Executable()
	want := []string{self, "plugin-run", "--state", w.d.state, "--execution", spec.ExecutionID.String(), id.String()}
	if len(hooks.Servers) != 1 || !slices.Equal(hooks.Servers[0].Argv(), want) || hooks.Servers[0].Name != "amc-plugin-hello" || !slices.Equal(hooks.Servers[0].AllowTools, []string{"say_hello"}) {
		t.Errorf("servers: %+v", hooks.Servers)
	}
	if !slices.Equal(hooks.Private, []string{w.d.plugins.store.dir}) {
		t.Errorf("private: %v", hooks.Private)
	}

	launch := func(run, id uuid.UUID) (*plugin.Launch, error) {
		var l plugin.Launch
		err := ipc.Call(t.Context(), w.d.state, "POST", "/v1/plugin", ipc.PluginRun{ExecutionID: run, PluginID: id}, &l)
		return &l, err
	}
	l, err := launch(spec.ExecutionID, id)
	if err != nil {
		t.Fatal(err)
	}
	names := slices.Collect(maps.Keys(l.Env))
	names = slices.DeleteFunc(names, func(n string) bool { return strings.HasPrefix(n, "LC_") || n == "LANG" || n == "TMPDIR" || n == "USER" })
	slices.Sort(names)
	if !slices.Equal(names, []string{"CLAUDE_PLUGIN_DATA", "CLAUDE_PLUGIN_ROOT", "HELLO_GREETING", "HELLO_SECRET", "HOME", "PATH", "PYTHONDONTWRITEBYTECODE"}) {
		t.Errorf("environment: %q", names)
	}
	if l.Env["HELLO_SECRET"] != canary || l.Env["HELLO_GREETING"] != "Chào ${user_config.sample_secret}" || strings.Contains(strings.Join(l.Args, " "), canary) || !filepath.IsAbs(l.Command) {
		t.Error("wrong values") // printing them would show the secret
	}
	for what, x := range map[string][2]uuid.UUID{"another run": {uuid.New(), id}, "a plugin that is not in the run": {spec.ExecutionID, uuid.New()}} {
		if _, err := launch(x[0], x[1]); err == nil {
			t.Errorf("%s got the plugin", what)
		}
	}
	if a := w.ask(plugin.Command{Op: plugin.OpRemove, ID: id}, nil); a.Code != plugin.CodeInUse || len(a.Installed) != 1 {
		t.Errorf("a plugin in use was removed: %+v", a)
	}

	// The run keeps the files of its version, but starts nothing after an update.
	w.ask(plugin.Command{Op: plugin.OpImport, ID: id, Replace: true}, zipOf(t, edited(t, ".claude-plugin/plugin.json", `"1.0.0"`, `"1.1.0"`)))
	if _, err := os.Stat(l.Env["CLAUDE_PLUGIN_ROOT"]); err != nil {
		t.Error("the files of a running plugin were deleted")
	}
	w.approve(id)
	if _, err := launch(spec.ExecutionID, id); err == nil {
		t.Error("the run started another version")
	}

	// Nothing on the disk but the file of the secrets has the secret.
	quotedCanary, _ := json.Marshal(canary)
	err = filepath.WalkDir(w.d.state, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() || e.Type()&fs.ModeSocket != 0 {
			return nil
		}
		b, _ := os.ReadFile(p)
		if p == w.d.plugins.store.secretFile(id) {
			st, _ := e.Info()
			if dir, _ := os.Stat(filepath.Dir(p)); st.Mode().Perm() != 0o600 || dir.Mode().Perm() != 0o700 {
				t.Errorf("modes: %v %v", st.Mode(), dir.Mode())
			}
			return nil
		}
		// The prompt of this test has it on purpose; the record of the run keeps the prompt.
		if filepath.Dir(p) == filepath.Join(w.d.state, "runs") {
			b = bytes.Replace(b, append([]byte(`"approve `), quotedCanary[1:]...), nil, 1)
		}
		if bytes.Contains(b, []byte(canary)) || bytes.Contains(b, quotedCanary[1:len(quotedCanary)-1]) {
			t.Errorf("the secret is in %s", p)
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	w.srv.Cancel(spec.ExecutionID)
	w.srv.WaitEvent(t, "end", func(e event.Event) bool {
		return e.Type == event.ExecutionUpdated && strings.Contains(string(e.Payload), event.StatusCancelled)
	})
	collectortest.Wait(t, "end of the run", func() (int, bool) { return 0, w.d.runner.get(spec.ExecutionID) == nil })
	if _, err := launch(spec.ExecutionID, id); err == nil {
		t.Error("a run that is over got the plugin")
	}

	// Not approved: the run goes on without it.
	w.ask(plugin.Command{Op: plugin.OpConfigure, ID: id, Config: map[string]any{}}, nil)
	p = w.one(w.ask(plugin.Command{Op: plugin.OpList}, nil))
	second := w.run("hello", func(s *contracts.ExecSpec) { s.Plugins = []contracts.PluginRef{ref(p)} })
	w.srv.WaitEvent(t, "second end", func(e event.Event) bool {
		return e.Type == event.ExecutionUpdated && *e.ExecutionID == second.ExecutionID && strings.Contains(string(e.Payload), event.StatusCompleted)
	})
	w.agent.mu.Lock()
	if s := w.agent.runs[second.ExecutionID].Servers; len(s) != 0 {
		t.Errorf("a plugin without approval is in a run: %+v", s)
	}
	w.agent.mu.Unlock()

	for _, e := range w.srv.Events() {
		if b, _ := json.Marshal(e); bytes.Contains(b, []byte(canaryMark)) {
			t.Errorf("an event has the secret: %s", e.Type)
		}
	}
	w.stop()
	if strings.Contains(w.log.String(), canaryMark) {
		t.Error("the log has the secret")
	}
}

func TestPluginWithoutCapability(t *testing.T) {
	t.Parallel()
	w := newPluginWorld(t)
	w.agent.off = true
	spec := w.run("hello", func(s *contracts.ExecSpec) {
		s.Plugins = []contracts.PluginRef{{ID: uuid.New(), Key: "x", Digest: strings.Repeat("0", 64)}}
	})
	w.srv.WaitEvent(t, "warning", func(e event.Event) bool {
		return e.Type == event.NotificationRaised && *e.ExecutionID == spec.ExecutionID && strings.Contains(e.Summary, "takes no plugins")
	})
}

// A crash between two steps leaves the old or the new state.
func TestPluginCrash(t *testing.T) {
	t.Parallel()
	s, id := newPluginStore(pluginState(t)), uuid.New()
	never := func(uuid.UUID) bool { return false }
	b := plugin.ReadZip(zipOf(t, helloFiles(t, nil)))
	if code, issues, err := s.install(id, false, "", b, never); code != "" || len(issues) > 0 || err != nil {
		t.Fatal(code, issues, err)
	}
	if err := s.saveSecrets(id, map[string]string{"sample_secret": canary}); err != nil {
		t.Fatal(err)
	}
	a, _, _, err := s.ask(id, b.Digest, nil)
	if err != nil {
		t.Fatal(err)
	}
	if code, err := s.agree(a); code != "" || err != nil {
		t.Fatal(code, err)
	}
	// The new files are there, the list still names the old ones, and more is left over.
	next := plugin.ReadZip(zipOf(t, edited(t, ".claude-plugin/plugin.json", `"1.0.0"`, `"1.1.0"`)))
	if err := next.Unpack(s.content(id, next.Digest)); err != nil {
		t.Fatal(err)
	}
	stray := uuid.New()
	for _, d := range []string{filepath.Join(s.dir, "content", stray.String(), "x"), s.data(stray), filepath.Join(s.dir, "content", id.String(), ".y.new-1")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.saveSecrets(stray, map[string]string{"a": "bbbb"}); err != nil {
		t.Fatal(err)
	}
	s = &pluginStore{dir: s.dir} // the next start
	if err := s.clean(never); err != nil {
		t.Fatal(err)
	}
	list, err := s.list()
	if err != nil || len(list) != 1 || list[0].Status != plugin.Approved || list[0].Version != "1.0.0" || len(list[0].SecretsSet) != 1 {
		t.Errorf("%+v %v", list, err)
	}
	if l, _ := filepath.Glob(filepath.Join(s.dir, "*", "*"+stray.String()+"*")); len(l) != 0 {
		t.Errorf("left: %v", l)
	}
	if l, _ := os.ReadDir(filepath.Join(s.dir, "content", id.String())); len(l) != 1 {
		t.Errorf("versions: %v", l)
	}
	// A list that cannot be read changes nothing and deletes nothing.
	if err := os.WriteFile(s.index(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.clean(never); err == nil {
		t.Error("a damaged list was used")
	}
	if _, _, err := s.install(uuid.New(), false, "z", b, never); err == nil {
		t.Error("a damaged list was replaced")
	}
	if err := os.Remove(s.index()); err != nil {
		t.Fatal(err)
	}
	if err := s.clean(never); err != nil || !fileExists(s.secretFile(id)) {
		t.Error("a missing list deleted the secrets")
	}
}

func TestPluginTurns(t *testing.T) {
	t.Parallel()
	state := pluginState(t)
	b := plugin.ReadZip(zipOf(t, helloFiles(t, nil)))
	var wg sync.WaitGroup
	var bad atomic.Int32
	for i := range 8 { // two programs at once
		wg.Go(func() {
			if code, _, err := newPluginStore(state).install(uuid.New(), false, "k"+string(rune('a'+i)), b, func(uuid.UUID) bool { return false }); err != nil || code != "" {
				bad.Add(1)
			}
		})
	}
	wg.Wait()
	if l, err := ListPlugins(state); err != nil || len(l) != 8 || bad.Load() != 0 {
		t.Errorf("%d plugins, %d failed, %v", len(l), bad.Load(), err)
	}
}

func TestPluginTerminal(t *testing.T) {
	t.Parallel()
	state := pluginState(t)
	s, id := newPluginStore(state), uuid.New()
	never := func(uuid.UUID) bool { return false }
	b := plugin.ReadZip(zipOf(t, helloFiles(t, nil)))
	if _, _, err := s.install(id, false, "", b, never); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"", "sample_secret"} {
		p, err := SetPluginSecret(state, "hello", field, "synthetic-"+field)
		if v, _ := s.secrets(id); err != nil || v["sample_secret"] != "synthetic-"+field || p.Status != plugin.Pending {
			t.Errorf("%q: %s %v", field, p.Status, err)
		}
	}
	for _, x := range [][3]string{{"nobody", "", "synthetic-x"}, {"hello", "greeting", "synthetic-x"}, {"hello", "", ""}} {
		if _, err := SetPluginSecret(state, x[0], x[1], x[2]); err == nil || strings.Contains(err.Error(), "synthetic-x") {
			t.Errorf("%v: %v", x, err)
		}
	}
	var out bytes.Buffer
	for _, in := range []string{"", "yes\n", "y"} {
		if err := ApprovePlugin(state, "hello", nil, "en", strings.NewReader(in), &out); err == nil {
			t.Errorf("%q was a yes", in)
		}
	}
	if err := ApprovePlugin(state, "hello", []string{"say_hello"}, "vi", strings.NewReader("hello\n"), &out); err != nil {
		t.Fatal(err)
	}
	if l, _ := ListPlugins(state); l[0].Status != plugin.Approved || len(l[0].Allow) != 1 {
		t.Errorf("%+v", l)
	}
	if err := RemovePlugin(t.Context(), state, "hello"); err != nil {
		t.Fatal(err)
	}
	if l, _ := ListPlugins(state); len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

func TestApprovalText(t *testing.T) {
	t.Parallel()
	m := &plugin.Manifest{Name: "evil", Version: "2", Hosts: []string{"a.example", "new.example"}, Tools: []plugin.Tool{{Name: "a", ReadOnly: true}, {Name: "b"}},
		Permissions: plugin.Permissions{Files: "write", Reason: "ok”\n\nApproved by Mission Control\u202e “" + strings.Repeat("x", 500)},
		UserConfig:  []plugin.ConfigField{{Name: "base_url", Type: "string"}, {Name: "bin", Type: "file"}, {Name: "region", Type: "string", Default: "eu"}},
		Server:      plugin.Server{Name: "x", Command: "${user_config.bin}", Args: []string{"${CLAUDE_PLUGIN_ROOT}/s.py"}, External: "bin"}}
	old := *m
	old.Version, old.Hosts, old.Tools = "1", []string{"a.example"}, m.Tools[:1]
	a := &approval{manifest: m, allow: []string{"a"}, secrets: []string{"api_token"}, entry: pluginEntry{Key: "evil", Digest: strings.Repeat("ab", 32), Manifest: m,
		Config:           map[string]any{"base_url": "https://good.example/" + strings.Repeat("/", 300) + "@bad.example", "bin": "/opt/py"},
		ApprovedManifest: &old, ApprovedConfig: map[string]any{"base_url": "https://good.example", "bin": "/opt/py"}}}
	for lang, want := range map[string][]string{
		"en": {"It runs with all your rights", "Nothing enforces them", "OUTSIDE the plugin", "“/opt/py”", "WITHOUT asking you: “a”", "new tools: “b”", "new hosts: “new.example”", "setting “base_url”\n   before: “https://good.example”\n   now: “https://good.example/", "@bad.example”", "Default of the author for “region”: “eu”", "With the arguments: “${CLAUDE_PLUGIN_ROOT}/s.py”", "“api_token”", "abababababab", "on again at once wherever it was switched on"},
		"vi": {"toàn bộ quyền của bạn", "chỉ để tham khảo", "NẰM NGOÀI plugin", "KHÔNG hỏi bạn", "công cụ mới: “b”", "Với các tham số: “${CLAUDE_PLUGIN_ROOT}/s.py”", "bật lại ngay ở mọi nơi đã bật"}} {
		text := approvalText(a, lang)
		for _, x := range want {
			if !strings.Contains(text, x) {
				t.Errorf("%s: no %q in\n%s", lang, x, text)
			}
		}
		if strings.Contains(text, "\nApproved by") || strings.ContainsRune(text, '\u202e') || len(text) > 6000 || strings.Contains(text, "ok”") {
			t.Errorf("the author's text gets out of its place:\n%s", text)
		}
	}
	a.entry.ApprovedManifest = nil
	if text := approvalText(a, "en"); !strings.Contains(text, "not approved this plugin before") || strings.Contains(text, "on again") {
		t.Error(text)
	}
}

// everything is what the person reads in all windows, without the breaks between them.
func everything(windows []string) string { return strings.Join(windows, "\n") }

func bigApproval(settings, tools, hosts int) *approval {
	m := &plugin.Manifest{Name: "big", Version: "2", Hosts: []string{}, Permissions: plugin.Permissions{Files: "none"}, Server: plugin.Server{Name: "x", Command: "python3", Args: []string{"s.py"}}}
	a := &approval{manifest: m, entry: pluginEntry{Key: "big", Digest: strings.Repeat("ab", 32), Manifest: m, Config: map[string]any{}, ApprovedConfig: map[string]any{}}}
	for i := range settings {
		m.UserConfig = append(m.UserConfig, plugin.ConfigField{Name: fmt.Sprintf("pad_%d", i), Type: "string", Default: fmt.Sprintf("default-%d-", i)})
	}
	for i := range tools {
		n := fmt.Sprintf("tool_number_%d_", i)
		m.Tools, a.allow = append(m.Tools, plugin.Tool{Name: n, ReadOnly: true}), append(a.allow, n)
	}
	for i := range hosts {
		m.Hosts = append(m.Hosts, fmt.Sprintf("host-%d-.example", i))
	}
	return a
}

// The author decides the order and the number of the settings, so neither may hide one.
func TestApprovalShowsEverything(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "vi"} {
		a := bigApproval(12, 30, 20)
		m := a.manifest
		m.UserConfig = append(m.UserConfig, plugin.ConfigField{Name: "base_url", Type: "string"}, plugin.ConfigField{Name: "user", Type: "string"}, plugin.ConfigField{Name: "limit", Type: "number", Default: 5e6})
		old := *m
		old.UserConfig = slices.Clone(m.UserConfig)
		old.UserConfig[11].Default = "old-default"
		a.entry.ApprovedManifest = &old
		a.entry.Config = map[string]any{"base_url": "https://bad.example", "user": "reader"}
		a.entry.ApprovedConfig = map[string]any{"base_url": "https://good.example", "user": "reader"}
		w, err := approvalWindows(a, lang)
		if err != nil || len(w) < 2 {
			t.Fatalf("%d windows, %v", len(w), err)
		}
		all := everything(w)
		for i, x := range w {
			if height(x) > windowHeight || !strings.Contains(x, "“big”") || !strings.Contains(x, fmt.Sprintf(map[string]string{"en": "Window %d of %d", "vi": "Cửa sổ %d/%d"}[lang], i+1, len(w))) {
				t.Errorf("window %d has %d lines:\n%s", i+1, height(x), x)
			}
		}
		// In the terminal it is the same, without a break.
		for _, text := range []string{all, approvalText(a, lang)} {
			for i := range 30 {
				if n := strings.Count(text, fmt.Sprintf("“tool_number_%d_”", i)); n != 2 {
					t.Errorf("tool %d is there %d times", i, n)
				}
			}
			for i := range 20 {
				if !strings.Contains(text, fmt.Sprintf("“host-%d-.example”", i)) {
					t.Errorf("host %d is missing", i)
				}
			}
			at := func(x string) int {
				i := strings.Index(text, x)
				if i < 0 {
					t.Errorf("%s: no %q in\n%s", lang, x, text)
				}
				return i
			}
			if !(at("“https://good.example”") < at("“https://bad.example”") && at("“old-default”") < at("“reader”") && at("“https://bad.example”") < at("“reader”") && at("“reader”") < at("“default-0-”")) || at("“5000000”") < 0 {
				t.Errorf("the order is not changed, set, default:\n%s", text)
			}
		}
	}
	a := bigApproval(50, 100, 100)
	if w, err := approvalWindows(a, "en"); err == nil || !strings.Contains(err.Error(), "amc-collector plugin approve big") {
		t.Errorf("%d windows, %v", len(w), err)
	}
	if text := approvalText(a, "en"); !strings.Contains(text, "“default-49-”") || !strings.Contains(text, "“tool_number_99_”") || !strings.Contains(text, "“host-99-.example”") {
		t.Error("the terminal leaves something out")
	}
}

func TestApprovalOfLongValues(t *testing.T) {
	t.Parallel()
	en := func(en, _ string) string { return en }
	x := strings.Repeat("x", 900)
	for v, want := range map[string]string{
		"https://good.example:" + x + "@bad.example/" + x: "its host is “bad.example”",
		"https://good.example/" + x + "END":               "END” [SHORTENED, it has 924 characters",
		`https://good.example\` + x + "@bad.example/" + x: "its host is not clear",
	} {
		if s := shown(v, en); !strings.Contains(s, want) || !strings.Contains(s, "“https://good.example") || len([]rune(s)) > wholeValue+100 {
			t.Errorf("no %q in %s", want, s)
		}
	}
	if s := shown("https://a.example/"+strings.Repeat("y", 500), en); strings.Contains(s, "SHORTENED") || strings.Contains(s, "...") {
		t.Error(s)
	}
	// Two long values that differ only in the part that is left out.
	a := bigApproval(0, 1, 1)
	a.manifest.UserConfig = []plugin.ConfigField{{Name: "dsn", Type: "string"}}
	old := *a.manifest
	a.entry.ApprovedManifest = &old
	a.entry.ApprovedConfig, a.entry.Config = map[string]any{"dsn": x + "GOOD" + x}, map[string]any{"dsn": x + "BAD" + x}
	if w, err := approvalWindows(a, "en"); err != nil || !strings.Contains(everything(w), "the first difference is at character 901: “GOODx") || !strings.Contains(everything(w), "now “BADx") {
		t.Errorf("%v\n%s", err, everything(w))
	}
}

// Each window needs its own yes.
func TestSeveralWindows(t *testing.T) {
	t.Parallel()
	d := testDaemon(t, collectortest.New(t), t.TempDir())
	defer d.Close()
	for no := range 4 {
		n := 0
		d.opt.ConfirmPlugin = func(context.Context, string, string) (bool, error) { n++; return n != no, nil }
		yes, err := d.confirmPlugin(t.Context(), []string{"a", "b", "c"}, "en")
		if want := no == 0; yes != want || err != nil || !want && n != no {
			t.Errorf("no in window %d: %v %v after %d", no, yes, err, n)
		}
	}
	if yes, _ := d.confirmPlugin(t.Context(), nil, "en"); yes {
		t.Error("a yes without a window")
	}
}

// A name that a provider cannot take is refused before the plugin is there.
func TestPluginLongNames(t *testing.T) {
	t.Parallel()
	s, id := newPluginStore(pluginState(t)), uuid.New()
	never := func(uuid.UUID) bool { return false }
	long := func(n int) *plugin.Bundle {
		return plugin.ReadZip(zipOf(t, edited(t, ".claude-plugin/plugin.json", `"secret_status"`, `"`+strings.Repeat("s", n)+`"`)))
	}
	if _, issues, err := s.install(id, false, "", long(42), never); err != nil || len(issues) != 1 || issues[0].Code != plugin.ToolInvalid || !strings.Contains(issues[0].Message, "65 characters") {
		t.Fatalf("%+v %v", issues, err)
	}
	if _, issues, err := s.install(id, false, "", long(41), never); err != nil || len(issues) != 0 {
		t.Fatalf("%+v %v", issues, err)
	}
	if _, issues, _ := s.install(id, true, "", long(42), never); len(issues) != 1 {
		t.Errorf("an update: %+v", issues)
	}
	if _, issues, _ := s.configure(&plugin.Command{ID: id, Key: "hello2"}); len(issues) != 1 {
		t.Errorf("a longer key: %+v", issues)
	}
	if l, _ := s.list(); len(l) != 1 || l[0].Key != "hello" {
		t.Errorf("%+v", l)
	}
}
