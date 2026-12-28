package e2e

// Tidying knowledge with the real Claude Code of the person who runs it. It uses their plan,
// so it runs only on request: AMC_TEST_CLAUDE=1 go test -run ClaudeTidy -v ./tests/e2e
// All documents are made up. AMC_TEST_TIDY_MODEL chooses another model than @fast.

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/testdb"
)

// realClaude looks where the adapter looks.
func realClaude(t *testing.T) string {
	if p, err := exec.LookPath("claude"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	l, _ := filepath.Glob(filepath.Join(home, "Library", "Application Support", "Claude", "claude-code", "*", "*", "claude.app", "Contents", "MacOS", "claude"))
	if len(l) == 0 {
		t.Fatal("claude was not found")
	}
	slices.Sort(l)
	return l[len(l)-1]
}

// startRecorded is start with a port of the test range and a claude_path that keeps what
// goes into and comes out of a run. The home stays, so that Claude is signed in.
func startRecorded(t *testing.T) (*stack, string) {
	dir, err := os.MkdirTemp("", "amc-e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, _ = filepath.EvalSymlinks(dir)
	bin := binaries(t)
	addr := freePort(t)
	s := &stack{t: t, provider: "claude-code", dir: dir, bin: bin, url: "http://" + addr, work: filepath.Join(dir, "work")}
	rec := filepath.Join(dir, "rec")
	for _, d := range []string{s.work, rec} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	wrapper := filepath.Join(dir, "claude")
	script := fmt.Sprintf(`#!/bin/sh
real='%s'
for a in "$@"; do
  if [ "$a" = --input-format ]; then
    d=$(mktemp -d '%s/run.XXXXXX')
    printf '%%s\n' "$@" > "$d/args"
    tee "$d/in" | "$real" "$@" | tee "$d/out"
    exit
  fi
done
exec "$real" "$@"
`, realClaude(t), rec)
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "AMC_") && !strings.HasPrefix(kv, "CLAUDE") { // this may run inside Claude Code
			s.env = append(s.env, kv)
		}
	}
	s.env = append(s.env, "AMC_DATABASE_URL="+testdb.URL(t), "AMC_ADDR="+addr, "AMC_PUBLIC_URL="+s.url,
		"AMC_CONFIG="+filepath.Join(dir, "collector.json"), "AMC_STATE_DIR="+filepath.Join(dir, "state"), "AMC_DATA_DIR="+filepath.Join(dir, "files"))
	s.server = s.spawn("amc-server", "serve")
	s.eventually("the server to answer", func() bool {
		r, err := http.Get(s.url + "/healthz")
		if err == nil {
			r.Body.Close()
		}
		return err == nil && r.StatusCode == 200
	})
	s.token = strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "e2e", "-role", "admin"))
	ctok := strings.TrimSpace(s.run("amc-server", "token", "create", "-name", "c", "-role", "collector"))
	s.run("amc-collector", "init", "--server", s.url, "--token", ctok)
	config := filepath.Join(dir, "collector.json")
	var c obj
	b, _ := os.ReadFile(config)
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	c["providers"] = obj{"mock": obj{"enabled": false},
		"claude-code": obj{"enabled": true, "claude_path": wrapper, "watch_logs": false, "poll_listing": false, "backfill_hours": 0},
		"codex":       obj{"enabled": false, "watch_logs": false, "backfill_hours": 0}}
	c["execution"] = obj{"enabled": true, "allowed_roots": []string{s.work}, "max_concurrent": 2}
	b, _ = json.Marshal(c)
	if err := os.WriteFile(config, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s.observer = s.spawn("amc-collector", "run")
	s.eventually("the collector to be ready", func() bool { return s.target() != nil })
	return s, rec
}

