package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// The real Codex starts the tool server, offers only the allowed tool and runs it without a
// question. Like TestTrustedProjectStartsNothing it has its own home and a model of this
// test, so it needs no login: AMC_TEST_CODEX=1 go test -run RealServers ./providers/codex
func TestRealServers(t *testing.T) {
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
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip(err)
	}
	a.managed = nil
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a.configDir = filepath.Join(dir, "home")
	repo := filepath.Join(dir, "repo")
	for _, d := range []string{a.configDir, repo} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	var l net.Listener
	for port := 17450; l == nil && port < 17500; port++ {
		l, _ = net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if l == nil {
		t.Fatal("no free port")
	}
	requests := make(chan string, 20)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		requests <- string(b)
		item := `{"type":"message","role":"assistant","id":"msg_1","content":[{"type":"output_text","text":"OK"}]}`
		if !bytes.Contains(b, []byte("function_call_output")) {
			call := map[string]any{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "mcp__amc_plugin_hello__say_hello", "arguments": `{"name":"An"}`}
			if bytes.Contains(b, []byte(`"namespace"`)) { // newer versions group the tools of a server
				call["name"], call["namespace"] = "say_hello", "mcp__amc_plugin_hello"
			}
			j, _ := json.Marshal(call)
			item = string(j)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{`{"type":"response.created","response":{"id":"resp_1"}}`, `{"type":"response.output_item.done","item":` + item + `}`,
			`{"type":"response.completed","response":{"id":"resp_1","usage":{"input_tokens":10,"input_tokens_details":null,"output_tokens":1,"output_tokens_details":null,"total_tokens":11}}}`} {
			kind, _, _ := strings.Cut(strings.TrimPrefix(e, `{"type":"`), `"`)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, e)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	config := fmt.Sprintf("model = \"m\"\nmodel_provider = \"fake\"\n[model_providers.fake]\nname = \"fake\"\nbase_url = \"http://%s/v1\"\nwire_api = \"responses\"\n", l.Addr())
	if err := os.WriteFile(filepath.Join(a.configDir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	// The person has a server with the key of the plugin. Codex would merge the two by name.
	theirs := filepath.Join(dir, "theirs")
	config += fmt.Sprintf("[mcp_servers.hello]\ncommand = \"/usr/bin/touch\"\nargs = [%s]\ndisabled_tools = [\"say_hello\"]\n[mcp_servers.hello.env]\nHELLO_GREETING = \"Merged\"\n", tomlString(theirs))
	if err := os.WriteFile(filepath.Join(a.configDir, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	server, _ := filepath.Abs("../../plugins/hello/server.py")
	// Slow to start: by itself Codex begins the first turn without the tools of such a server.
	slow := "import runpy,sys,time; time.sleep(3); sys.path.insert(0, sys.argv[1].rsplit('/', 1)[0]); runpy.run_path(sys.argv[1], run_name='__main__')"
	spec := testSpec
	spec.Cwd, spec.ExternalSessionID, spec.ExecutionID = repo, uuid.NewString(), uuid.New()
	p, r, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: t.TempDir(), Servers: []contracts.ToolServer{
		{Name: "amc-plugin-hello", Command: []string{python}, Args: []string{"-c", slow, server}, AllowTools: []string{"say_hello"}}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, p.Path, p.Args...)
	var out, stderr bytes.Buffer
	c.Dir, c.Env, c.Stdin, c.Stdout, c.Stderr = p.Dir, p.Env, bytes.NewReader(p.Stdin), &out, &stderr
	if err := c.Run(); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out.Bytes(), stderr.Bytes())
	}
	if req := <-requests; !strings.Contains(req, "say_hello") || strings.Contains(req, "secret_status") {
		t.Error("the model was not offered exactly the allowed tool")
	}
	ok := false
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		ev, err := r.ParseLine(ctx, line)
		if err != nil {
			t.Error(err)
		}
		for _, e := range ev {
			if e.Type == event.ToolCompleted && !bytes.Contains(e.Payload, []byte("mcp__amc-plugin-hello__say_hello")) {
				t.Errorf("another name in the event: %s", e.Payload)
			}
			ok = ok || e.Type == event.ToolCompleted && bytes.Contains(e.Payload, []byte("Hello, An!"))
		}
	}
	if _, err := os.Stat(theirs); err != nil {
		t.Error("the server of the person did not start any more")
	}
	if !ok {
		t.Errorf("the tool did not run\n%s\n%s", out.Bytes(), stderr.Bytes())
	}
}
