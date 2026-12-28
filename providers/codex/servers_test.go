package codex

import (
	"context"
	"slices"
	"strings"
	"testing"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

func TestServers(t *testing.T) {
	a := newTest(t, t.TempDir())
	hooks := contracts.RunHooks{Dir: t.TempDir(), Servers: []contracts.ToolServer{
		{Name: "amc-plugin-jira", Command: []string{"/opt/a \"b\"/amc"}, Args: []string{"plugin-run", "x"}, AllowTools: []string{"get_issue", "search"}},
		{Name: "amc-plugin-db-reader", Command: []string{"/opt/amc"}}}}
	p, r, err := a.Prepare(context.Background(), testEnv, testSpec, hooks)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for i, x := range p.Args {
		if strings.HasPrefix(x, "mcp_servers.") {
			if p.Args[i-1] != "-c" {
				t.Errorf("no -c before %s", x)
			}
			got = append(got, x)
		}
	}
	want := []string{`mcp_servers.amc-plugin-jira.command="/opt/a \"b\"/amc"`, `mcp_servers.amc-plugin-jira.args=["plugin-run","x"]`,
		`mcp_servers.amc-plugin-jira.enabled_tools=["get_issue","search"]`, `mcp_servers.amc-plugin-jira.default_tools_approval_mode="approve"`,
		"mcp_servers.amc-plugin-jira.required=true", "mcp_servers.amc-plugin-jira.startup_timeout_sec=60"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	ev, err := r.ParseLine(context.Background(), lines(begin)[0])
	if err != nil {
		t.Fatal(err)
	}
	warned := 0
	for _, e := range ev {
		if e.Type == event.NotificationRaised {
			warned++
			if e.Severity != event.Warn || !strings.Contains(e.Summary, "The plugin db-reader is") {
				t.Errorf("%+v", e)
			}
		}
	}
	if warned != 1 {
		t.Errorf("%d warnings", warned)
	}
	for _, name := range []string{"a.b", "amc-plugin-jira", ""} {
		bad := hooks
		bad.Servers = append(slices.Clone(hooks.Servers), contracts.ToolServer{Name: name, Command: []string{"x"}, AllowTools: []string{"y"}})
		if _, _, err := a.Prepare(context.Background(), testEnv, testSpec, bad); err == nil {
			t.Errorf("the name %q was accepted", name)
		}
	}
}
