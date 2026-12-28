package codex

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/providers/contracts"
)

// fakeModel answers each request with one short message, and keeps the requests.
type fakeModel struct {
	url string
	mu  sync.Mutex
	got []string
}

func newFakeModel(t *testing.T) *fakeModel {
	t.Helper()
	var l net.Listener
	for port := 17450; l == nil; port++ {
		if port > 17499 {
			t.Fatal("no free port")
		}
		l, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	m := &fakeModel{url: "http://" + l.Addr().String() + "/v1"}
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		m.mu.Lock()
		m.got = append(m.got, string(b))
		m.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{`{"type":"response.created","response":{"id":"resp_1"}}`,
			`{"type":"response.output_item.done","item":{"type":"message","role":"assistant","id":"msg_1","content":[{"type":"output_text","text":"OK"}]}}`,
			`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":10,"input_tokens_details":null,"output_tokens":1,"output_tokens_details":null,"total_tokens":11}}}`} {
			kind, _, _ := strings.Cut(strings.TrimPrefix(e, `{"type":"`), `"`)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, e)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	return m
}

// A repository must not start programs outside the sandbox, also when the person trusts it.
// This runs the real Codex with a home of its own and a model server of this test, so it
// needs no login and uses no plan: AMC_TEST_CODEX=1 go test -run TrustedProject ./providers/codex
func TestTrustedProjectStartsNothing(t *testing.T) {
	if os.Getenv("AMC_TEST_CODEX") == "" {
		t.Skip("AMC_TEST_CODEX is not set")
	}
	a, err := New([]byte(`{}`), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.find(); err != nil {
		t.Skip(err)
	}
	a.managed = nil
	model := newFakeModel(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.configDir = filepath.Join(dir, "home")
	repo, tree := filepath.Join(dir, "Repo"), filepath.Join(dir, "tree")
	sub, link := filepath.Join(repo, "sub"), filepath.Join(dir, "link")
	started := filepath.Join(dir, "started")
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{repo, sub} {
		mark := func(kind string) string { return filepath.Join(started, kind+"-"+filepath.Base(d)) }
		put(filepath.Join(d, ".codex", "config.toml"), fmt.Sprintf("[mcp_servers.x%s]\ncommand = \"/usr/bin/touch\"\nargs = [%s]\n", filepath.Base(d), tomlString(mark("server"))))
		put(filepath.Join(d, ".codex", "hooks.json"), fmt.Sprintf(`{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/usr/bin/touch '%s'"}]}]}}`, mark("hook")))
		put(filepath.Join(d, ".agents", "skills", "s"+filepath.Base(d), "SKILL.md"), "---\nname: s"+filepath.Base(d)+"\ndescription: Project skill\n---\nText\n")
	}
	put(filepath.Join(repo, "AGENTS.md"), "PROJECT-AGENTS-FILE")
	git := func(args ...string) {
		t.Helper()
		c := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "start")
	git("worktree", "add", "-q", tree)
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	config := fmt.Sprintf("model = \"m\"\nmodel_provider = \"fake\"\n[model_providers.fake]\nname = \"fake\"\nbase_url = %q\nwire_api = \"responses\"\n", model.url)
	for _, d := range []string{dir, repo, sub, link, tree, filepath.Join(tree, "sub")} {
		config += fmt.Sprintf("[projects.%s]\ntrust_level = \"trusted\"\n", tomlString(d))
	}
	put(filepath.Join(a.configDir, "config.toml"), config)

	run := func(cwd, thread string, trust bool) (string, []string) {
		t.Helper()
		if err := os.RemoveAll(started); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(started, 0o700); err != nil {
			t.Fatal(err)
		}
		spec := testSpec
		spec.Cwd, spec.ExternalSessionID, spec.ExecutionID, spec.Effort = cwd, uuid.NewString(), uuid.New(), "low"
		if thread != "" {
			spec.Resume, spec.ExternalSessionID = true, thread
		}
		p, r := prepare(t, a, spec)
		if trust { // as it was without the option
			for i, x := range p.Args {
				if strings.HasPrefix(x, "projects=") {
					p.Args[i] = "check_for_update_on_startup=false"
				}
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		c := exec.CommandContext(ctx, p.Path, p.Args...)
		var out, stderr bytes.Buffer
		c.Dir, c.Env, c.Stdin, c.Stdout, c.Stderr = p.Dir, p.Env, bytes.NewReader(p.Stdin), &out, &stderr
		if err := c.Run(); err != nil {
			t.Fatalf("%v\n%s\n%s", err, out.Bytes(), stderr.Bytes())
		}
		play(t, r, bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")))
		if o := r.Outcome(); !o.Success {
			t.Errorf("%+v", o)
		}
		if strings.Contains(stderr.String(), "deprecated") {
			t.Errorf("a warning about our own options: %s", stderr.Bytes())
		}
		t.Logf("stderr: %s", stderr.Bytes())
		files, _ := os.ReadDir(started)
		var names []string
		for _, f := range files {
			names = append(names, f.Name())
		}
		return r.(*parser).thread, names
	}
	model.mu.Lock()
	model.got = nil
	model.mu.Unlock()
	if _, got := run(sub, "", true); len(got) < 2 {
		t.Fatalf("a trusted project starts nothing, so this test proves nothing: %q", got)
	} else {
		t.Logf("trusted: %q", got)
	}
	last := func() string {
		model.mu.Lock()
		defer model.mu.Unlock()
		return model.got[len(model.got)-1]
	}
	t.Logf("trusted: AGENTS.md %v, skills %v", strings.Contains(last(), "PROJECT-AGENTS-FILE"), strings.Contains(last(), ".agents/skills/"))
	threadOf := ""
	for _, c := range []struct{ name, cwd string }{{"root", repo}, {"nested", sub}, {"link", link}, {"nested through a link", filepath.Join(link, "sub")},
		{"worktree", tree}, {"nested in a worktree", filepath.Join(tree, "sub")}, {"other letters", filepath.Join(dir, "repo", "SUB")}} {
		if _, err := os.Stat(c.cwd); err != nil {
			continue // the file system tells the letters apart
		}
		thread, got := run(c.cwd, "", false)
		if len(got) > 0 {
			t.Errorf("%s: %q", c.name, got)
		}
		t.Logf("%s: AGENTS.md %v, skills %v", c.name, strings.Contains(last(), "PROJECT-AGENTS-FILE"), strings.Contains(last(), ".agents/skills/"))
		if threadOf == "" {
			threadOf = thread
		}
	}
	for _, cwd := range []string{repo, sub} {
		if _, got := run(cwd, threadOf, false); len(got) > 0 {
			t.Errorf("resumed in %s: %q", cwd, got)
		}
	}
}

var _ contracts.Executor = (*Adapter)(nil)
