package server

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/internal/plugin"
)

func TestTelegramPlugins(t *testing.T) {
	t.Parallel()
	const stranger = 666
	e := newEnv(t)
	m := e.machine("desk", true)
	x, y := installed("jira", plugin.Approved), installed("other", plugin.Pending)
	x.Config, x.SecretsSet = map[string]any{"base_url": "https://canary.example"}, []string{"token"}
	x.Manifest.Description = "<b>Free</b> `x` **y**\n/capnhat @someone https://evil.example " + strings.Repeat("z", 400)
	x.Manifest.Hosts = []string{"*.atlassian.net"}
	m.report(x, y)
	e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Kho *hàng*"}, 201)
	f := private(t, e)
	b := e.runningBot()
	is := func(want string) {
		t.Helper()
		if got := e.switches(x.ID); got != want {
			t.Fatalf("switches %q, want %q", got, want)
		}
	}

	f.write(tgOwner, tgOwner, "/plugins", nil)
	list := f.waitIn(tgOwner, "<b>jira</b>")
	words(t, list, "đã duyệt", "<b>other</b>", "chờ bạn duyệt", "tắt", "desk", "trong ứng dụng web")
	if q := f.tap(list, "other", "chưa được duyệt"); has(q, "Bật ở mọi nơi") {
		t.Errorf("a button for a plugin that is not approved: %v", q)
	}
	f.pressIn(tgOwner, tgOwner, plugSwitch(y.ID, uuid.Nil, true)) // made up
	if q := f.waitIn(tgOwner, "cần được duyệt trước"); has(q, "Có, bật") {
		t.Errorf("a question: %v", q)
	}

	q := f.tap(list, "jira", "Secret đã đặt")
	words(t, q, "<code>&lt;b&gt;Free&lt;/b&gt; 'x' **y** /capnhat @someone", "…</code>", "<code>token</code>", "<code>*.atlassian.net</code>", "có thể ghi")
	if s := q["text"].(string); strings.Contains(s, "canary") || strings.Contains(s, "base_url") || strings.Contains(s, strings.Repeat("z", 300)) {
		t.Errorf("shown: %s", s)
	}

	// The first press only asks. A no, a stranger, an old and a used yes change nothing.
	ask := func() map[string]any {
		t.Helper()
		f.pressIn(tgOwner, tgOwner, plugSwitch(x.ID, uuid.Nil, true))
		return f.waitIn(tgOwner, "Bật <b>jira</b>")
	}
	q = f.tap(q, "Bật ở mọi nơi", "Bật <b>jira</b>")
	words(t, q, "ở mọi nơi?", "không phải rào chặn", "60 giây")
	no := data(t, q, "Có, bật")
	f.tap(q, "Không", "Không đổi gì cả")
	f.pressIn(tgOwner, tgOwner, no)
	f.waitIn(tgOwner, "đã quá hạn")
	yes := data(t, ask(), "Có, bật")
	f.pressIn(tgOwner, stranger, yes)
	f.handled(b)
	is("")
	if err := b.change(t.Context(), func(s *tgState) { d := *s.Plug; d.At = d.At.Add(-61 * time.Second); s.Plug = &d }); err != nil {
		t.Fatal(err)
	}
	f.pressIn(tgOwner, tgOwner, yes)
	f.waitIn(tgOwner, "đã quá hạn")
	is("")

	// The plugin changes between the question and the yes.
	now := time.Now().UTC().Truncate(time.Microsecond)
	for name, change := range map[string]func(){
		"other files":   func() { x.Digest = "d2" },
		"approved anew": func() { x.ApprovedAt = &now },
		"not approved":  func() { x.Status = plugin.Pending },
	} {
		t.Log(name)
		x.Status = plugin.Approved
		m.report(x, y)
		q = ask()
		change()
		m.report(x, y)
		q = f.tap(q, "Có, bật", "đã thay đổi từ lúc bạn xem")
		words(t, q, "Chưa đổi gì")
		is("")
	}
	x.Status = plugin.Approved
	m.report(x, y)

	q = ask()
	yes = data(t, q, "Có, bật")
	q = f.tap(q, "Có, bật", "Đã bật")
	words(t, q, "bật ở mọi nơi")
	is("all true Telegram 77 telegram")
	f.pressIn(tgOwner, tgOwner, yes)
	f.waitIn(tgOwner, "đã dùng rồi")

	// Somebody else switches it off after the question.
	q = f.tap(q, "Tắt ở mọi nơi", "Tắt <b>jira</b>")
	e.call(e.admin, "PUT", "/plugins/"+x.ID.String()+"/scope", map[string]any{"enabled": false}, 200)
	q = f.tap(q, "Có, tắt", "đã thay đổi từ lúc bạn xem")

	// One workspace.
	q = f.tap(q, "Theo workspace", "Kho ∗hàng∗")
	words(t, q, "(theo cài đặt chung)")
	q = f.tap(f.tap(q, "Bật: Kho *hàng*", "trong workspace <b>Kho ∗hàng∗</b>?"), "Có, bật", "Đã bật")
	words(t, q, "chỉ bật ở: Kho ∗hàng∗")
	is("all false test admin api, workspace true Telegram 77 telegram")

	// A plugin that is not approved can still be switched off.
	x.Status = plugin.Changed
	m.report(x, y)
	f.tap(f.tap(f.tap(q, "Theo workspace", "Kho ∗hàng∗"), "Tắt: Kho *hàng*", "Tắt <b>jira</b>"), "Có, tắt", "Đã tắt")
	is("all false test admin api, workspace false Telegram 77 telegram")

	m.report(y)
	f.pressIn(tgOwner, tgOwner, "B:"+x.ID.String())
	f.waitIn(tgOwner, "không còn nữa")
	for _, junk := range []string{"T:1:x", "T:1:" + tiny(x.ID) + ":x", "T:", "Y:", "b:", "B:x:no"} {
		f.pressIn(tgOwner, tgOwner, junk)
	}
	f.waitIn(tgOwner, "đã quá hạn")
	f.handled(b)
}

