package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

// The machines here are a few HTTP calls. Nothing can reach a real one.

// pressOn is pressIn with the message that has the button.
func (f *fakeTelegram) pressOn(chat, from, message int, data string) {
	f.add(map[string]any{"callback_query": map[string]any{"id": "q", "from": map[string]any{"id": from}, "data": data,
		"message": map[string]any{"message_id": message, "chat": map[string]any{"id": chat}, "text": "x"}}})
}

// handled waits until the bot has dealt with all that came in.
func (f *fakeTelegram) handled(b *telegram) {
	f.t.Helper()
	f.mu.Lock()
	want := int64(f.next + 1)
	f.mu.Unlock()
	for range 800 {
		if b.now().Offset >= want {
			b.draw.Lock() // the last one is still being handled
			b.draw.Unlock()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.t.Fatal("the bot did not take the updates")
}

func (e *env) runningBot() *telegram {
	e.t.Helper()
	for range 800 {
		if b := e.s.bot.Load(); b != nil {
			return b
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("no bot")
	return nil
}

func (e *env) powerCount() (n int) {
	e.t.Helper()
	if err := e.pool.QueryRow(e.t.Context(), `SELECT count(*) FROM power_requests`).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (m *machine) lastPower() *powerRequest {
	m.e.t.Helper()
	p, err := m.e.s.powerOf(m.e.t.Context(), m.id)
	if err != nil || len(p.Recent) == 0 {
		m.e.t.Fatalf("no request: %v", err)
	}
	return &p.Recent[0]
}

func words(t *testing.T, q map[string]any, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(q["text"].(string), w) {
			t.Errorf("no %q in %s", w, q["text"])
		}
	}
}

func TestTelegramPower(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.powerMachine("desk")
	f := private(t, e)
	b := e.runningBot()
	e.task(m, "Sửa *lỗi*", true)
	run := m.soon()
	m.begin(run)
	m.send(m.event(ev{typ: event.SessionStarted, session: "terminal", at: time.Now(), payload: event.Session{Cwd: "/work/other", Status: event.SessionActive}}))

	f.write(tgOwner, tgOwner, "/may", nil)
	q := f.waitIn(tgOwner, "đang kết nối")
	words(t, q, "<b>desk</b>", "Task đang chạy: 1", "Sửa ∗lỗi∗", "Phiên khác")
	for _, k := range []string{"Ngủ", "Khởi động lại", "Tắt máy"} {
		data(t, q, k)
	}

	// The question names what is hit, and its no does nothing.
	sleep := f.tap(q, "Ngủ", "Cho <b>desk</b> ngủ?")
	words(t, sleep, "1 task sẽ tạm dừng và có thể lỗi", "Không đánh thức được máy từ đây")
	q = f.tap(sleep, "Không", "Không làm gì cả")
	f.pressIn(tgOwner, tgOwner, data(t, sleep, "Có, cho máy ngủ"))
	f.waitIn(tgOwner, "không làm gì cả")
	words(t, f.tap(q, "Khởi động lại", "Khởi động lại <b>desk</b>?"), "có thể cần người đăng nhập và chạy collector")
	q = f.tap(q, "Tắt máy", "Tắt máy <b>desk</b>?")
	words(t, q, "1 task sẽ bị ngắt", "Sửa ∗lỗi∗", "Phiên khác đang làm việc trên máy cũng bị ngắt", "Không bật lại được máy từ đây", "Collector của máy sẽ mất kết nối", "bot cũng dừng theo", "sau 30 giây", "60 giây")
	if e.powerCount() != 0 {
		t.Fatal("a request before the yes")
	}

	// An old yes: Telegram kept the press while the server was away.
	yes := data(t, q, "Có, tắt máy")
	if err := b.change(t.Context(), func(x *tgState) { d := *x.Power; d.At = d.At.Add(-61 * time.Second); x.Power = &d }); err != nil {
		t.Fatal(err)
	}
	f.pressIn(tgOwner, tgOwner, yes)
	q = f.waitIn(tgOwner, "đã quá hạn")
	if e.powerCount() != 0 || has(q, "Có, tắt máy") {
		t.Fatalf("an old press: %v", q)
	}

	// The runs change between the question and the yes.
	ask := func() map[string]any {
		t.Helper()
		f.pressIn(tgOwner, tgOwner, "J:shutdown:"+m.id.String())
		return f.waitIn(tgOwner, "Tắt máy <b>desk</b>?")
	}
	q = ask()
	e.task(m, "Việc mới", true)
	m.begin(m.soon())
	q = f.tap(q, "Có, tắt máy", "đang chạy những task khác")
	words(t, q, "2 task sẽ bị ngắt", "Việc mới", "Tắt máy <b>desk</b>?")
	if e.powerCount() != 0 {
		t.Fatal("a request with other runs than the person saw")
	}

	// Yes, with the countdown in the same message. A second press leaves it as it is.
	yes = data(t, q, "Có, tắt máy")
	no := data(t, q, "Không")
	q = f.tap(q, "Có, tắt máy", "tắt trong vòng 30 giây")
	words(t, q, "Telegram 77 yêu cầu qua Telegram", "Task đang chạy trên máy: 2")
	if strings.Contains(q["text"].(string), "Không phải bạn") {
		t.Errorf("own request: %v", q["text"])
	}
	r := m.lastPower()
	if r.Via != "telegram" || r.RequestedBy != "Telegram 77" || r.Status != powerRequested || len(r.Tasks) != 2 {
		t.Errorf("request: %+v", r)
	}
	old := f.said("đã quá hạn")
	f.pressIn(tgOwner, tgOwner, yes)
	f.pressIn(tgOwner, tgOwner, no)
	f.handled(b)
	if e.powerCount() != 1 || f.said("đã quá hạn") != old {
		t.Errorf("a second press: %d requests", e.powerCount())
	}
	cancel := data(t, q, "Huỷ")
	q = f.tap(q, "Huỷ", "Đã huỷ, không có gì được thực hiện")
	if has(q, "X:") || m.lastPower().Status != powerCancelled {
		t.Errorf("cancelled: %v", q)
	}

	// Too late: it runs, then it is over.
	q = f.tap(ask(), "Có, tắt máy", "tắt trong vòng 30 giây")
	r = m.lastPower()
	id := r.ID.String()
	if l := m.commandsOf("power"); len(l) != 1 || l[0]["id"] != id {
		t.Fatalf("commands: %v", l)
	}
	m.ackPower(id, true, "", 204)
	q = f.waitIn(tgOwner, "Máy đã nhận lệnh")
	stop := data(t, q, "Huỷ")
	m.due(id, 0)
	m.beginPower(id, 200)
	q = f.waitIn(tgOwner, "Máy đang thực hiện")
	if has(q, "Huỷ") {
		t.Errorf("cancel while it runs: %v", q)
	}
	f.pressIn(tgOwner, tgOwner, stop)
	f.waitIn(tgOwner, "Đã quá muộn để huỷ")
	m.powerIs(id, powerRunning)
	m.powerResult(id, true, "", 204)
	q = f.waitIn(tgOwner, "Hệ điều hành đã nhận lệnh")
	words(t, q, "vẫn có thể chặn lại", "Không bật lại được máy")
	m.powerIs(id, powerDone)
	f.pressOn(tgOwner, tgOwner, 70, cancel) // of the one before, which nobody can cancel again
	if q = f.waitIn(tgOwner, "Đã huỷ, không có gì"); q["message_id"] != 70.0 {
		t.Errorf("another message: %v", q)
	}
	if n := f.said("Không phải bạn yêu cầu"); n != 0 {
		t.Errorf("own requests were announced %d times", n)
	}
}

func TestTelegramPowerNews(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.powerMachine("desk")
	// From before this start: one that nobody was told about, and one with a message.
	insert := func() (id uuid.UUID) {
		id = uuid.New()
		exec(t, e, fmt.Sprintf(`INSERT INTO power_requests (id, machine_id, action, status, requested_by, via, server_process, requested_at, execute_at, resolved_at) VALUES ('%s', '%s', 'sleep', 'EXPIRED', 'Old', 'web', '%s', now(), now(), now())`, id, m.id, uuid.New()))
		return id
	}
	insert()
	shown := insert()
	exec(t, e, fmt.Sprintf(`INSERT INTO settings (key, value) VALUES ('telegram', '{"home": 77, "config": -100200300, "power_notes": [{"id": "%s", "message": 321, "at": "%s", "status": "COUNTDOWN", "text": "x"}]}')`, shown, time.Now().UTC().Format(time.RFC3339)))
	f := startBot(t, e)
	b := e.runningBot()
	if q := f.waitIn(tgOwner, "Hết hạn, không có gì"); q["_"] != "editMessageText" || q["message_id"] != 321.0 {
		t.Errorf("the message from before: %v", q)
	}

	// From the web, while the bot is busy with something slow.
	b.draw.Lock()
	id := m.power("shutdown", nil, 202)["id"].(string)
	q := f.waitIn(tgOwner, "Không phải bạn yêu cầu? Bấm Huỷ ngay")
	b.draw.Unlock()
	words(t, q, "Tắt máy", "desk", "test admin yêu cầu qua API", "30 giây")
	if q["_"] != "sendMessage" {
		t.Errorf("not a new message: %v", q)
	}
	m.commandsOf("power")
	m.ackPower(id, false, "The time for this action was over, so nothing was done.", 204)
	if q = f.waitIn(tgOwner, "Đã quá thời gian của lệnh"); q["_"] != "editMessageText" || q["message_id"] != 500.0 || has(q, "Huỷ") {
		t.Errorf("outcome: %v", q)
	}

	// Cancelled from here.
	id = m.power("sleep", nil, 202)["id"].(string)
	q = f.waitIn(tgOwner, "ngủ trong vòng 30 giây")
	f.pressOn(tgOwner, tgOwner, 500, data(t, q, "Huỷ"))
	f.waitIn(tgOwner, "Đã huỷ")
	m.powerIs(id, powerCancelled)
	time.Sleep(200 * time.Millisecond) // some rounds of the loop
	if n := f.sentTo(tgOwner); n != 2 {
		t.Errorf("%d new messages for 2 requests", n)
	}
	if f.said("Old") != 1 { // only the change of the message that was there
		t.Error("something old was announced")
	}

	// An unknown outcome is put right by a late answer.
	id = m.countdown("sleep")
	m.due(id, 0)
	m.beginPower(id, 200)
	exec(t, e, `UPDATE power_requests SET begun_at = now() - interval '3 minutes' WHERE id = '`+id+`'`)
	e.settlePower()
	f.waitIn(tgOwner, "Chưa biết: máy không báo lại")
	m.powerResult(id, true, "", 204)
	f.waitIn(tgOwner, "Hệ điều hành đã nhận lệnh")
}

// What the linked chat may do, others may not: not in the group, and not from another chat.
func TestTelegramPowerIsForTheOwner(t *testing.T) {
	t.Parallel()
	const stranger = 666
	e := newEnv(t)
	m := e.powerMachine("desk")
	f := startBot(t, e)
	b := e.runningBot()
	f.write(78, tgChatID, "/may", nil)
	f.waitIn(tgChatID, "chưa được phép")
	f.write(tgOwner, tgChatID, "/may", nil)
	q := f.waitIn(tgChatID, "đang kết nối")
	open := data(t, q, "Tắt máy")
	f.pressIn(tgChatID, 78, open)
	f.pressIn(stranger, stranger, open)
	f.pressIn(tgOwner, tgOwner, open) // the owner, in a chat that is not linked
	f.handled(b)
	if n := f.said("Tắt máy <b>desk</b>?"); n != 0 || b.now().Power != nil {
		t.Fatalf("others opened the question %d times", n)
	}
	f.pressIn(tgChatID, tgOwner, open)
	q = f.waitIn(tgChatID, "Tắt máy <b>desk</b>?")
	yes := data(t, q, "Có, tắt máy")
	f.pressIn(tgChatID, 78, yes)
	f.pressIn(stranger, stranger, yes)
	f.pressIn(tgOwner, tgOwner, yes)
	f.handled(b)
	if e.powerCount() != 0 {
		t.Fatal("somebody else said yes")
	}
	f.pressIn(tgChatID, tgOwner, yes) // still good: the others did not use it up
	q = f.waitIn(tgChatID, "tắt trong vòng 30 giây")
	stop := data(t, q, "Huỷ")
	f.pressIn(tgChatID, 78, stop)
	f.pressIn(stranger, stranger, stop)
	f.handled(b)
	if r := m.lastPower(); r.Status != powerRequested {
		t.Errorf("somebody else cancelled: %+v", r)
	}
	f.pressIn(tgChatID, tgOwner, stop)
	f.waitIn(tgChatID, "Đã huỷ")
}

func TestTelegramPowerReasons(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.powerMachine("desk")
	f := private(t, e)
	open := func(want string) map[string]any {
		t.Helper()
		f.pressIn(tgOwner, tgOwner, "j:"+m.id.String())
		q := f.waitIn(tgOwner, want)
		if has(q, "J:") {
			t.Errorf("a button that does not work: %v", q["reply_markup"])
		}
		return q
	}
	f.pressIn(tgOwner, tgOwner, "J:sleep:"+m.id.String())
	yes := data(t, f.waitIn(tgOwner, "Cho <b>desk</b> ngủ?"), "Có, cho máy ngủ")
	m.withPower(map[string]any{"actions": []string{}, "reason": "disabled"})
	f.pressIn(tgOwner, tgOwner, yes) // good a moment ago
	f.waitIn(tgOwner, "⚠️ Chủ máy đã tắt các lệnh nguồn điện")
	open("cấu hình collector")
	m.withPower(map[string]any{"actions": []string{}, "reason": "unsupported"})
	open("chưa được hỗ trợ")
	m.withPower(nil)
	open("quá cũ")
	m.withPower(allPower)
	exec(t, e, `UPDATE machines SET last_seen_at = now() - interval '1 hour'`)
	open("Không đánh thức hay bật máy từ đây được")
	if e.powerCount() != 0 {
		t.Error("a request was made")
	}

	// Only what the machine can do, and a list if there are several.
	m.withPower(map[string]any{"actions": []string{"sleep"}, "reason": ""})
	e.powerMachine("laptop")
	f.write(tgOwner, tgOwner, "/may", nil)
	q := f.tap(f.waitIn(tgOwner, "Máy tính"), "desk", "<b>desk</b>")
	if data(t, q, "Ngủ"); has(q, "J:shutdown") || has(q, "J:restart") {
		t.Errorf("buttons: %v", q["reply_markup"])
	}
}

func TestTelegramPowerApproval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.powerMachine("desk")
	f := private(t, e)
	b := e.runningBot()
	e.task(m, "Sửa lỗi", true)
	run := m.soon()
	m.begin(run)
	f.write(tgOwner, tgOwner, "Tắt máy đi", nil)
	talk := m.soon()
	m.begin(talk)
	x := uuid.MustParse(talk["execution_id"].(string))
	gone := uuid.NewString()
	ask := func(input map[string]any) uuid.UUID {
		id, exp := uuid.New(), time.Now().Add(10*time.Minute)
		m.send(m.event(ev{typ: event.ApprovalRequested, session: talk["external_session_id"].(string), exec: &x, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id, ToolName: "mcp__mission-control__power_machine",
			Action: "mcp__mission-control__power_machine: raw", Input: input, Decidable: true, ExpiresAt: &exp}}))
		return id
	}
	args := func(runs ...any) map[string]any {
		return map[string]any{"machine_id": m.id.String(), "action": "shutdown", "execution_ids": append([]any{}, runs...)}
	}
	status := func(id uuid.UUID) (s string) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT status FROM approvals WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	id := ask(args(run["execution_id"], gone))
	q := f.waitIn(tgOwner, "Tôi cần bạn đồng ý")
	words(t, q, "Tắt máy", "<b>desk</b>", "Sửa lỗi", "Không rõ: lượt chạy "+gone[:8], "Tắt máy đi", "Không bật lại được máy từ đây")
	if s := q["text"].(string); strings.Contains(s, m.id.String()) || strings.Contains(s, "raw") || strings.Contains(s, "trợ lý không nêu") {
		t.Errorf("the request: %s", s)
	}

	// An old yes shows the question again.
	stamp := func(d time.Duration) string {
		return "y:" + id.String() + ":" + fmt.Sprint(time.Now().Add(d).Unix())
	}
	for _, old := range []string{stamp(-2 * time.Minute), "y:" + id.String(), stamp(time.Hour)} {
		f.pressIn(tgOwner, tgOwner, old)
		q = f.waitIn(tgOwner, "Tin này đã cũ")
	}
	if s := status(id); s != event.ApprovalPending {
		t.Fatalf("an old yes counted: %s", s)
	}
	f.pressIn(tgOwner, tgOwner, data(t, q, "Cho phép"))
	q = f.waitIn(tgOwner, "Đã cho phép")
	words(t, q, "Tắt máy", "desk")
	if s := status(id); s != event.ApprovalApproved || strings.Contains(q["text"].(string), "raw") {
		t.Errorf("yes: %s, %v", s, q["text"])
	}

	ask(args())
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "trợ lý không nêu", "Sửa lỗi")
	ask(map[string]any{"machine_id": gone, "action": "shutdown", "execution_ids": []any{}})
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "máy không rõ", "Nên từ chối")

	// The same tool name in a task is not ours, so it is shown as it is.
	other := tgApproval{Tool: "mcp__mission-control__power_machine", Action: "power_machine: raw", Input: args()}
	if s, err := b.wanted(t.Context(), other); err != nil || !strings.Contains(s, "raw") {
		t.Errorf("of a task: %q %v", s, err)
	}
}