func tidyDocuments() map[string]string {
	return map[string]string{
		"coffee-brewing.md": "# Brewing coffee\n\nUse 60 grams of beans for each litre of water.\nThe water should be just below boiling.\nPour slowly in circles for three minutes.\n",
		"making-coffee.md":  "# How we make coffee\n\nGrind the beans right before brewing.\nTake about 60 g of coffee per litre.\nWarm the pot before you start.\n",
		"kettle-care.md":    "# Kettle care\n\nDescale the kettle once a month with vinegar.\nRinse it twice afterwards.\nThe water is for [brewing coffee](coffee-brewing.md).\n",
		"office-handbook.md": "# Office handbook\n\n## Plants\n\nWater the ferns on Monday and Friday.\nThe cactus gets water once a month.\nTurn the pots towards the window each week.\nUse the green can under the sink.\n\n" +
			"## Bicycles\n\nPark bicycles in the rack behind the building.\nLock the frame, not only the wheel.\nLights and a pump are in the drawer by the door.\nUnclaimed bicycles are moved after two weeks.\n\n" +
			"## Meeting rooms\n\n- Book the room in the shared calendar.\n- Leave the whiteboard clean.\n- Close the windows when you leave.\n\n" +
			"## Recycling\n\nPaper goes into the blue bin.\nGlass goes into the box by the lift.\nRinse cans before they go into the yellow bin.\n\n```text\nblue   = paper\nyellow = cans\n```\n",
		"stuff2 FINAL.md": "When the fire alarm rings, leave by the north stairs.\nMeet at the fountain across the street.\nThe floor warden counts the people.\nA drill is held every March and October.\n",
		"printer.md":      "# Printer\n\nThe printer stands on the second floor.\nRefill paper from the cupboard next to it.\nFor paper waste see [the handbook](office-handbook.md#recycling).\n",
	}
}

type tidyRun struct {
	args, in, out, answer, model, tools string
	uses                                []string
}

func recorded(t *testing.T, rec string) (out []tidyRun) {
	t.Helper()
	dirs, _ := filepath.Glob(filepath.Join(rec, "run.*"))
	for _, d := range dirs {
		read := func(n string) string { b, _ := os.ReadFile(filepath.Join(d, n)); return string(b) }
		r := tidyRun{args: read("args"), in: read("in"), out: read("out")}
		for _, line := range strings.Split(r.out, "\n") {
			var m struct {
				Type, Subtype, Result, Model string
				Tools                        []string
				MCP                          []any   `json:"mcp_servers"`
				Cost                         float64 `json:"total_cost_usd"`
				Usage                        map[string]any
				Message                      struct {
					Content json.RawMessage
				}
			}
			if json.Unmarshal([]byte(line), &m) != nil {
				continue
			}
			switch {
			case m.Type == "system" && m.Subtype == "init":
				r.model, r.tools = m.Model, fmt.Sprintf("tools %v, %d tool servers", m.Tools, len(m.MCP))
			case m.Type == "result":
				r.answer = m.Result
				t.Logf("result %s, cost %.4f USD, output tokens %v", m.Subtype, m.Cost, m.Usage["output_tokens"])
			case m.Type == "assistant":
				var blocks []struct{ Type, Name string }
				_ = json.Unmarshal(m.Message.Content, &blocks)
				for _, b := range blocks {
					if strings.Contains(b.Type, "tool_use") {
						r.uses = append(r.uses, b.Name)
					}
				}
			}
		}
		out = append(out, r)
	}
	return out
}

var mdLink = regexp.MustCompile(`\]\(([^)#]+)(#[^)]*)?\)`)

