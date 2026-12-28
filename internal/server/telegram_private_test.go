package server

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

// pressIn presses a button in a chat of its own choice.
func (f *fakeTelegram) pressIn(chat, from int, data string) {
	f.add(map[string]any{"callback_query": map[string]any{"id": "q", "from": map[string]any{"id": from}, "data": data,
		"message": map[string]any{"message_id": 9, "chat": map[string]any{"id": chat}, "text": "x"}}})
}

// waitIn is wait, and the message has to be in this chat.
func (f *fakeTelegram) waitIn(chat int, want string) map[string]any {
	f.t.Helper()
	m := f.wait(want)
	if m["chat_id"] != float64(chat) {
		f.t.Fatalf("%q went to the chat %v, not to %d", want, m["chat_id"], chat)
	}
	return m
}

func (f *fakeTelegram) sentTo(chat int) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c["_"] == "sendMessage" && c["chat_id"] == float64(chat) {
			n++
		}
	}
	return n
}

func TestTelegramPrivateChat(t *testing.T) {
	const stranger = 666
	e := newEnv(t)
	m := e.machine("desk", true)
	f := startBot(t, e)
	ask := func(run map[string]any, action string) uuid.UUID {
		id := uuid.New()
		x, exp := uuid.MustParse(run["execution_id"].(string)), time.Now().Add(time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: run["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id, ToolName: "Bash", Action: action, Decidable: true, ExpiresAt: &exp}}))
		return id
	}

	// A question that is still open in the channel when the bot moves.
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Việc A", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	run := m.soon()
	m.begin(run)
	approval := ask(run, "make deploy")
	old := f.waitIn(tgChatID, "xin phép dùng <b>Bash</b>")

	// A stranger is refused once, and cannot forge the button that moves the bot.
	f.write(stranger, stranger, "/start", nil)
	f.waitIn(stranger, "chưa được phép")
	f.write(stranger, stranger, "delete everything", nil)
	f.pressIn(stranger, stranger, tgMove)
	f.pressIn(stranger, stranger, "y:"+approval.String())
	f.pressIn(tgChatID, tgOwner, tgMove) // not a private chat

	// Writing alone moves nothing; the button does.
	f.write(tgOwner, tgOwner, "/start", nil)
	q := f.waitIn(tgOwner, "Chuyển hẳn sang chat riêng này?")
	if n := f.sentTo(stranger); n != 1 {
		t.Errorf("the stranger got %d messages", n)
	}
	if f.said("Tôi đã chuyển sang chat khác") != 0 {
		t.Fatal("the bot moved without the yes of the owner")
	}
	// The open question is asked by another goroutine, which can be faster than the two
	// notices of the move. So each of the three is looked for from before the press.
	f.mu.Lock()
	before := f.at
	f.mu.Unlock()
	rewind := func() {
		f.mu.Lock()
		f.at = before
		f.mu.Unlock()
	}
	f.pressIn(tgOwner, tgOwner, data(t, q, "Dùng chat riêng này"))
	f.waitIn(tgChatID, "Tôi đã chuyển sang chat khác")
	rewind()
	f.waitIn(tgOwner, "Từ giờ tôi làm việc ở chat này")
	rewind()
	inChannel := f.sentTo(tgChatID)

	// The open question comes again. The old buttons and the channel are dead.
	q = f.waitIn(tgOwner, "xin phép dùng <b>Bash</b>")
	f.pressIn(tgChatID, tgOwner, data(t, old, "Xem chi tiết để trả lời"))
	f.add(map[string]any{"channel_post": map[string]any{"message_id": 1, "chat": map[string]any{"id": tgChatID}, "text": "/viec"}})
	f.write(stranger, stranger, "again", nil)
	f.pressIn(tgOwner, tgOwner, data(t, q, "Xem chi tiết để trả lời"))
	f.pressIn(tgOwner, tgOwner, data(t, f.waitIn(tgOwner, "make deploy"), "Cho phép"))
	f.waitIn(tgOwner, "Đã cho phép")
	if x := e.call(m.token, "GET", "/collector/approvals/"+approval.String()+"?wait=1", nil, 200); x["status"] != "APPROVED" {
		t.Errorf("approval: %v", x)
	}

	// Report, result, command and a reply to the agent.
	m.finish(run, "Kết quả A")
	q = f.waitIn(tgOwner, "chờ bạn duyệt")
	f.pressIn(tgOwner, tgOwner, data(t, q, "Xem kết quả"))
	got := f.waitIn(tgOwner, "Kết quả A")
	f.write(tgOwner, tgOwner, "/viec", nil)
	f.waitIn(tgOwner, "Đang chờ bạn")
	f.write(tgOwner, tgOwner, "làm thêm đi", map[string]any{"message_id": 2, "from": map[string]any{"id": 1}, "chat": map[string]any{"id": tgOwner}, "text": got["text"]})
	f.waitIn(tgOwner, "Đã chuyển cho agent")
	next := m.soon()
	if next["task_id"] != run["task_id"] {
		t.Errorf("the reply went elsewhere: %v", next)
	}
	m.begin(next)
	m.finish(next, "Xong")
	f.waitIn(tgOwner, "chờ bạn duyệt")

	// The assistant, with plain text.
	f.write(tgOwner, tgOwner, "Có gì mới?", nil)
	s := m.soon()
	if s["assistant"] != true || !strings.Contains(s["prompt"].(string), "Có gì mới?") {
		t.Fatalf("spec: %v", s)
	}
	m.begin(s)
	m.finish(s, "Không có gì mới")
	f.waitIn(tgOwner, "Không có gì mới")

	if n := f.sentTo(tgChatID); n != inChannel {
		t.Errorf("%d messages went to the channel after the move", n-inChannel)
	}
	if n := f.sentTo(stranger); n != 1 {
		t.Errorf("the stranger got %d messages", n)
	}
	if n := len(items(e.get("/assistant/conversations"))); n != 1 {
		t.Errorf("%d conversations", n)
	}

	// Back to the channel. The private conversation does not go on there.
	f.write(tgOwner, tgOwner, "/kenh", nil)
	f.waitIn(tgChatID, "Từ giờ tôi làm việc ở chat này")
	var talk *string
	if err := e.pool.QueryRow(t.Context(), `SELECT value ->> 'talk' FROM settings WHERE key = 'telegram'`).Scan(&talk); err != nil || talk != nil {
		t.Errorf("talk: %v %v", talk, err)
	}
}

func TestTelegramPrivateChatAfterRestart(t *testing.T) {
	for name, c := range map[string]struct {
		state  string
		people []int64
		home   int
	}{
		"stays":                    {`{"home": 77, "config": -100200300}`, nil, tgOwner},
		"another configured chat":  {`{"home": 77, "config": -5}`, nil, tgChatID},
		"the person was taken out": {`{"home": 77, "config": -100200300}`, []int64{78}, tgChatID},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			if _, err := e.pool.Exec(t.Context(), `INSERT INTO settings (key, value) VALUES ('telegram', $1::jsonb)`, c.state); err != nil {
				t.Fatal(err)
			}
			from := tgOwner
			if c.people != nil {
				from = int(c.people[0])
			}
			f := startBot(t, e, c.people...)
			f.write(from, c.home, "/help", nil)
			f.waitIn(c.home, "Tôi là trợ lý")
		})
	}
}