func TestTelegramPowerWords(t *testing.T) {
	var tasks []string
	for i := range 13 {
		tasks = append(tasks, fmt.Sprintf("Task %d %s", i, strings.Repeat("dài ", 60)))
	}
	vi, en := &telegram{vi: true}, &telegram{}
	if s := vi.powerHit("shutdown", tasks, nil); !strings.Contains(s, "13 task sẽ bị ngắt") || !strings.Contains(s, "Task 9 ") || strings.Contains(s, "Task 10 ") || !strings.HasSuffix(s, "và 3 task khác") {
		t.Errorf("the list: %s", s)
	}
	if s := en.powerHit("sleep", tasks, nil); !strings.Contains(s, "pause and can fail: 13") || !strings.HasSuffix(s, "and 3 more") {
		t.Errorf("the list: %s", s)
	}
	for _, s := range []string{
		"Only a person switches a machine off or puts it to sleep. Use the app, the assistant, Telegram or an admin token.", "The machine is offline.", "This machine cannot do that.",
		"Its collector is too old for this. Update it first.", "The owner of this machine switched power actions off.", "Other tasks run on this machine now. Look again and confirm once more.",
		"Another power action is on its way for this machine.", "It is too late to cancel.", "This power action is over.", "An update is running already.", "The collector did not say why.",
		"macOS did not allow it. On that computer open System Settings > Privacy & Security > Automation and allow System Events for the program that started the collector.",
		"The computer did not answer the permission question in time. Answer it on that computer, then try again.", "The time for this action was over, so nothing was done.",
	} {
		if vi.powerError(s) == s || en.powerError(s) != s {
			t.Errorf("no translation of %q", s)
		}
	}
	if s := vi.powerError("The system refused the command: exit status 1"); s != "Hệ điều hành từ chối lệnh: exit status 1" {
		t.Error(s)
	}
	for _, status := range []string{powerRequested, powerCountdown, powerRunning, powerDone, powerFailed, powerUnknown, powerCancelled, powerExpired} {
		for _, action := range powerActions {
			x := tgPowerLook{Request: powerRequest{Action: action, Status: status, MachineName: "desk", Via: "web"}, Left: 12}
			text, keys := en.powerNote(x, true)
			if waits := status == powerRequested || status == powerCountdown; waits != strings.Contains(fmt.Sprint(keys), "X:") || waits != strings.Contains(text, "within 20 seconds") {
				t.Errorf("%s %s: %s %v", action, status, text, keys)
			}
		}
	}
}