func TestTelegramPluginApproval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	x := installed("jira", plugin.Approved)
	m.report(x)
	f := private(t, e)
	f.write(tgOwner, tgOwner, "Bật plugin Jira", nil)
	talk := m.soon()
	m.begin(talk)
	run := uuid.MustParse(talk["execution_id"].(string))
	ask := func(input map[string]any) {
		exp := time.Now().Add(10 * time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: talk["external_session_id"].(string), exec: &run, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: uuid.New(), ToolName: "mcp__mission-control__set_plugin",
			Action: "mcp__mission-control__set_plugin: raw", Input: input, Decidable: true, ExpiresAt: &exp}}))
	}
	args := map[string]any{"plugin_id": x.ID.String(), "enabled": true}
	ask(args)
	q := f.waitIn(tgOwner, "Tôi cần bạn đồng ý")
	words(t, q, "Bật <b>jira</b> <code>1.0.0</code> ở mọi nơi", "đã duyệt", "Công cụ:")
	if strings.Contains(q["text"].(string), "raw") {
		t.Errorf("the request: %s", q["text"])
	}
	words(t, f.tap(q, "Cho phép", "Đã cho phép"), "Bật <b>jira</b>")
	e.call(m.token, "POST", "/assistant/call", map[string]any{"execution_id": run, "tool": "set_plugin", "arguments": args}, 200)
	if s := e.switches(x.ID); s != "all true Telegram assistant" {
		t.Error(s)
	}
	e.call(e.admin, "PUT", "/plugins/"+x.ID.String()+"/scope", map[string]any{"enabled": true, "workspace_id": e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Shop"}, 201)["id"]}, 200)
	ask(map[string]any{"plugin_id": x.ID.String(), "enabled": false})
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "Tắt <b>jira</b>", "Vẫn bật ở 1 nơi", "Shop")
	ask(map[string]any{"plugin_id": uuid.NewString(), "enabled": true})
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "raw", "Nên từ chối")
	ask(map[string]any{"plugin_id": x.ID.String(), "enabled": true, "note": "x"})
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "raw", "Nên từ chối")
}