func TestClaudeTidyKnowledge(t *testing.T) {
	if os.Getenv("AMC_TEST_CLAUDE") == "" {
		t.Skip("AMC_TEST_CLAUDE is not set")
	}
	s, rec := startRecorded(t)
	ctx := context.Background()
	var database string
	for _, kv := range s.env {
		if v, ok := strings.CutPrefix(kv, "AMC_DATABASE_URL="); ok {
			database = v
		}
	}
	db, err := pgx.Connect(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(context.Background()) })
	count := func(sql string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	project := filepath.Join(s.work, "office")
	dir := filepath.Join(project, "kb")
	docs := tidyDocuments()
	before := maps.Clone(docs)
	before[".env"] = "PASSWORD=" + secretMark + "env-1\n"
	before["notes-token.md"] = "# Build notes\n\nUse " + fakeToken + " for the build.\n"
	writeTree(t, dir, before)

	ws := s.call("POST", "/workspaces", obj{"name": "Office"})["id"].(string)
	machine := s.target()["machine_id"].(string)
	id := "0b7e6a52-1111-4222-8333-944455556666"
	s.call("PUT", "/projects/"+id, obj{"workspace_id": ws, "machine_id": machine, "root": project, "name": "Office", "knowledge": []any{obj{"path": "kb", "about": "Office life"}}})
	s.call("POST", "/knowledge/check", obj{"workspace_id": ws})

	model := cmp.Or(os.Getenv("AMC_TEST_TIDY_MODEL"), "@fast")
	y := s.call("POST", "/knowledge/tidy", obj{"target": obj{"kind": "project", "id": id}, "path": "kb", "language": "en", "model": model})
	t.Logf("prepared: provider %v, model %v, %d files, excluded %s", y["provider"], y["model"], len(list(y["files"])), text(y["excluded"]))
	if y["status"] != "PREPARED" || len(list(y["files"])) != len(docs) {
		t.Fatalf("prepared: %s", text(y))
	}
	for _, name := range []string{".env", "notes-token.md"} {
		if pick(list(y["excluded"]), "path", "kb/"+name) == nil {
			t.Fatalf("%s is not listed as excluded: %s", name, text(y["excluded"]))
		}
	}
	if len(recorded(t, rec)) != 0 {
		t.Fatal("something went to Claude before the start")
	}

	begin := time.Now()
	tid := y["id"].(string)
	y = s.call("POST", "/knowledge/tidy/"+tid+"/start", nil)
	task := y["task_id"].(string)
	var spec string
	if err := db.QueryRow(ctx, `SELECT spec::text FROM executions WHERE task_id = $1`, task).Scan(&spec); err != nil {
		t.Fatal(err)
	}
	for y["status"] == "RUNNING" && time.Since(begin) < 8*time.Minute {
		time.Sleep(500 * time.Millisecond)
		y = s.call("GET", "/knowledge/tidy/"+tid, nil)
	}
	took := time.Since(begin).Round(time.Second)
	runs := recorded(t, rec)
	if len(runs) != 1 {
		t.Fatalf("%d runs of Claude after %s: %s", len(runs), took, text(y))
	}
	run := runs[0]
	t.Logf("run: %s, model %s, %s, tool uses %v, status %v", took, run.model, run.tools, run.uses, y["status"])
	t.Logf("arguments: %q", strings.Fields(run.args))
	t.Logf("answer of the AI:\n%s", run.answer)
	if !strings.Contains(spec, "You are a librarian") {
		t.Errorf("the prompt was not seen in the database")
	}
	for what, v := range map[string]string{"the stored prompt": spec, "what went to Claude": run.in} {
		if holdsSecret([]byte(v)) {
			t.Errorf("a secret is in %s", what)
		}
	}
	if y["status"] != "READY" {
		t.Fatalf("not READY: %v", y["error"])
	}
	sameTree(t, "before apply", tree(t, dir), before)
	if len(run.uses) > 0 {
		t.Errorf("the run used tools: %v", run.uses)
	}
	sessions := count(`SELECT count(*) FROM sessions WHERE id IN (SELECT session_id FROM executions WHERE task_id = $1)`, task)
	calls := count(`SELECT count(*) FROM tool_calls WHERE session_id IN (SELECT session_id FROM executions WHERE task_id = $1)`, task)
	t.Logf("database: %d sessions of the run, %d tool calls", sessions, calls)
	if sessions != 1 || calls != 0 || count(`SELECT count(*) FROM tool_calls`) != 0 {
		t.Errorf("sessions %d, tool calls %d", sessions, calls)
	}

	p := y["proposal"].(map[string]any)
	t.Logf("summary: %v\nsource: %s\noperations: %s\ndocuments: %s", p["summary"], text(p["source"]), text(p["operations"]), text(p["documents"]))
	done := s.call("POST", "/knowledge/tidy/"+tid+"/apply", obj{"digest": y["digest"]})
	if done["status"] != "APPLIED" {
		t.Fatalf("apply: %s", text(done))
	}
	now := tree(t, dir)
	t.Logf("files after apply: %v", slices.Sorted(maps.Keys(now)))
	if _, ok := now["INDEX.md"]; !ok {
		t.Error("INDEX.md is missing")
	} else {
		t.Logf("INDEX.md:\n%s", now["INDEX.md"])
	}
	for _, name := range []string{".env", "notes-token.md"} {
		if now[name] != before[name] {
			t.Errorf("the excluded %s changed: %q", name, now[name])
		}
	}
	var all strings.Builder
	for name, v := range now {
		all.WriteString(mdLink.ReplaceAllString(v, "]()") + "\n")
		for _, m := range mdLink.FindAllStringSubmatch(v, -1) {
			to := strings.ReplaceAll(path.Join(path.Dir(name), m[1]), "%20", " ")
			if _, ok := now[to]; !ok {
				t.Errorf("broken link in %s: %s", name, m[0])
			}
		}
	}
	for name, v := range docs {
		for _, line := range strings.Split(v, "\n") {
			if line = mdLink.ReplaceAllString(line, "]()"); line != "" && !strings.Contains(all.String(), line) {
				t.Errorf("the line %q of %s is gone", line, name)
			}
		}
	}
	if u := s.call("POST", "/knowledge/changes/"+done["change_id"].(string)+"/undo", nil); u["status"] != "UNDONE" {
		t.Fatalf("undo: %v", u)
	}
	sameTree(t, "after undo", tree(t, dir), before)
}