func TestTelegramPowerYes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.powerMachine("desk")
	f := private(t, e)
	for action, w := range map[string][3]string{"sleep": {"Ngủ", "Có, cho máy ngủ", "ngủ trong vòng 30 giây"}, "restart": {"Khởi động lại", "Có, khởi động lại", "khởi động lại trong vòng 30 giây"}} {
		f.write(tgOwner, tgOwner, "/may", nil)
		q := f.tap(f.waitIn(tgOwner, "đang kết nối"), w[0], "<b>desk</b>")
		q = f.tap(q, w[1], w[2])
		if r := m.lastPower(); r.Action != action || r.Status != powerRequested || r.Via != viaTelegram {
			t.Errorf("%s: %+v", action, r)
		}
		f.tap(q, "Huỷ", "Đã huỷ")
	}
}

// A countdown does not wait until something slow is done.
func TestTelegramPowerCancelWhileBusy(t *testing.T) {
	t.Parallel()
	const stranger = 666
	e := newEnv(t)
	e.s.cfg.NoLogin = true
	m := e.powerMachine("desk")
	f := startBot(t, e)
	b := e.runningBot()
	start := func() (string, string) {
		t.Helper()
		id := m.power("shutdown", nil, 202)["id"].(string)
		return id, data(t, f.waitIn(tgChatID, "tắt trong vòng 30 giây"), "Huỷ")
	}
	cancelled := func(id string) {
		t.Helper()
		for began := time.Now(); m.lastPower().Status != powerCancelled; time.Sleep(10 * time.Millisecond) {
			if time.Since(began) > 1500*time.Millisecond {
				t.Fatal("the cancel button waited")
			}
		}
		m.powerIs(id, powerCancelled)
	}
	refused := func() (n int) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.calls {
			if s, _ := c["text"].(string); c["_"] == "answerCallbackQuery" && s != "" {
				n++
			}
		}
		return n
	}

	// The picture hangs, as the machine does not answer. What came before the button waits.
	id, stop := start()
	f.write(tgOwner, tgChatID, "/anh", nil)
	f.write(tgOwner, tgChatID, "/help", nil)
	f.pressOn(tgChatID, 78, 500, stop)
	f.pressOn(stranger, stranger, 500, stop)
	f.pressOn(tgOwner, tgOwner, 500, stop) // not the linked chat
	for began := time.Now(); refused() < 3; time.Sleep(10 * time.Millisecond) {
		if time.Since(began) > 3*time.Second {
			t.Fatalf("%d of 3 were refused", refused())
		}
	}
	m.powerIs(id, powerRequested)
	f.pressOn(tgChatID, tgOwner, 500, stop)
	cancelled(id)
	f.waitIn(tgChatID, "Đã huỷ")
	if f.said("Tôi là trợ lý") != 0 {
		t.Error("the picture did not hang, or the order changed")
	}
	m.photograph("overview", map[string]any{"accepted": false, "reason": "no browser"})
	f.waitIn(tgChatID, "Chưa chụp được ảnh")
	f.waitIn(tgChatID, "Tôi là trợ lý")
	f.handled(b)
	b.mu.Lock()
	left := len(b.early)
	b.mu.Unlock()
	if n := refused(); n != 3 || left != 0 || f.said("Tôi là trợ lý") != 1 {
		t.Errorf("done twice or left over: %d refusals, %d, %d", n, left, f.said("Tôi là trợ lý"))
	}
	audit := 0
	for _, s := range e.powerAudit() {
		if strings.Contains(s, "machine.power_cancel") {
			audit++
		}
	}
	if audit != 1 {
		t.Errorf("%d cancellations", audit)
	}

	// Something slow is being drawn.
	id, stop = start()
	b.draw.Lock()
	defer b.draw.Unlock()
	f.pressOn(tgChatID, tgOwner, 500, stop)
	cancelled(id)
}
