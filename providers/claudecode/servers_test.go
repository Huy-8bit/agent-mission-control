package claudecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"missioncontrol/providers/contracts"
)

func TestPrepareServers(t *testing.T) {
	a, dir := newTest(t), t.TempDir()
	spec := testSpec
	spec.AllowedTools = make([]string, 1, 9)
	spec.AllowedTools[0] = "Read"
	real, _ := filepath.EvalSymlinks(t.TempDir())
	hooks := contracts.RunHooks{Command: []string{"amc"}, Dir: dir, Private: []string{real}, Servers: []contracts.ToolServer{
		{Name: "amc-plugin-jira", Command: []string{"/opt/amc"}, Args: []string{"plugin-run", "--execution", "x", "id"}, AllowTools: []string{"get_issue", "search"}},
		{Name: "db", Command: []string{"/opt/amc", "x"}}}}
	p, _, err := a.Prepare(context.Background(), testEnv, spec, hooks)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range [][]string{{"--mcp-config", filepath.Join(dir, "tools.json")}, {"--allowedTools", "Read,mcp__amc-plugin-jira__get_issue,mcp__amc-plugin-jira__search"}} {
		i := slices.Index(p.Args, want[0])
		if i < 0 || !slices.Equal(p.Args[i:i+len(want)], want) {
			t.Errorf("want %q in %q", want, p.Args)
		}
	}
	if slices.Contains(p.Args, "--strict-mcp-config") || slices.Contains(p.Args, "--tools") {
		t.Errorf("the person's own servers or tools are gone: %q", p.Args)
	}
	if len(spec.AllowedTools[:2:9]) == 2 && spec.AllowedTools[:2:9][1] != "" {
		t.Error("the list of the caller was changed")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "tools.json"))
	if string(b) != `{"mcpServers":{"amc-plugin-jira":{"args":["plugin-run","--execution","x","id"],"command":"/opt/amc"},"db":{"args":["x"],"command":"/opt/amc"}}}` {
		t.Errorf("tools: %s", b)
	}
	deny := func() []string {
		var s struct {
			Permissions struct {
				Deny []string `json:"deny"`
			} `json:"permissions"`
		}
		b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return s.Permissions.Deny
	}
	if got := deny(); !slices.Equal(got, []string{"Read(/" + real + "/**)", "Edit(/" + real + "/**)"}) {
		t.Errorf("deny: %q", got)
	}
	hooks.Servers = append(hooks.Servers, hooks.Servers[0])
	if _, _, err := a.Prepare(context.Background(), testEnv, spec, hooks); err == nil {
		t.Error("two servers with one name")
	}

	// An assistant ignores all of it.
	spec.Assistant = true
	hooks.Tools = &contracts.ToolServer{Name: "mc", Command: []string{"/opt/amc", "mcp"}, ReadOnly: []string{"get"}}
	if p, _, err = a.Prepare(context.Background(), testEnv, spec, hooks); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "tools.json"))
	if i := slices.Index(p.Args, "--allowedTools"); p.Args[i+1] != "mcp__mc__get" || string(b) != `{"mcpServers":{"mc":{"args":["mcp"],"command":"/opt/amc"}}}` || len(deny()) != 0 {
		t.Errorf("the assistant changed: %q %s", p.Args, b)
	}
}

// A role with a list of tools can look into the knowledge and read through plugins, but gets
// no tool of a plugin that can write and that the list does not name.
func TestRolesGetKnowledge(t *testing.T) {
	a := newTest(t)
	own := []string{"Read", "mcp__amc-plugin-jira__search"}
	spec := testSpec
	spec.Agents = []contracts.AgentDef{{Key: "narrow", Description: "d", Prompt: "p", Tools: own[:2:2], ReadOnly: true}, {Key: "all", Description: "d", Prompt: "p"}}
	plugin := contracts.ToolServer{Name: "amc-plugin-jira", Command: []string{"/opt/amc"}, AllowTools: []string{"get_issue"}, Reads: []string{"list_issues"}}
	know := contracts.ToolServer{Name: "amc-knowledge", Command: []string{"/opt/amc"}, AllowTools: []string{"knowledge_search", "knowledge_read"}}
	for name, c := range map[string]struct {
		servers []contracts.ToolServer
		want    []string
	}{
		"both":           {[]contracts.ToolServer{plugin, know}, append(slices.Clone(own), "mcp__amc-plugin-jira__list_issues", "mcp__amc-knowledge__knowledge_search", "mcp__amc-knowledge__knowledge_read")},
		"only a plugin":  {[]contracts.ToolServer{plugin}, append(slices.Clone(own), "mcp__amc-plugin-jira__list_issues")},
		"without either": {nil, own},
	} {
		dir := t.TempDir()
		if _, _, err := a.Prepare(context.Background(), testEnv, spec, contracts.RunHooks{Command: []string{"amc"}, Dir: dir, Servers: c.servers}); err != nil {
			t.Fatal(err)
		}
		var got map[string]agentDef
		b, _ := os.ReadFile(filepath.Join(dir, "agents.json"))
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got["narrow"].Tools, c.want) || len(got["narrow"].DisallowedTools) == 0 {
			t.Errorf("%s: %q", name, got["narrow"])
		}
		if len(got["all"].Tools) != 0 { // a list would take the other tools away
			t.Errorf("%s: %q", name, got["all"].Tools)
		}
	}
	if len(spec.Agents[0].Tools) != 2 {
		t.Error("the list of the caller was changed")
	}
}

func TestPrepareGuard(t *testing.T) {
	if !guards {
		t.Skip("no sandbox on this system")
	}
	a, dir := newTest(t), t.TempDir()
	hooks := contracts.RunHooks{Command: []string{"amc"}, Dir: dir, Guard: &contracts.NetworkGuard{Hosts: []string{"db.example.com"}}}
	read := func(spec contracts.ExecSpec) (s struct {
		Sandbox struct {
			Enabled     bool  `json:"enabled"`
			Fail        bool  `json:"failIfUnavailable"`
			Unsandboxed *bool `json:"allowUnsandboxedCommands"`
			Auto        *bool `json:"autoAllowBashIfSandboxed"`
			Network     struct {
				Denied []string `json:"deniedDomains"`
			} `json:"network"`
		} `json:"sandbox"`
		Permissions struct {
			Deny []string `json:"deny"`
		} `json:"permissions"`
	}) {
		t.Helper()
		if _, _, err := a.Prepare(context.Background(), testEnv, spec, hooks); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := read(testSpec)
	if x := s.Sandbox; !x.Enabled || !x.Fail || x.Unsandboxed == nil || *x.Unsandboxed || x.Auto == nil || *x.Auto || !slices.Equal(x.Network.Denied, hooks.Guard.Hosts) {
		t.Errorf("sandbox: %+v", x)
	}
	for _, want := range []string{"WebFetch(domain:db.example.com)", "Bash(*docker*db.example.com*)"} {
		if !slices.Contains(s.Permissions.Deny, want) {
			t.Errorf("%s is missing in %q", want, s.Permissions.Deny)
		}
	}
	hooks.Guard = nil
	if s := read(testSpec); s.Sandbox.Enabled {
		t.Error("a sandbox without a guard")
	}
}
