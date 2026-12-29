package server

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

// "aaa" asks nothing and has two modes and two models; "fake" asks and has one mode "ask".
func TestTelegramProviderChoice(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	f := private(t, e)
	ws := items(e.get("/workspaces"))[0]["id"].(string)
	e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": ws, "name": "App", "machine_id": m.id, "root": "/work/app"}, 200)
	const none = "không có gì để duyệt từ Telegram"

	f.write(tgOwner, tgOwner, "/giao Kiểm tra log", nil)
	q := f.waitIn(tgOwner, "Dùng công cụ AI nào?")
	if s := q["text"].(string); !strings.Contains(s, none) || !strings.Contains(s, "chế độ tự động (auto)") || has(q, "Tạo và chạy") {
		t.Errorf("provider screen: %v", q)
	}
	q = f.tap(q, "aaa", "Model mặc định của công cụ")
	if !strings.Contains(q["text"].(string), none) || !strings.Contains(q["text"].(string), "read-only") {
		t.Errorf("preview: %v", q["text"])
	}
	q = f.tap(q, "Đổi model", "Dùng model nào?")
	if !has(q, "small-strong") || !has(q, "small-fast") || has(q, "big") || has(q, "tiny") {
		t.Errorf("models: %v", q["reply_markup"])
	}
	q = f.tap(q, "small-fast", "· small-fast")
	wide := func(q map[string]any) map[string]any {
		t.Helper()
		q = f.tap(q, "Đổi quyền", "Agent được tự làm đến đâu?")
		if has(q, "ask") || !strings.Contains(q["text"].(string), none) {
			t.Errorf("modes: %v", q)
		}
		q = f.tap(q, "workspace-write", "Đổi quyền sang")
		if s := q["text"].(string); !strings.Contains(s, "không bao giờ được hỏi") || strings.Contains(s, "mà không hỏi bạn") {
			t.Errorf("second yes: %s", s)
		}
		return f.tap(q, "Đồng ý dùng", "<b>workspace-write</b>")
	}
	q = wide(q)

	// Another provider: its own model and mode, and back again nothing is left of the choices.
	q = f.tap(f.tap(q, "Đổi công cụ AI", "Dùng công cụ AI nào?"), "fake", "🤖 <b>fake")
	if s := q["text"].(string); !strings.Contains(s, "<b>ask</b>") || strings.Contains(s, none) {
		t.Errorf("other provider: %s", s)
	}
	q = f.tap(f.tap(q, "Đổi công cụ AI", "Dùng công cụ AI nào?"), "aaa", "Model mặc định của công cụ")
	if !strings.Contains(q["text"].(string), "<b>read-only</b>") {
		t.Errorf("the mode stayed: %v", q["text"])
	}
	q = wide(f.tap(f.tap(q, "Đổi model", "Dùng model nào?"), "small-fast", "· small-fast"))

	// What was chosen is gone meanwhile: nothing is created.
	change := func(sql string) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	change(`UPDATE machine_providers SET descriptor = jsonb_set(descriptor, '{models}', '[{"id":"small-strong","name":"small-strong"}]') WHERE provider = 'aaa'`)
	q = f.tap(q, "Tạo và chạy", "Model đã chọn không còn")
	change(`UPDATE machine_providers SET installed = false WHERE provider = 'aaa'`)
	q = f.tap(q, "Tạo và chạy", "chưa được cài")
	if has(q, "Tạo và chạy") || len(items(e.get("/tasks"))) != 0 {
		t.Errorf("another one took its place: %v", q)
	}
	change(`UPDATE machine_providers SET installed = true WHERE provider = 'aaa'`)
	q = f.tap(q, "Thử lại", "<b>workspace-write</b>")
	q = f.tap(f.tap(q, "Đổi model", "Dùng model nào?"), "small-strong", "· small-strong")
	f.tap(q, "Tạo và chạy", "Đã tạo và cho chạy")
	var spec map[string]any
	if err := e.pool.QueryRow(t.Context(), `SELECT spec FROM executions`).Scan(&spec); err != nil {
		t.Fatal(err)
	}
	if spec["provider"] != "aaa" || spec["model"] != "small-strong" || spec["permission_mode"] != "workspace-write" {
		t.Errorf("spec: %v", spec)
	}
}

