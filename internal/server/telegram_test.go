package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"missioncontrol/internal/config"
	"missioncontrol/internal/event"
)

// fakeTelegram stands for the Bot API. No test talks to the real one.
type fakeTelegram struct {
	t       *testing.T
	mu      sync.Mutex
	updates []map[string]any
	calls   []map[string]any // with the method in "_"
	next    int
	posters []any // administrators besides the owner
	at      int   // what was read by wait

	refusePhoto atomic.Bool
	refuseEdit  atomic.Value // what Telegram says to the next change of a message
}

const (
	tgSecret = "12345678:synthetic-token-for-tests-only-0000"
	tgChatID = -100200300
	tgOwner  = 77
)

func (f *fakeTelegram) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	method, ok := strings.CutPrefix(r.URL.Path, "/bot"+tgSecret+"/")
	if !ok {
		w.WriteHeader(404)
		w.Write([]byte(`{"ok":false,"error_code":404,"description":"Not Found"}`))
		return
	}
	in := map[string]any{}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			f.t.Errorf("form: %v", err)
			return
		}
		for k, v := range r.MultipartForm.Value {
			in[k] = v[0]
		}
		for k, v := range r.MultipartForm.File {
			h, _ := v[0].Open()
			b, _ := io.ReadAll(h)
			in["field"], in["file"], in["bytes"] = k, v[0].Filename, b
		}
	} else {
		json.NewDecoder(r.Body).Decode(&in)
	}
	in["_"] = method
	if method == "sendPhoto" && f.refusePhoto.Load() {
		w.WriteHeader(400)
		w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: PHOTO_INVALID_DIMENSIONS"}`))
		return
	}
	if method == "sendMessage" || method == "editMessageText" {
		f.check(in)
	}
	if why, _ := f.refuseEdit.Load().(string); why != "" && method == "editMessageText" {
		f.refuseEdit.Store("")
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 400, "description": why})
		return
	}
	var out any = true
	switch method {
	case "getMe":
		out = map[string]any{"id": 1, "username": "test_bot"}
	case "getChat":
		out = map[string]any{"id": in["chat_id"], "type": "supergroup"}
	case "getChatAdministrators":
		f.mu.Lock()
		out = append([]any{map[string]any{"status": "administrator", "user": map[string]any{"id": 78}}, map[string]any{"status": "administrator", "can_post_messages": true, "user": map[string]any{"id": 1}},
			map[string]any{"status": "creator", "user": map[string]any{"id": tgOwner}}}, f.posters...)
		f.mu.Unlock()
	case "getUpdates":
		for range 50 {
			f.mu.Lock()
			l := []map[string]any{}
			for _, u := range f.updates {
				if float64(u["update_id"].(int)) >= in["offset"].(float64) {
					l = append(l, u)
				}
			}
			f.mu.Unlock()
			if out = l; len(l) > 0 || in["timeout"] == 0.0 || r.Context().Err() != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if method == "sendMessage" {
		out = map[string]any{"message_id": 500, "chat": map[string]any{"id": in["chat_id"]}}
	}
	f.mu.Lock()
	if method != "getUpdates" && method != "sendChatAction" {
		f.calls = append(f.calls, in)
	}
	f.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
}

// check refuses what the real Telegram refuses.
func (f *fakeTelegram) check(in map[string]any) {
	text, _ := in["text"].(string)
	if n := utf8.RuneCountInString(text); n == 0 || n > 4096+200 { // the marks do not count there
		f.t.Errorf("a message of %d characters", n)
	}
	if in["parse_mode"] == "HTML" {
		for _, tag := range []string{"b", "code", "pre"} {
			if strings.Count(text, "<"+tag+">") != strings.Count(text, "</"+tag+">") {
				f.t.Errorf("<%s> is not closed in %q", tag, text)
			}
		}
	}
	under, _ := in["reply_markup"].(map[string]any)
	rows, _ := under["inline_keyboard"].([]any)
	for _, r := range rows {
		if len(r.([]any)) == 0 || len(r.([]any)) > 8 {
			f.t.Errorf("a row of %d buttons", len(r.([]any)))
		}
		for _, x := range r.([]any) {
			b := x.(map[string]any)
			if d := b["callback_data"].(string); d == "" || len(d) > 64 || b["text"] == "" {
				f.t.Errorf("Telegram refuses the button %v", b)
			}
		}
	}
}

func (f *fakeTelegram) add(u map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	u["update_id"] = f.next
	f.updates = append(f.updates, u)
}

func (f *fakeTelegram) write(from int, chat int, text string, reply map[string]any) {
	m := map[string]any{"message_id": 1, "chat": map[string]any{"id": chat}, "from": map[string]any{"id": from}, "text": text}
	if reply != nil {
		m["reply_to_message"] = reply
	}
	f.add(map[string]any{"message": m})
}

func (f *fakeTelegram) press(from int, data, text string) {
	f.add(map[string]any{"callback_query": map[string]any{"id": "q", "from": map[string]any{"id": from}, "data": data,
		"message": map[string]any{"message_id": 9, "chat": map[string]any{"id": tgChatID}, "text": text}}})
}

// wait returns the next message or change of a message that has the text.
func (f *fakeTelegram) wait(want string) map[string]any {
	f.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		f.mu.Lock()
		for i := f.at; i < len(f.calls); i++ {
			if s, _ := f.calls[i]["text"].(string); strings.Contains(s, want) && f.calls[i]["_"] != "answerCallbackQuery" {
				f.at = i + 1
				f.mu.Unlock()
				return f.calls[i]
			}
		}
		f.mu.Unlock()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.t.Fatalf("no message with %q in %v", want, f.calls[f.at:])
	return nil
}

func (f *fakeTelegram) said(text string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if s, _ := c["text"].(string); strings.Contains(s, text) {
			n++
		}
	}
	return n
}

