package e2e

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// It has only letters and digits, so that every encoding but base64 leaves it as it is.
const pluginCanary = "Canary7f3a9b51c0de42"

// A sample plugin from the import to its removal, through the real programs.
func TestPlugins(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip(err)
	}
	s := start(t, "mock")
	t.Cleanup(func() { // the stored files are read-only
		_ = filepath.WalkDir(filepath.Join(s.dir, "state", "plugins"), func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o700)
			}
			return nil
		})
	})
	machine := s.target()["machine_id"].(string)
	var answers bytes.Buffer
	send := func(method, path, kind string, body []byte) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, s.url+"/api/v1"+path, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+s.token)
		req.Header.Set("Content-Type", kind)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		answers.Write(b)
		var out map[string]any
		_ = json.Unmarshal(b, &out)
		return res.StatusCode, out
	}
	ask := func(want int, method, path string, body any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		code, out := send(method, path, "application/json", b)
		if code != want {
			t.Fatalf("%s %s: %d instead of %d: %v", method, path, code, want, out)
		}
		return out
	}
	load := func(query string, change ...string) map[string]any {
		t.Helper()
		code, out := send("POST", "/plugins/imports?machine_id="+machine+query, "application/zip", helloZip(t, change...))
		if code != 200 {
			t.Fatalf("import: %d %v", code, out)
		}
		return out
	}
	window := func(answer string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(s.dir, "answer"), []byte(answer), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	here := ask(201, "POST", "/workspaces", map[string]any{"name": "With"})["id"].(string)
	there := ask(201, "POST", "/workspaces", map[string]any{"name": "Without"})["id"].(string)
	run := func(workspace, prompt, status string) map[string]any {
		t.Helper()
		id := s.task("Plugin", prompt, map[string]any{"workspace_id": workspace})
		s.wait(id, status)
		return execution(ask(200, "GET", "/tasks/"+id, nil))
	}
	result := func(x map[string]any) string { r, _ := x["result"].(string); return r }
	const hello = `call tool amc-plugin-hello.say_hello {"name":"An"}`
	without := func(why, workspace string) {
		t.Helper()
		if got := result(run(workspace, hello, "WAITING_FOR_USER")); !strings.Contains(got, "no tool server amc-plugin-hello") {
			t.Errorf("%s: %q", why, got)
		}
	}

	if out := load("", ".mcp.json", `"python3"`, `"/bin/sh"`); out["plugin"] != nil || len(out["issues"].([]any)) == 0 ||
		out["issues"].([]any)[0].(map[string]any)["code"] != "command_not_allowed" {
		t.Errorf("a broken plugin: %v", out)
	}
	if l := ask(200, "GET", "/plugins", nil)["items"].([]any); len(l) != 0 {
		t.Fatalf("the broken plugin is installed: %v", l)
	}

	// It writes its secret to the error output, as a careless plugin would.
	leak := []string{"server.py", "server = Server(Path(__file__).resolve().parent)", `server = Server(Path(__file__).resolve().parent)
import os
os.write(2, ("debug " + os.environ.get("HELLO_SECRET", "") + "\n").encode())`}
	p := load("", leak...)["plugin"].(map[string]any)
	if p["status"] != "PENDING" || len(p["scopes"].([]any)) != 0 {
		t.Fatalf("after the import: %v %v", p["status"], p["scopes"])
	}
	at := "/plugins/" + p["id"].(string)
	scope := map[string]any{"workspace_id": here, "enabled": true}
	if out := ask(409, "PUT", at+"/scope", scope); code(out) != "needs_approval" {
		t.Errorf("switched on without an approval: %v", out)
	}
	p = ask(200, "PATCH", at, map[string]any{"config": map[string]any{"greeting": "Chao"}, "secrets": map[string]any{"sample_secret": pluginCanary}})
	if p["status"] != "PENDING" || p["secrets"].([]any)[0].(map[string]any)["set"] != true {
		t.Errorf("after the settings: %v %v", p["status"], p["secrets"])
	}
	agree := func(want int) map[string]any {
		t.Helper()
		digest := ask(200, "GET", "/plugins", nil)["items"].([]any)[0].(map[string]any)["digest"]
		return ask(want, "POST", at+"/approve", map[string]any{"digest": digest, "allow": []string{"say_hello"}, "language": "en"})
	}
	window("yes")
	if p = agree(200); p["status"] != "APPROVED" {
		t.Fatalf("after the approval: %v", p["status"])
	}
	question, _ := os.ReadFile(filepath.Join(s.dir, "question"))
	if !bytes.Contains(question, []byte("“hello”")) || !bytes.Contains(question, []byte("sample_secret")) || !bytes.Contains(question, []byte("Chao")) {
		t.Errorf("the question: %s", question)
	}
	without("approved but not switched on", here)
	ask(200, "PUT", at+"/scope", scope)

	x := run(here, hello, "WAITING_FOR_USER")
	if got := result(x); got != "The tool answered: Chao, An!" {
		t.Errorf("the tool: %q", got)
	}
	calls := ask(200, "GET", "/tool-calls?session_id="+x["session_id"].(string), nil)["items"].([]any)
	if len(calls) != 1 || calls[0].(map[string]any)["name"] != "mcp__amc-plugin-hello__say_hello" || calls[0].(map[string]any)["status"] != "COMPLETED" {
		t.Errorf("the recorded call: %v", calls)
	}
	without("another workspace", there)
	// A tool that is not on the list needs a yes in the run, like any other tool.
	id := s.task("Asks", "call tool amc-plugin-hello.secret_status", map[string]any{"workspace_id": here})
	s.wait(id, "WAITING_FOR_APPROVAL")
	pending := ask(200, "GET", "/approvals?status=PENDING", nil)["items"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["tool_name"] != "mcp__amc-plugin-hello__secret_status" {
		t.Fatalf("approvals: %v", pending)
	}
	ask(200, "POST", "/approvals/"+pending[0].(map[string]any)["id"].(string)+"/decision", map[string]any{"decision": "approve"})
	s.wait(id, "WAITING_FOR_USER")
	if got := result(execution(ask(200, "GET", "/tasks/"+id, nil))); !strings.Contains(got, "secret is set") {
		t.Errorf("the secret did not reach the plugin: %q", got)
	}
	// The error output of the plugin gets into the error of a run that fails.
	if x := run(here, hello+"\nthen fail", "FAILED"); !strings.Contains(x["error"].(string), "debug ") {
		t.Errorf("the error output is not there, so the next check proves nothing: %v", x["error"])
	}

	p = load("&replace="+p["id"].(string), "server.py", "{name}!", "{name}, again!")["plugin"].(map[string]any)
	if p["status"] != "PENDING" || len(p["scopes"].([]any)) != 1 {
		t.Errorf("after the update: %v %v", p["status"], p["scopes"])
	}
	without("the new version waits", here)
	window("no")
	if out := agree(409); code(out) != "declined" {
		t.Errorf("a no: %v", out)
	}
	without("a no", here)
	window("yes")
	agree(200) // the text of the window says that it is on again
	if q, _ := os.ReadFile(filepath.Join(s.dir, "question")); !bytes.Contains(q, []byte("on again at once wherever")) {
		t.Errorf("the second question: %s", q)
	}
	if got := result(run(here, hello, "WAITING_FOR_USER")); got != "The tool answered: Chao, An, again!" {
		t.Errorf("the new version: %q", got)
	}

	secret := filepath.Join("state", "plugins", "secrets", p["id"].(string)+".json")
	if found := s.findSecret(answers.Bytes()); len(found) != 1 || found[0] != secret {
		t.Errorf("the secret is in %q", found)
	}
	ask(204, "DELETE", at, nil)
	if l := ask(200, "GET", "/plugins", nil)["items"].([]any); len(l) != 0 {
		t.Errorf("after the removal: %v", l)
	}
	if found := s.findSecret(answers.Bytes()); len(found) != 0 {
		t.Errorf("after the removal the secret is in %q", found)
	}
	if l, _ := os.ReadDir(filepath.Join(s.dir, "state", "plugins", "content")); len(l) != 0 {
		t.Errorf("files are left: %v", l)
	}
	without("removed", here)
}

func code(out map[string]any) any {
	e, _ := out["error"].(map[string]any)
	return e["code"]
}

// helloZip packs plugins/hello. change is a file, and then pairs of an old and a new text.
func helloZip(t *testing.T, change ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	root := filepath.Join("..", "..", "plugins", "hello")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(p, "__pycache__") {
			return err
		}
		text, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		for i := 1; len(change) > 0 && filepath.ToSlash(rel) == change[0] && i < len(change); i += 2 {
			if !bytes.Contains(text, []byte(change[i])) {
				t.Fatalf("%s has no %s", rel, change[i])
			}
			text = bytes.ReplaceAll(text, []byte(change[i]), []byte(change[i+1]))
		}
		w, err := z.Create(filepath.ToSlash(rel))
		if err == nil {
			_, err = w.Write(text)
		}
		return err
	})
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// findSecret says where the canary is: in a file of the test, in a table or in the answers.
func (s *stack) findSecret(answers []byte) (found []string) {
	s.t.Helper()
	forms := [][]byte{[]byte(pluginCanary), []byte(base64.RawStdEncoding.EncodeToString([]byte(pluginCanary)))}
	has := func(b []byte) bool { return bytes.Contains(b, forms[0]) || bytes.Contains(b, forms[1]) }
	if has(answers) {
		found = append(found, "the answers of the server")
	}
	files := 0
	err := filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.HasPrefix(p, s.bin) {
			return nil // a file can go away meanwhile
		}
		if b, err := os.ReadFile(p); err == nil {
			if files++; has(b) {
				rel, _ := filepath.Rel(s.dir, p)
				found = append(found, rel)
			}
		}
		return nil
	})
	if err != nil || files < 5 {
		s.t.Fatalf("%d files, %v", files, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	url := ""
	for _, kv := range s.env {
		if v, ok := strings.CutPrefix(kv, "AMC_DATABASE_URL="); ok {
			url = v
		}
	}
	db, err := pgx.Connect(ctx, url)
	if err != nil {
		s.t.Fatal(err)
	}
	defer db.Close(ctx)
	rows, err := db.Query(ctx, `SELECT quote_ident(table_schema) || '.' || quote_ident(table_name) FROM information_schema.tables WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		s.t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 10 {
		s.t.Fatalf("tables: %v %v", tables, err)
	}
	for _, table := range tables {
		n := 0
		if err := db.QueryRow(ctx, `SELECT count(*) FROM `+table+` x WHERE to_jsonb(x)::text LIKE ANY($1)`, []string{"%" + string(forms[0]) + "%", "%" + string(forms[1]) + "%"}).Scan(&n); err != nil {
			s.t.Fatal(err)
		}
		if n > 0 {
			found = append(found, table)
		}
	}
	return found
}