// The preview names the model that the run gets, also when nobody chose one.
func TestTelegramPreviewModel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	f := private(t, e)
	ws := items(e.get("/workspaces"))[0]["id"].(string)
	project := uuid.NewString()
	set := func(model string) {
		t.Helper()
		e.call(e.admin, "PUT", "/projects/"+project, map[string]any{"workspace_id": ws, "name": "App", "machine_id": m.id, "root": "/work/app", "model": model}, 200)
	}
	created := func(q map[string]any, want any) {
		t.Helper()
		f.tap(q, "Tạo và chạy", "Đã tạo và cho chạy")
		var spec map[string]any
		if err := e.pool.QueryRow(t.Context(), `SELECT spec FROM executions ORDER BY requested_at DESC LIMIT 1`).Scan(&spec); err != nil {
			t.Fatal(err)
		}
		if spec["model"] != want {
			t.Errorf("model %v, not %v", spec["model"], want)
		}
	}
	draft := func(provider string) map[string]any {
		t.Helper()
		f.write(tgOwner, tgOwner, "/giao Sửa lỗi "+uuid.NewString()[:4], nil)
		return f.tap(f.waitIn(tgOwner, "Dùng công cụ AI nào?"), provider, "🤖 <b>"+provider)
	}
	says := func(q map[string]any, want string) {
		t.Helper()
		if s := q["text"].(string); !strings.Contains(s, "· "+want+"\n") {
			t.Errorf("the preview does not name %q: %s", want, s)
		}
	}

	// A lead gets the strong model, one agent the tool's default; the button follows.
	set("")
	q := draft("fake")
	says(q, "big (cho agent chính)")
	q = f.tap(q, "Đổi người làm", "👥 Agent chính + worker")
	q = f.tap(q, "Đổi người làm", "👤 Một agent")
	says(q, "Model mặc định của công cụ")
	created(q, nil)
	created(f.tap(draft("fake"), "Đổi người làm", "👥 Agent chính + worker"), "big")

	// The project's model, also one that was meant for another provider.
	set("tiny")
	q = draft("fake")
	says(q, "tiny (theo dự án)")
	created(q, "tiny")
	q = draft("aaa")
	says(q, "small-fast (theo dự án)")
	created(q, "small-fast")

	// A chosen one goes before both, and "automatic" goes back.
	q = f.tap(f.tap(draft("aaa"), "Đổi model", "Dùng model nào?"), "small-strong", "· small-strong")
	q = f.tap(f.tap(q, "Đổi model", "Dùng model nào?"), "Tự động", "theo dự án")
	says(q, "small-fast (theo dự án)")
}

// A second yes holds only for the provider and project that it was shown for.
func TestTelegramSecondYesIsBound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	// Both providers have a mode of this ID.
	if _, err := e.pool.Exec(t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(descriptor, '{execution_modes}', '[{"id":"ask","name":"ask"},{"id":"workspace-write","name":"workspace-write"}]') WHERE provider = 'fake'`); err != nil {
		t.Fatal(err)
	}
	f := private(t, e)
	ws := items(e.get("/workspaces"))[0]["id"].(string)
	for _, n := range []string{"app", "web"} {
		e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": ws, "name": n, "machine_id": m.id, "root": "/work/" + n}, 200)
	}
	f.write(tgOwner, tgOwner, "/giao Kiểm tra log", nil)
	q := f.tap(f.waitIn(tgOwner, "Làm trong dự án nào?"), "app", "Dùng công cụ AI nào?")
	q = f.tap(q, "aaa", "🤖 <b>aaa")
	for _, change := range []struct{ button, screen, pick, then string }{
		{"Đổi công cụ AI", "Dùng công cụ AI nào?", "fake", "🤖 <b>fake"},
		{"Đổi dự án", "Làm trong dự án nào?", "web", "Dùng công cụ AI nào?"},
	} {
		q = f.tap(f.tap(q, "Đổi quyền", "Agent được tự làm đến đâu?"), "workspace-write", "Đổi quyền sang")
		yes := data(t, q, "Đồng ý dùng")
		q = f.tap(q, "Giữ chế độ cẩn thận nhất", "🤖 <b>")
		q = f.tap(f.tap(q, change.button, change.screen), change.pick, change.then)
		f.pressIn(tgOwner, tgOwner, yes)
		f.waitIn(tgOwner, "không còn dùng nữa")
		var mode string
		if err := e.pool.QueryRow(t.Context(), `SELECT coalesce(value -> 'draft' ->> 'mode', '') FROM settings WHERE key = 'telegram'`).Scan(&mode); err != nil || mode == "workspace-write" {
			t.Errorf("after %s: mode %q %v", change.button, mode, err)
		}
		// The old button took the place of the screen, so start again, now with "fake".
		if change.pick == "fake" {
			f.write(tgOwner, tgOwner, "/giao Kiểm tra log", nil)
			q = f.tap(f.waitIn(tgOwner, "Làm trong dự án nào?"), "app", "Dùng công cụ AI nào?")
			q = f.tap(q, "fake", "🤖 <b>fake")
		}
	}
}

// The request of the assistant for a new task names the provider that it asked for.
func TestTelegramAssistantAsksWithProvider(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	m.twoProviders()
	f := private(t, e)
	f.write(tgOwner, tgOwner, "Tạo task", nil)
	s := m.soon()
	m.begin(s)
	x, exp := uuid.MustParse(s["execution_id"].(string)), time.Now().Add(time.Minute)
	m.send(m.event(ev{typ: event.ApprovalRequested, session: s["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{
		ApprovalID: uuid.New(), ToolName: "mcp__mission-control__create_task", Action: "mcp__mission-control__create_task: Read the log", Decidable: true, ExpiresAt: &exp,
		Input: map[string]any{"title": "Log", "description": "Read the log", "folder": "/work/app", "provider": "aaa", "permission_mode": "workspace-write"}}}))
	q := f.waitIn(tgOwner, "Tôi cần bạn đồng ý")
	if s := q["text"].(string); !strings.Contains(s, "Công cụ AI: <code>aaa</code>") || !strings.Contains(s, "Quyền: <code>workspace-write</code>") || strings.Contains(s, "Model:") {
		t.Errorf("request: %s", s)
	}
}