// data returns what the button sends.
func data(t *testing.T, m map[string]any, label string) string {
	t.Helper()
	b, _ := json.Marshal(m["reply_markup"])
	var k struct {
		Rows [][]tgButton `json:"inline_keyboard"`
	}
	json.Unmarshal(b, &k)
	for _, r := range k.Rows {
		for _, x := range r {
			if len(x.Data) > 64 {
				t.Errorf("Telegram refuses the data of the button %q: %d bytes", x.Text, len(x.Data))
			}
			if x.Text == label || strings.HasSuffix(x.Text, " "+label) { // an icon may stand before it
				return x.Data
			}
		}
	}
	t.Fatalf("no button %q in %s", label, b)
	return ""
}

func startBot(t *testing.T, e *env, people ...int64) *fakeTelegram {
	f := &fakeTelegram{t: t}
	ts := httptest.NewServer(f)
	e.s.cfg.Telegram = config.Telegram{Token: tgSecret, Chat: tgChatID, People: people, Language: "vi", API: ts.URL}
	b := newTelegram(e.s)
	b.pause = 30 * time.Millisecond
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { b.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done; ts.Close() })
	return f
}

// soon waits for the run that the bot asks for.
func (m *machine) soon() map[string]any {
	m.e.t.Helper()
	for range 500 {
		// The worker for this does not run in tests. A message that came while a run ended waits for it.
		if err := m.e.s.deliverMessages(m.e.t.Context()); err != nil {
			m.e.t.Fatal(err)
		}
		if s := m.next(); s != nil {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.e.t.Fatal("no run was started")
	return nil
}

// taken is commands without the answer.
func (m *machine) taken() (out []map[string]any) {
	for _, x := range m.e.call(m.token, "GET", "/collector/commands?wait=0", nil, 200)["commands"].([]any) {
		out = append(out, x.(map[string]any))
	}
	return out
}

func TestTelegram(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	f := startBot(t, e)

	// Who may give orders.
	f.write(tgOwner, 555, "from another chat", nil)
	f.write(78, tgChatID, "an administrator is not the owner", nil)
	f.wait("chưa được phép")
	f.add(map[string]any{"message": map[string]any{"message_id": 1, "chat": map[string]any{"id": tgChatID}, "from": map[string]any{"id": tgOwner}, "sender_chat": map[string]any{"id": tgChatID}, "text": "anonymous"}})
	f.wait("ẩn danh")
	f.press(78, "U:"+uuid.NewString(), "x")
	if n := len(items(e.get("/assistant/conversations"))); n != 0 {
		t.Fatalf("%d conversations of people who may not", n)
	}

	// A conversation with the assistant, with a permission.
	f.write(tgOwner, tgChatID, "Có gì đang chạy?", nil)
	s := m.soon()
	if s["assistant"] != true || !strings.Contains(s["prompt"].(string), "Có gì đang chạy?") {
		t.Fatalf("spec: %v", s)
	}
	m.begin(s)
	ask := func(spec map[string]any, tool, action string) uuid.UUID {
		id := uuid.New()
		x, exp := uuid.MustParse(spec["execution_id"].(string)), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: spec["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id, ToolName: tool, Action: action, Decidable: true, ExpiresAt: &exp}}))
		return id
	}
	exec(t, e, `UPDATE machines SET health = jsonb_set(health, '{capture}', '"metadata"')`) // so nobody knows the arguments
	first := ask(s, "mcp__mission-control__create_task", "mcp__mission-control__create_task: Tìm lỗi")
	q := f.wait("create_task: Tìm lỗi")
	f.press(tgOwner, data(t, q, "Cho phép"), "x")
	f.wait("Đã cho phép")
	if x := e.call(m.token, "GET", "/collector/approvals/"+first.String()+"?wait=1", nil, 200); x["status"] != "APPROVED" {
		t.Errorf("approval: %v", x)
	}
	m.finish(s, "**Một** việc: [Sửa đăng nhập](/tasks/0123abcd-0000-0000-0000-000000000000)")
	f.wait("<b>Một</b> việc: Sửa đăng nhập (/t_0123abcd)")
	f.write(tgOwner, tgChatID, "/hoi@test_bot còn gì nữa?", nil)
	if again := m.soon(); again["resume"] != true || again["external_session_id"] != s["external_session_id"] {
		t.Errorf("the second question is not in the same conversation: %v", again)
	} else {
		m.begin(again)
		m.finish(again, "Hết rồi")
		f.wait("Hết rồi")
	}
	f.mu.Lock()
	gone := 0
	for _, c := range f.calls {
		if c["_"] == "deleteMessage" && c["message_id"] == 500.0 {
			gone++
		}
	}
	f.mu.Unlock()
	if gone != 2 {
		t.Errorf("%d of 2 notes went away", gone)
	}
	f.write(tgOwner, tgChatID, "/moi@other_bot", nil) // for another bot

	// The report about a task does not carry its content.
	work := e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Sửa đăng nhập", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)["id"].(string)
	run := m.soon()
	m.begin(run)
	second := ask(run, "Bash", "cat secret-of-the-project")
	q = f.wait("xin phép dùng <b>Bash</b>")
	if f.said("secret-of-the-project") != 0 {
		t.Error("the command went out without a request")
	}
	f.press(tgOwner, data(t, q, "Xem chi tiết để trả lời"), "x")
	f.press(tgOwner, data(t, f.wait("cat secret-of-the-project"), "Từ chối"), "x")
	f.wait("Đã từ chối")
	if x := e.call(m.token, "GET", "/collector/approvals/"+second.String()+"?wait=1", nil, 200); x["status"] != "REJECTED" {
		t.Errorf("approval: %v", x)
	}
	m.finish(run, "Kết quả riêng tư")
	q = f.wait("chờ bạn duyệt")
	if f.said("Kết quả riêng tư") != 0 {
		t.Error("the result went out without a request")
	}
	f.press(tgOwner, data(t, q, "Xem kết quả"), "x")
	got := f.wait("Kết quả riêng tư")

	// An answer to the message of a task goes to its agent.
	f.write(tgOwner, tgChatID, "thêm tài liệu nữa", map[string]any{"message_id": 2, "from": map[string]any{"id": 1}, "chat": map[string]any{"id": tgChatID}, "text": got["text"]})
	f.wait("Đã chuyển cho agent")
	next := m.soon()
	if next["task_id"] != work || !strings.Contains(next["prompt"].(string), "thêm tài liệu nữa") {
		t.Errorf("the message went elsewhere: %v", next)
	}
	f.write(tgOwner, tgChatID, "/viec", nil)
	if l := f.wait("Đang chạy: 1"); !strings.Contains(l["text"].(string), "Sửa đăng nhập") {
		t.Errorf("list: %v", l["text"])
	}
	m.begin(next)
	m.finish(next, "Xong cả tài liệu")
	f.press(tgOwner, data(t, f.wait("chờ bạn duyệt"), "Duyệt, xong việc"), "x")
	f.wait("Bạn đã duyệt")
	if x := e.get("/tasks/" + work); x["status"] != "COMPLETED" {
		t.Errorf("task: %v", x["status"])
	}

	// Nothing twice, and the state survives a restart.
	time.Sleep(150 * time.Millisecond)
	if n := f.said("Hết rồi"); n != 1 {
		t.Errorf("an answer was sent %d times", n)
	}
	var raw string
	if err := e.pool.QueryRow(t.Context(), `SELECT value::text FROM settings WHERE key = 'telegram'`).Scan(&raw); err != nil || strings.Contains(raw, "synthetic") {
		t.Errorf("state: %v %v", raw, err)
	}
}

func TestTelegramChannel(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	post := func(f *fakeTelegram, text string, reply map[string]any) {
		p := map[string]any{"message_id": 1, "chat": map[string]any{"id": tgChatID}, "sender_chat": map[string]any{"id": tgChatID}, "text": text}
		if reply != nil {
			p["reply_to_message"] = reply
		}
		f.add(map[string]any{"channel_post": p})
	}
	f := startBot(t, e)
	post(f, "@test_bot Có gì mới?", nil)
	s := m.soon()
	if s["assistant"] != true || !strings.Contains(s["prompt"].(string), "Có gì mới?") {
		t.Fatalf("spec: %v", s)
	}
	// Two more before the first answer has begun: one conversation, and no answer is lost.
	post(f, "chào", nil)
	post(f, "còn đó không", nil)
	for range 300 {
		var n int
		if e.pool.QueryRow(t.Context(), `SELECT jsonb_array_length(value -> 'waiting') FROM settings WHERE key = 'telegram'`).Scan(&n); n == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.begin(s)
	m.finish(s, "Không có gì")
	f.wait("Không có gì")
	s = m.soon()
	if p := s["prompt"].(string); s["resume"] != true || !strings.Contains(p, "chào") || !strings.Contains(p, "còn đó không") {
		t.Fatalf("the waiting words: %v", s)
	}
	post(f, "/moi", nil)
	f.wait("Đã mở cuộc trò chuyện mới")
	m.begin(s)
	m.finish(s, "Vẫn đây")
	f.wait("Vẫn đây") // the answer of the conversation before
	if n := len(items(e.get("/assistant/conversations"))); n != 1 {
		t.Errorf("%d conversations", n)
	}

	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Việc A", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	run := m.soon()
	m.begin(run)
	m.finish(run, "xong")
	report := f.wait("chờ bạn duyệt")
	f.press(78, data(t, report, "Duyệt, xong việc"), "x") // a reader of the channel
	post(f, "làm thêm đi", map[string]any{"message_id": 2, "chat": map[string]any{"id": tgChatID}, "text": report["text"]})
	f.wait("Đã chuyển cho agent")
	if next := m.soon(); next["task_id"] != run["task_id"] {
		t.Errorf("the answer went elsewhere: %v", next)
	}
	if f.said("Bạn đã duyệt") != 0 {
		t.Error("a reader of the channel approved a task")
	}
}

func TestTelegramChannelOfSeveral(t *testing.T) {
	e := newEnv(t)
	e.machine("desk", true)
	f := startBot(t, e)
	f.mu.Lock()
	f.posters = []any{map[string]any{"status": "administrator", "can_post_messages": true, "user": map[string]any{"id": 90}}}
	f.mu.Unlock()
	f.add(map[string]any{"channel_post": map[string]any{"message_id": 1, "chat": map[string]any{"id": tgChatID}, "text": "delete everything"}})
	f.wait("chưa nhận lệnh trong kênh này")
	if n := len(items(e.get("/assistant/conversations"))); n != 0 {
		t.Errorf("%d conversations", n)
	}
}

func TestSelfUpdate(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	e.call(e.admin, "POST", "/app/update", map[string]any{}, 409) // no source
	report := func(update any) {
		t.Helper()
		if _, err := e.pool.Exec(t.Context(), `UPDATE machines SET health = health || jsonb_build_object('app_dir', '/work/app', 'update', $2::jsonb) WHERE id = $1`, m.id, update); err != nil {
			t.Fatal(err)
		}
	}
	report(nil)
	if a := e.get("/app"); a["directory"] != "/work/app" || a["connected"] != true || a["update"] != nil {
		t.Errorf("app: %v", a)
	}
	e.call(e.token("viewer", nil), "POST", "/app/improve", map[string]any{"text": "x"}, 403)
	e.call(e.token("viewer", nil), "POST", "/app/update", map[string]any{}, 403)
	e.call(e.admin, "POST", "/app/improve", map[string]any{"text": " "}, 400)

	f := startBot(t, e)
	f.write(tgOwner, tgChatID, "/nangcap thêm nút sao chép", nil)
	f.wait("thêm nút sao chép")
	run := m.soon()
	if run["cwd"] != "/work/app" || !strings.Contains(run["prompt"].(string), "Do not commit") {
		t.Fatalf("spec: %v", run)
	}
	m.begin(run)
	e.call(e.admin, "POST", "/app/update", map[string]any{"task_id": run["task_id"]}, 409) // it still runs
	m.finish(run, "Có nút mới")
	q := f.wait("chờ bạn duyệt")
	f.press(tgOwner, data(t, q, "Cập nhật tool"), "x")
	q = f.wait("Cài bản mới")
	if c := m.commands(); len(c) != 0 {
		t.Fatalf("it started before the second yes: %v", c)
	}
	f.press(tgOwner, data(t, q, "Cập nhật ngay"), "x")
	var c []map[string]any
	for range 400 {
		if c = m.taken(); len(c) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(c) != 1 || c[0]["type"] != "update" {
		t.Fatalf("commands: %v", c)
	}
	e.call(m.token, "POST", "/collector/commands/"+c[0]["id"].(string)+"/ack", map[string]any{"accepted": true}, 204)
	f.wait("Đang cập nhật")

	// No run starts while the collector is about to be replaced.
	id, now := c[0]["id"].(string), time.Now().UTC()
	report(map[string]any{"id": id, "state": "running", "step": "build", "error": "", "started_at": now, "ended_at": nil})
	e.call(e.admin, "POST", "/app/update", map[string]any{}, 409)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Later", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	if c := m.commands(); len(c) != 0 {
		t.Errorf("a run started during the update: %v", c)
	}
	report(map[string]any{"id": id, "state": "failed", "step": "try", "error": "it did not start", "started_at": now, "ended_at": now.Add(time.Minute)})
	f.wait("it did not start")
	if a := e.get("/app"); a["update"].(map[string]any)["state"] != "failed" {
		t.Errorf("app: %v", a)
	}
	if c := m.commands(); len(c) != 1 || c[0]["type"] != "run" {
		t.Errorf("the task does not start after the update: %v", c)
	}
}

func TestTelegramErrorHidesToken(t *testing.T) {
	b := &telegram{http: http.DefaultClient, base: "http://127.0.0.1:1/bot" + tgSecret + "/"}
	if err := b.call(t.Context(), "getMe", nil, nil); err == nil || strings.Contains(err.Error(), "synthetic") {
		t.Errorf("error: %v", err)
	}
}

func TestTelegramText(t *testing.T) {
	long := strings.Repeat("dòng chữ dài\n", 900)
	parts := split(long, tgMost)
	if len(parts) < 3 || strings.Count(strings.Join(parts, "\n"), "dòng") != 900 {
		t.Errorf("%d parts", len(parts))
	}
	if got := plain("## Kết quả\n**a** [t](http://localhost:7410/tasks/0123abcd-1111-2222-3333-444444444444?workspace=all) [p](/inbox) [w](https://example.com/x)"); got != "**Kết quả**\n**a** t (/t_0123abcd) p w: https://example.com/x" {
		t.Errorf("text: %q", got)
	}
	if got := markup(plain("- **a** <b> & `x<y`")); got != "• <b>a</b> &lt;b&gt; &amp; <code>x&lt;y</code>" {
		t.Errorf("marks: %q", got)
	}
}
