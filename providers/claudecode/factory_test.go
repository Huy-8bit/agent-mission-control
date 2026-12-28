package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"missioncontrol/providers/contracts"
)

func TestPrepareWithRoles(t *testing.T) {
	a, dir := newTest(t), t.TempDir()
	spec := testSpec
	spec.Effort, spec.Agent, spec.ReadOnly, spec.Instructions, spec.SubagentModel, spec.AddDirs = "high", "app-reviewer", true, "Read docs first", "haiku", []string{"/srv/kb"}
	spec.Agents = []contracts.AgentDef{{Key: "tester", Description: "Tests", Prompt: "Test it", Model: "sonnet", ReadOnly: true}}
	p, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Join(p.Args, " ")
	for _, want := range []string{"--effort high", "--agent app-reviewer", "--disallowedTools Edit,Write,NotebookEdit", "--add-dir /srv/kb",
		"--append-system-prompt-file " + filepath.Join(dir, "instructions.md"), "--agents " + filepath.Join(dir, "agents.json")} {
		if !strings.Contains(args, want) {
			t.Errorf("the arguments lack %q: %s", want, args)
		}
	}
	if !slices.Contains(p.Env, "CLAUDE_CODE_SUBAGENT_MODEL=haiku") {
		t.Error("the model of the sub-agents is missing")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "agents.json"))
	var defs map[string]agentDef
	if err := json.Unmarshal(b, &defs); err != nil || defs["tester"].Prompt != "Test it" || len(defs["tester"].DisallowedTools) != 3 {
		t.Errorf("agents: %s %v", b, err)
	}
}

func TestInspectProject(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, ".claude", "agents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	for f, text := range map[string]string{
		filepath.Join(dir, "AGENTS.md"):   "rules",
		filepath.Join(agents, "a.md"):     "---\nname: app-reviewer\ndescription: \"Reviews a change\"\nmodel: opus\n---\nprivate prompt",
		filepath.Join(agents, "b.md"):     "no header",
		filepath.Join(agents, "c.md"):     "---\nname: --bad\n---\n",
		filepath.Join(agents, "open.md"):  "---\nname: never-closed\n",
		filepath.Join(agents, "note.txt"): "---\nname: text\n---\n",
	} {
		if err := os.WriteFile(f, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := newTest(t).InspectProject(dir)
	if len(got.Agents) != 1 || got.Agents[0] != (contracts.ProjectAgent{Name: "app-reviewer", Description: "Reviews a change", Model: "opus"}) {
		t.Errorf("agents: %+v", got.Agents)
	}
	if !slices.Equal(got.Instructions, []string{"AGENTS.md"}) {
		t.Errorf("instructions: %v", got.Instructions)
	}
}

func TestPrepareAssistant(t *testing.T) {
	a, dir := newTest(t), t.TempDir()
	spec := testSpec
	spec.Assistant, spec.AllowedTools = true, []string{"Bash"}
	if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: dir}); err == nil {
		t.Error("an assistant without its tools was started")
	}
	p, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Command: []string{"amc"}, Dir: dir,
		Tools: &contracts.ToolServer{Name: "mc", Command: []string{"/opt/amc", "mcp", "--assistant", "x"}, ReadOnly: []string{"get", "list"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{{"--tools", ""}, {"--strict-mcp-config"}, {"--allowedTools", "mcp__mc__get,mcp__mc__list"}, {"--permission-mode", "manual"}} {
		i := slices.Index(p.Args, want[0])
		if i < 0 || !slices.Equal(p.Args[i:i+len(want)], want) {
			t.Errorf("want %q in %q", want, p.Args)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "tools.json"))
	if string(b) != `{"mcpServers":{"mc":{"args":["mcp","--assistant","x"],"command":"/opt/amc"}}}` {
		t.Errorf("tools: %s", b)
	}
}

func TestPrepareIsolated(t *testing.T) {
	a, dir := newTest(t), t.TempDir()
	spec := testSpec
	spec.Assistant, spec.Isolated, spec.Resume = true, true, false
	spec.AllowedTools, spec.AddDirs, spec.Agents = []string{"Bash"}, []string{"/srv/kb"}, []contracts.AgentDef{{Key: "tester", Description: "Tests", Prompt: "Test it"}}
	p, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Command: []string{"amc"}, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{{"--tools", ""}, {"--setting-sources", ""}, {"--settings", filepath.Join(dir, "settings.json")}, {"--strict-mcp-config"}, {"--disable-slash-commands"}, {"--mcp-config", filepath.Join(dir, "tools.json")}} {
		i := slices.Index(p.Args, want[0])
		if i < 0 || !slices.Equal(p.Args[i:i+len(want)], want) {
			t.Errorf("want %q in %q", want, p.Args)
		}
	}
	for _, no := range []string{"--allowedTools", "--add-dir", "--agents"} {
		if slices.Contains(p.Args, no) {
			t.Errorf("an isolated run has %s", no)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "tools.json")); string(b) != `{"mcpServers":{}}` {
		t.Errorf("tools: %s", b)
	}
	if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: t.TempDir(), Tools: &contracts.ToolServer{Name: "mc", Command: []string{"x"}}}); err == nil {
		t.Error("an isolated run got a tool server")
	}
	if p, _, err := a.Prepare(context.Background(), testEnv, testSpec, contracts.RunHooks{Command: []string{"amc"}, Dir: t.TempDir()}); err != nil || slices.Contains(p.Args, "--setting-sources") {
		t.Errorf("an ordinary run must keep the settings of the person: %v %q", err, p.Args)
	}
	spec.Assistant = false
	if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Dir: t.TempDir()}); err == nil {
		t.Error("an isolated run that is no assistant was started")
	}
}
