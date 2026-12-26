package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

// private starts a bot that already works in the private chat of the owner.
func private(t *testing.T, e *env) *fakeTelegram {
	t.Helper()
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO settings (key, value) VALUES ('telegram', '{"home": 77, "config": -100200300}')`); err != nil {
		t.Fatal(err)
	}
	return startBot(t, e)
}

// tap presses a button and returns the screen that takes the place of the message.
func (f *fakeTelegram) tap(q map[string]any, label, want string) map[string]any {
	f.t.Helper()
	f.pressIn(tgOwner, tgOwner, data(f.t, q, label))
	m := f.waitIn(tgOwner, want)
	if m["_"] != "editMessageText" || m["message_id"] != 9.0 {
		f.t.Errorf("%q made a new message: %v", label, m)
	}
	return m
}

func has(m map[string]any, label string) bool {
	b, _ := json.Marshal(m["reply_markup"])
	return strings.Contains(string(b), label)
}

func (e *env) task(m *machine, title string, run bool) string {
	e.t.Helper()
	return e.call(e.admin, "POST", "/tasks", map[string]any{"title": title, "run": run, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)["id"].(string)
}

func TestTelegramTasksByButton(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)

	// Not started yet: the list, the task, run.
	id := e.task(m, "Sửa *đăng nhập* `x`", false)
	f.write(tgOwner, tgOwner, "/start", nil)
	q := f.waitIn(tgOwner, "Đang chạy: 0")
	q = f.tap(q, "Công việc", "Không có việc nào")
	q = f.tap(q, "Chưa chạy", "<b>Sửa ∗đăng nhập∗ 'x'</b>")
	q = f.tap(q, "⚪️", "Chưa bắt đầu")
	if has(q, "Dừng") || has(q, "Nhắn agent") || has(q, "Xem kết quả") {
		t.Errorf("buttons that cannot work: %v", q["reply_markup"])
	}
	q = f.tap(q, "Chạy", "Đã cho chạy")
	run := m.soon()
	m.begin(run)

	// The progress updates itself, in the same message.
	step := func(tool, command string, at time.Time) {
		x := uuid.MustParse(run["execution_id"].(string))
		m.send(m.event(ev{typ: event.ToolStarted, session: run["external_session_id"].(string), tool: tool, exec: &x, at: at, payload: event.Tool{Name: "Bash", Kind: "command", InputSummary: command}}))
	}
	step("one", "ls `a` **b**", time.Now())
	q = f.tap(q, "Tiến độ", "1 bước")
	if s := q["text"].(string); !strings.Contains(s, "<code>ls 'a' **b**</code>") || !strings.Contains(s, "tự cập nhật") {
		t.Errorf("progress: %s", s)
	}
	step("two", "go test ./...", time.Now())
	if q = f.waitIn(tgOwner, "2 bước"); q["_"] != "editMessageText" || q["message_id"] != 9.0 || !strings.Contains(q["text"].(string), "🧪") {
		t.Errorf("the update: %v", q)
	}

	// Stop, and go on.
	f.write(tgOwner, tgOwner, "/viec", nil)
	q = f.tap(f.waitIn(tgOwner, "Đang chạy: 1"), "1 🔵", "Trả lời tin này")
	stop := data(t, q, "Dừng")
	q = f.tap(q, "Dừng", "Đã yêu cầu dừng")
	if has(q, "Dừng") {
		t.Error("it can be stopped twice")
	}
	x := uuid.MustParse(run["execution_id"].(string))
	m.send(m.end(run["external_session_id"].(string), time.Now()), m.event(ev{typ: event.ExecutionUpdated, session: run["external_session_id"].(string), exec: &x, at: time.Now(), basis: event.Measured, payload: event.Execution{Status: event.StatusCancelled}}))
	q = f.waitIn(tgOwner, "Bị dừng giữa chừng")
	q = f.tap(q, "Chạy tiếp", "Đang chạy tiếp")
	run = m.soon()
	if run["task_id"] != id || run["resume"] != true {
		t.Errorf("it did not go on: %v", run)
	}
	f.pressIn(tgOwner, tgOwner, stop) // the button of the first run must not stop the second
	f.waitIn(tgOwner, "Không dừng được")
	m.begin(run)

	// A long result: the beginning, then all of it in pages.
	m.finish(run, "Đầu tiên\n"+strings.Repeat("một dòng của kết quả\n", 250)+"Cuối cùng")
	q = f.waitIn(tgOwner, "chờ bạn duyệt")
	if strings.Contains(q["text"].(string), "Đầu tiên") {
		t.Error("the result went out without a request")
	}
	q = f.tap(q, "Xem kết quả", "Đầu tiên")
	if n := len([]rune(q["text"].(string))); n > 1200 {
		t.Errorf("the beginning has %d characters", n)
	}
	q = f.tap(q, "Xem thêm", "Đầu tiên")
	q = f.tap(q, "▶️", "Cuối cùng")
	q = f.tap(q, "Thu gọn", "Đầu tiên")

	// Write to the agent, with and without the reply that Telegram opens.
	f.pressIn(tgOwner, tgOwner, data(t, q, "Nhắn agent"))
	ask := f.waitIn(tgOwner, "Viết tin cho agent")
	if u := ask["reply_markup"].(map[string]any); u["force_reply"] != true {
		t.Errorf("question: %v", u)
	}
	f.write(tgOwner, tgOwner, "thêm tài liệu", nil)
	f.waitIn(tgOwner, "Đã chuyển cho agent")
	if run = m.soon(); run["task_id"] != id || !strings.Contains(run["prompt"].(string), "thêm tài liệu") {
		t.Errorf("the message went elsewhere: %v", run)
	}
	m.begin(run)
	m.finish(run, "Xong")
	q = f.tap(f.waitIn(tgOwner, "chờ bạn duyệt"), "Duyệt, xong việc", "Bạn đã duyệt")
	if x := e.get("/tasks/" + id); x["status"] != "COMPLETED" {
		t.Errorf("task: %v", x["status"])
	}
	q = f.tap(q, "Công việc", "Không có việc nào")
	f.tap(q, "Gần đây", "1. 🟢")

	// The next words are for the assistant again.
	f.write(tgOwner, tgOwner, "chào", nil)
	if s := m.soon(); s["assistant"] != true {
		t.Errorf("the words went to the agent: %v", s)
	}
}

func TestTelegramListPages(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		e.task(m, "Việc "+n, false)
	}
	f.write(tgOwner, tgOwner, "/tasks", nil)
	q := f.tap(f.waitIn(tgOwner, "Công việc"), "Chưa chạy", "5. ⚪️")
	if strings.Contains(q["text"].(string), "6. ") || !has(q, "1/2") {
		t.Errorf("first page: %v", q)
	}
	q = f.tap(q, "▶️", "7. ⚪️ <b>Việc a</b>")

	// Nothing changed since: Telegram says so, and that is not an error. A message that is
	// too old to change gets a successor.
	f.refuseEdit.Store("Bad Request: message is not modified")
	f.pressIn(tgOwner, tgOwner, data(t, q, "Làm mới"))
	f.pressIn(tgOwner, tgOwner, "-")
	q = f.tap(q, "🏠", "Mission Control")
	f.refuseEdit.Store("Bad Request: message can't be edited")
	f.pressIn(tgOwner, tgOwner, data(t, q, "Cách dùng"))
	if x := f.waitIn(tgOwner, "Tôi là trợ lý"); x["_"] != "sendMessage" {
		t.Errorf("no new message: %v", x)
	}
	if f.said("Có lỗi khi xử lý") != 0 {
		t.Error("an error was reported")
	}
}

func TestTelegramInbox(t *testing.T) {
	t.Parallel()
	const stranger = 666
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	e.task(m, "Triển khai", true)
	run := m.soon()
	m.begin(run)
	ask := func(action string) string {
		id := uuid.New()
		x, exp := uuid.MustParse(run["execution_id"].(string)), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: run["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id, ToolName: "Bash", Action: action, Decidable: true, ExpiresAt: &exp}}))
		return id.String()
	}
	state := func(id string) any {
		return e.call(m.token, "GET", "/collector/approvals/"+id+"?wait=0", nil, 200)["status"]
	}
	long := ask("rm **/x** `y` " + strings.Repeat("z", 4000))
	f.waitIn(tgOwner, "xin phép dùng")
	f.write(tgOwner, tgOwner, "/inbox", nil)
	q := f.waitIn(tgOwner, "Đang chờ bạn: 1")
	if strings.Contains(q["text"].(string), "rm ") {
		t.Error("the action is in the list")
	}
	q = f.tap(q, "1 🔐", "rm **/x** `y`") // exactly as it is, without marks taken out
	if !strings.Contains(q["text"].(string), "ký tự không hiện ở đây") {
		t.Errorf("nothing says that a part is missing: %v", q["text"])
	}

	// Only the owner says yes; an agent has no way at all.
	yes := data(t, q, "Cho phép")
	f.pressIn(tgOwner, stranger, yes)
	f.pressIn(stranger, stranger, yes)
	f.write(stranger, stranger, "/inbox", nil)
	f.waitIn(stranger, "chưa được phép")
	e.call(m.token, "POST", "/approvals/"+long+"/decision", map[string]any{"decision": "approve"}, 403)
	if s := state(long); s != "PENDING" {
		t.Fatalf("somebody else answered: %v", s)
	}
	q = f.tap(q, "Từ chối", "Đã từ chối")
	if s := state(long); s != "REJECTED" {
		t.Errorf("approval: %v", s)
	}
	f.tap(q, "Hộp thư", "Không có gì cần bạn")
	f.pressIn(tgOwner, tgOwner, yes) // the old button
	f.waitIn(tgOwner, "đã được trả lời rồi")
	if s := state(long); s != "REJECTED" {
		t.Errorf("the old button changed it: %v", s)
	}
}

func TestTelegramNewTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	if _, err := e.pool.Exec(t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(descriptor, '{execution_modes}', '[{"id":"ask","name":"Ask","description":"Asks first"},{"id":"free","name":"Automatic","description":"Never asks"}]')`); err != nil {
		t.Fatal(err)
	}
	f := private(t, e)
	tasks := func() int { return len(items(e.get("/tasks"))) }

	f.write(tgOwner, tgOwner, "/giao không có dự án", nil)
	f.waitIn(tgOwner, "Chưa có dự án nào")
	ws := items(e.get("/workspaces"))[0]["id"].(string)
	for _, n := range []string{"COB", "Web"} {
		e.call(e.admin, "PUT", "/projects/"+uuid.NewString(), map[string]any{"workspace_id": ws, "name": n, "machine_id": m.id, "root": "/work/" + n}, 200)
	}
	// A freer default of the workspace must not be used behind the person's back.
	if _, err := e.pool.Exec(t.Context(), `UPDATE workspaces SET settings = settings || '{"default_permission_mode":"free"}'`); err != nil {
		t.Fatal(err)
	}

	f.write(tgOwner, tgOwner, "/menu", nil)
	f.pressIn(tgOwner, tgOwner, data(t, f.waitIn(tgOwner, "Mission Control"), "Task mới"))
	f.waitIn(tgOwner, "Bạn muốn agent làm gì?")
	f.write(tgOwner, tgOwner, "Kiểm tra log\nChi tiết: tối qua", map[string]any{"message_id": 500, "from": map[string]any{"id": 1}, "chat": map[string]any{"id": tgOwner}, "text": "x"})
	q := f.waitIn(tgOwner, "Làm trong dự án nào?")
	q = f.tap(q, "COB", "<b>Hỏi từng việc</b>")
	if tasks() != 0 {
		t.Fatal("a task was made before the yes")
	}

	q = f.tap(q, "Đổi người làm", "👥 Agent chính + worker") // a choice of the person, kept from here on

	// The free mode needs a second yes, and another project ends it.
	free := func(q map[string]any) map[string]any {
		t.Helper()
		q = f.tap(q, "Đổi quyền", "Agent được tự làm đến đâu?")
		return f.tap(q, "Tự động", "Đổi quyền sang")
	}
	q = f.tap(free(q), "Giữ chế độ cẩn thận nhất", "<b>Hỏi từng việc</b>")
	q = f.tap(free(q), "Đồng ý dùng", "<b>Tự động</b>")
	q = f.tap(q, "Đổi dự án", "Làm trong dự án nào?")
	q = f.tap(q, "Web", "<b>Hỏi từng việc</b>")
	goes := data(t, q, "Tạo và chạy")
	f.pressIn(tgOwner, 666, goes)
	q = f.tap(q, "Tạo và chạy", "Đã tạo và cho chạy")
	f.pressIn(tgOwner, tgOwner, goes) // twice
	f.waitIn(tgOwner, "không còn dùng nữa")
	run := m.soon()
	if !strings.Contains(run["instructions"].(string), "# You lead a team") || run["cwd"] != "/work/Web" || run["permission_mode"] != "ask" || !strings.Contains(run["prompt"].(string), "tối qua") {
		t.Errorf("spec: %v", run)
	}
	if n := tasks(); n != 1 {
		t.Errorf("%d tasks", n)
	}
	m.begin(run)
	m.finish(run, "ok")
	f.waitIn(tgOwner, "chờ bạn duyệt")

	// The same project again, now with the free mode; an older draft is dead.
	f.write(tgOwner, tgOwner, "/giao Việc cũ", nil)
	old := data(t, f.waitIn(tgOwner, "Việc cũ"), "Tạo và chạy")
	f.write(tgOwner, tgOwner, "/giao Việc mới", nil)
	q = f.waitIn(tgOwner, "Việc mới")
	f.pressIn(tgOwner, tgOwner, old)
	f.waitIn(tgOwner, "không còn dùng nữa")
	q = f.tap(free(q), "Đồng ý dùng", "<b>Tự động</b>")
	f.tap(q, "Tạo và chạy", "Đã tạo và cho chạy")
	if run = m.soon(); run["permission_mode"] != "free" || run["cwd"] != "/work/Web" || run["prompt"] != "Việc mới" {
		t.Errorf("spec: %v", run)
	}

	// Only create, and discard.
	f.write(tgOwner, tgOwner, "/giao Để sau", nil)
	q = f.tap(f.waitIn(tgOwner, "Để sau"), "Chỉ tạo", "Chưa bắt đầu")
	if !has(q, "Chạy") {
		t.Errorf("it cannot be run: %v", q)
	}
	f.write(tgOwner, tgOwner, "/giao Thôi", nil)
	f.tap(f.waitIn(tgOwner, "Thôi"), "Bỏ", "chưa tạo gì")
	if n := tasks(); n != 3 {
		t.Errorf("%d tasks", n)
	}
}

func TestTelegramLongAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	f.write(tgOwner, tgOwner, "Kể đi", nil)
	s := m.soon()
	m.begin(s)
	m.finish(s, "Mở đầu\n"+strings.Repeat("một dòng của câu trả lời\n", 100)+"Kết thúc")
	q := f.waitIn(tgOwner, "Mở đầu")
	if strings.Contains(q["text"].(string), "Kết thúc") {
		t.Error("the long answer is not shortened")
	}
	f.tap(q, "Xem thêm", "Kết thúc")
}

func TestTelegramLeaves(t *testing.T) {
	l := leaves("a\n```go\n"+strings.Repeat("x := 1\n", 50)+"```\nb **c**", 150)
	if len(l) < 3 {
		t.Fatalf("%d pages", len(l))
	}
	for _, p := range l {
		if s := markup(p); strings.Count(s, "<pre>") != 1 || strings.Contains(s, "```") {
			t.Errorf("page: %q", s)
		}
	}
	if s := markup(l[len(l)-1]); !strings.HasSuffix(s, "b <b>c</b>") {
		t.Errorf("marks after code: %q", s)
	}
	if s := markup(code("a ``` <b> **c**")); strings.Count(s, "<pre>") != 1 || !strings.Contains(s, "&lt;b&gt; **c**") {
		t.Errorf("code: %q", s)
	}
}