// Off everywhere does not reach a place with an on of its own, and the person must know.
func TestTelegramPluginStaysOn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	x := installed("jira", plugin.Approved)
	m.report(x)
	ws := e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Shop"}, 201)["id"].(string)
	project := uuid.NewString()
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO projects (id, workspace_id, name) VALUES ($1, $2, 'Web')`, project, ws); err != nil {
		t.Fatal(err)
	}
	set := func(body map[string]any) {
		t.Helper()
		e.call(e.admin, "PUT", "/plugins/"+x.ID.String()+"/scope", body, 200)
	}
	is := func(want string) {
		t.Helper()
		if got := e.switches(x.ID); got != want {
			t.Fatalf("switches %q, want %q", got, want)
		}
	}
	set(map[string]any{"enabled": true})
	set(map[string]any{"enabled": true, "workspace_id": ws})
	set(map[string]any{"enabled": true, "project_id": project})
	f := private(t, e)
	b := e.runningBot()
	f.write(tgOwner, tgOwner, "/plugins", nil)
	q := f.tap(f.waitIn(tgOwner, "<b>jira</b>"), "jira", "Đang: ")

	q = f.tap(q, "Tắt ở mọi nơi", "Tắt <b>jira</b>")
	words(t, q, "Vẫn bật ở 2 nơi", "Shop", "dự án Web")
	all := data(t, q, "Tắt ở tất cả các nơi")
	q = f.tap(q, "Có, tắt", "Đã tắt cài đặt này")
	words(t, q, "Vẫn bật ở 2 nơi", "Shop", "dự án Web")
	is("all false Telegram 77 telegram, project true test admin api, workspace true test admin api")

	// A workspace does not reach its projects either.
	q = f.tap(f.tap(q, "Theo workspace", "Shop"), "Tắt: Shop", "Tắt <b>jira</b>")
	words(t, q, "Vẫn bật ở 1 nơi", "dự án Web")
	q = f.tap(q, "Không", "Không đổi gì cả")

	// All places need a second press, and only for the places that were shown.
	q = f.tap(q, "Tắt ở tất cả các nơi", "ở tất cả các nơi?")
	words(t, q, "Shop", "dự án Web", "60 giây")
	set(map[string]any{"enabled": false, "project_id": project})
	q = f.tap(q, "Có, tắt ở tất cả", "đã thay đổi từ lúc bạn xem")
	is("all false Telegram 77 telegram, project false test admin api, workspace true test admin api")
	set(map[string]any{"enabled": true, "project_id": project})
	f.pressIn(tgOwner, tgOwner, all)
	q = f.waitIn(tgOwner, "ở tất cả các nơi?")
	yes := data(t, q, "Có, tắt ở tất cả")
	q = f.tap(q, "Có, tắt ở tất cả", "Đã tắt ở tất cả các nơi")
	is("all false Telegram 77 telegram, project false Telegram 77 telegram, workspace false Telegram 77 telegram")
	if has(q, "Tắt ở tất cả các nơi") {
		t.Error("there is nothing left to switch off")
	}
	set(map[string]any{"enabled": true, "project_id": project})
	f.pressIn(tgOwner, tgOwner, yes)
	f.waitIn(tgOwner, "đã dùng rồi")
	f.handled(b)
	is("all false Telegram 77 telegram, project true test admin api, workspace false Telegram 77 telegram")
}

func TestTelegramPluginWords(t *testing.T) {
	ws, project := uuid.New(), uuid.New()
	names := map[uuid.UUID]string{ws: "Shop", project: "Web"}
	p := &Plugin{Scopes: []PluginScope{{Enabled: true}, {WorkspaceID: &ws}, {ProjectID: &project, Enabled: true}}}
	for vi, want := range map[bool]string{true: "bật ở mọi nơi; bật riêng ở: dự án Web; tắt ở: Shop", false: "on everywhere; on by itself in: project Web; off in: Shop"} {
		if s := (&telegram{vi: vi}).plugWhere(p, names); s != want {
			t.Errorf("%q", s)
		}
	}
	if s := plugSwitch(uuid.New(), uuid.New(), true); len(s) > 64 {
		t.Errorf("%d bytes", len(s))
	}
	if s := authored("a`b\u202e\n*c*", 5); s != "`a'b …`" {
		t.Errorf("%q", s)
	}
}
