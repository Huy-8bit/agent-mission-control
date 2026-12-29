package redact

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

func mustNew(t *testing.T, capture string, extra ...string) *Redactor {
	t.Helper()
	r, err := New(capture, extra)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestText(t *testing.T) {
	t.Parallel()
	r := mustNew(t, "standard", `ACME-\d+`)
	x := strings.Repeat("aB3d", 12) // long enough for every form
	for _, c := range []struct{ name, in, secret, keep string }{
		{"private key", "a\n-----BEGIN RSA PRIVATE KEY-----\n" + x + "\n-----END RSA PRIVATE KEY-----\nb", x, "a\n"},
		{"cut private key", "-----BEGIN PRIVATE KEY-----\n" + x, x, ""},
		{"aws", "id AKIA" + "ABCDEFGHIJKLMNOP end", "ABCDEFGHIJKLMNOP", " end"},
		{"github", "ghp_" + x, x, ""},
		{"gitlab", "glpat-" + x, x, ""},
		{"slack", "xoxb-" + x, x, ""},
		{"google", "AIza" + x[:35], x[:35], ""},
		{"api key", "key sk-ant-api03-" + x + " ok", x, " ok"},
		{"jwt", "eyJhbGciOiJ." + "eyJzdWIiOiI." + x, "eyJzdWIiOiI", ""},
		{"bearer", `curl -H "Authorization: Bearer ` + x + `" https://e.org`, x, `" https://e.org`},
		{"basic", "Authorization: Basic dXNlcjpwYXNz", "dXNlcjpwYXNz", "Authorization: Basic "},
		{"url", "postgres://bob:hunter2@db.local/x", "hunter2", "@db.local/x"},
		{"env", "export DB_PASSWORD=hunter2 && run", "hunter2", " && run"},
		{"quoted env", `API_KEY="two words" run`, "two words", " run"},
		{"json", `{"client_secret": "hunter2", "a": 1}`, "hunter2", `", "a": 1}`},
		{"flag", "mysql --password hunter2 -h x", "hunter2", " -h x"},
		{"yaml", "db:\n  password: hunter2\n", "hunter2", "db:"},
		{"user pattern", "see ACME-1234 now", "ACME-1234", " now"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := r.Text(c.in)
			if strings.Contains(got, c.secret) {
				t.Errorf("secret left in %q", got)
			}
			if !strings.Contains(got, "[REDACTED:") || !strings.Contains(strings.ReplaceAll(got, "[REDACTED:url-credentials]", "@"), c.keep) {
				t.Errorf("got %q, want to keep %q", got, c.keep)
			}
			if again := r.Text(got); strings.Count(again, "[REDACTED") != strings.Count(got, "[REDACTED") {
				t.Errorf("not stable: %q then %q", got, again)
			}
		})
	}
	for _, s := range []string{"go test ./...", "https://example.com/a?b=c", "git@github.com:a/b.git", "input_tokens: 5", "the token was refreshed", "task-management-system"} {
		if got := r.Text(s); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
	if _, err := New("standard", []string{"("}); err == nil {
		t.Error("a broken pattern was accepted")
	}
	if _, err := New("standard", []string{"a*"}); err == nil {
		t.Error("a pattern that matches everything was accepted")
	}
}

func newEvent(typ event.Type, payload any) *event.Event {
	id := uuid.New()
	e := &event.Event{EventID: uuid.New(), SchemaVersion: 1, Type: typ, Timestamp: time.Now(), Provider: "p", MachineID: uuid.New(),
		SessionID: &id, Source: event.SourceHook, Basis: event.Reported, Severity: event.Info, Summary: "password=hunter2 " + strings.Repeat("s", 1000)}
	e.SetPayload(payload)
	return e
}

func TestEventNested(t *testing.T) {
	t.Parallel()
	r := mustNew(t, "standard")
	e := newEvent(event.ToolStarted, event.Tool{Name: "x", Kind: "mcp", Input: map[string]any{
		"list": []any{map[string]any{"apiKey": "hunter2", "max_tokens": "500", "n": 12345678901234567}}, "text": "token=hunter2"}})
	e.Raw = json.RawMessage(`{"a":["password=hunter2"]}`)
	if err := r.Event(e); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(e)
	if strings.Contains(string(b), "hunter2") {
		t.Errorf("secret left: %s", b)
	}
	if !strings.Contains(string(b), `"500"`) || !strings.Contains(string(b), "12345678901234567") {
		t.Errorf("harmless values changed: %s", b)
	}
	if len(e.Summary) > maxSummary {
		t.Error("the summary is too long")
	}
}

func TestLimits(t *testing.T) {
	t.Parallel()
	r := mustNew(t, "standard")
	long := strings.Repeat("é", 150<<10)
	e := newEvent(event.MessageUser, event.Message{Text: long})
	if err := r.Event(e); err != nil {
		t.Fatal(err)
	}
	var m event.Message
	_ = e.DecodePayload(&m)
	if len(m.Text) > MaxMessage || !m.Truncated || !utf8.ValidString(m.Text) {
		t.Errorf("message: %d bytes, truncated %v", len(m.Text), m.Truncated)
	}
	e = newEvent(event.ToolCompleted, event.Tool{Name: "Bash", Kind: "command", OutputExcerpt: long, Command: &event.Command{Command: long}})
	_ = r.Event(e)
	var tool event.Tool
	_ = e.DecodePayload(&tool)
	if len(tool.OutputExcerpt) > MaxOutput || len(tool.Command.Command) > MaxCommand || !tool.Truncated {
		t.Error("the tool limits do not hold")
	}
	// "<" takes six bytes in JSON, so the content limit alone is not enough.
	e = newEvent(event.ArtifactCreated, event.Artifact{Kind: "diff", Content: strings.Repeat("<", MaxContent)})
	_ = r.Event(e)
	if b, _ := json.Marshal(e); len(b) > event.MaxSize {
		t.Errorf("the event has %d bytes", len(b))
	}
	// The input of a request stays whole, that of a tool does not.
	text := strings.Repeat("ă", 25_000)
	e = newEvent(event.ApprovalRequested, event.ApprovalRequest{ToolName: "x", Action: text, Input: map[string]any{"changes": []any{map[string]any{"instructions": text}}}})
	_ = r.Event(e)
	var ask event.ApprovalRequest
	_ = e.DecodePayload(&ask)
	if got := ask.Input["changes"].([]any)[0].(map[string]any)["instructions"]; got != text || len(ask.Action) > MaxField {
		t.Errorf("a request: %d bytes of action", len(ask.Action))
	}
	e = newEvent(event.ArtifactCreated, event.Artifact{Kind: "diff", Content: strings.Repeat("<", MaxContent)})
	_ = r.Event(e)
	var a event.Artifact
	_ = e.DecodePayload(&a)
	if !a.Truncated || a.Content == "" {
		t.Error("the artifact is not marked as truncated")
	}
}

func TestMetadata(t *testing.T) {
	t.Parallel()
	r := mustNew(t, Metadata)
	const secret = "CONTENT"
	code := 1
	for _, c := range []struct {
		typ     event.Type
		payload any
	}{
		{event.MessageUser, event.Message{Text: secret}},
		{event.ToolFailed, event.Tool{Name: "Bash", Kind: "command", Input: map[string]any{"command": secret}, InputSummary: secret, OutputExcerpt: secret, Error: secret,
			Command: &event.Command{Command: "A=1 make " + secret, ExitCode: &code}}},
		{event.FileModified, event.File{Path: "/a", Change: "modified", Patch: secret}},
		{event.AgentCompleted, event.Agent{Description: secret, Result: secret, Name: secret}},
		{event.ApprovalRequested, event.ApprovalRequest{ToolName: "Bash", Action: secret, Input: map[string]any{"x": secret}, Reason: secret}},
		{event.ArtifactCreated, event.Artifact{Title: "Final result", Content: secret}},
		{event.ExecutionUpdated, event.Execution{Status: "FAILED", Result: secret, Error: secret}},
		{event.TaskCreated, event.Task{Title: secret, Description: secret}},
		{event.NotificationRaised, event.Notification{Title: secret, Body: secret}},
		{event.SessionUpdated, event.Session{Title: secret}},
	} {
		e := newEvent(c.typ, c.payload)
		e.Summary, e.Raw = secret, json.RawMessage(`"`+secret+`"`)
		if err := r.Event(e); err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(e); strings.Contains(string(b), secret) {
			t.Errorf("%s keeps content: %s", c.typ, b)
		}
		if c.typ == event.ToolFailed {
			var p event.Tool
			_ = e.DecodePayload(&p)
			if p.Command.Command != "make" || *p.Command.ExitCode != 1 {
				t.Errorf("command: %+v", p.Command)
			}
		}
	}
}

func TestSpeed(t *testing.T) {
	t.Parallel()
	r := mustNew(t, "standard")
	began := time.Now()
	for _, s := range []string{strings.Repeat("password", 4<<10), strings.Repeat("a=", 10<<10), strings.Repeat("eyJ.", 8<<10), strings.Repeat(`"token":"`, 3<<10)} {
		r.Text(s)
	}
	if d := time.Since(began); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestFindAndCustom(t *testing.T) {
	t.Parallel()
	m := Find("a\npassword=hunter22 b")
	if len(m) != 1 || m[0].Kind != "secret" || m[0].Name != "password=" || m[0].Value != "hunter22" {
		t.Errorf("%+v", m)
	}
	r, err := New("standard", []string{`INTERNAL-\d+`})
	if err != nil {
		t.Fatal(err)
	}
	if i := r.Custom("x INTERNAL-7"); i != 2 {
		t.Errorf("at %d", i)
	}
	if i := r.Custom("password=hunter22"); i != -1 {
		t.Errorf("a built-in pattern counts as an own one: %d", i)
	}
}

func TestHide(t *testing.T) {
	r, err := New("standard", nil)
	if err != nil {
		t.Fatal(err)
	}
	v := `a"b<c>/é+9`
	r.Hide(v, "abc", "", "a\"b<c>")
	j, _ := json.Marshal(map[string]string{"x": v})
	for _, s := range []string{v, "x" + v + "y", string(j), url.QueryEscape(v), url.PathEscape(v), base64.StdEncoding.EncodeToString([]byte(v)), base64.URLEncoding.EncodeToString([]byte(v))} {
		if got := r.Text(s); !strings.Contains(got, "[REDACTED:plugin-secret]") || strings.Contains(got, "+9") {
			t.Errorf("%q gave %q", s, got)
		}
	}
	if got := r.Text("abc"); got != "abc" {
		t.Errorf("a very short value blanks out text: %q", got)
	}
}
