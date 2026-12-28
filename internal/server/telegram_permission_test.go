package server

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
)

// modes gives the fake provider these modes, and lets it take one during a run.
func (e *env) modes(list string) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(jsonb_set(descriptor, '{execution_modes}', $1::jsonb), '{capabilities,live_permission_mode}', '{"level":"full"}')`, list); err != nil {
		e.t.Fatal(err)
	}
}

const threeModes = `[{"id":"ask","name":"Ask","description":"Asks first"},{"id":"edits","name":"Accept edits","description":"Edits"},{"id":"free","name":"Automatic","description":"Never asks"}]`

func TestTelegramPermissions(t *testing.T) {
	t.Parallel()
	const stranger = 666
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	id := e.task(m, "Sửa lỗi", true)
	run := m.soon()
	m.begin(run)
	exec, ext := uuid.MustParse(run["execution_id"].(string)), run["external_session_id"].(string)
	changes := func() (n int) {
		t.Helper()
		if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM permission_changes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	open := func() map[string]any {
		t.Helper()
		f.write(tgOwner, tgOwner, "/t_"+id[:8], nil)
		return f.waitIn(tgOwner, "Sửa lỗi")
	}
	report := func(status, to, failure string, withdrawn int) {
		t.Helper()
		var change uuid.UUID
		for _, c := range m.commands() {
			if c["type"] == "permission_mode" {
				change = uuid.MustParse(c["id"].(string))
			}
		}
		if change == uuid.Nil {
			t.Fatal("no command for the machine")
		}
		m.send(m.event(ev{typ: event.PermissionChanged, session: ext, exec: &exec, at: time.Now(), basis: event.Measured,
			payload: event.Permission{ChangeID: change, To: to, Status: status, Error: failure, Withdrawn: withdrawn}}))
	}

	// One mode only: there is nothing to choose.
	if q := open(); has(q, "Đổi quyền") {
		t.Errorf("a button for one mode: %v", q["reply_markup"])
	}
	e.modes(threeModes)

	q := f.tap(open(), "Đổi quyền", "Quyền của task")
	if s := q["text"].(string); !strings.Contains(s, "hiệu lực ngay") || !strings.Contains(s, "Asks first") || !strings.Contains(s, "Never asks") {
		t.Errorf("the screen: %s", s)
	}
	q = f.tap(q, "Tự động", "Đổi quyền sang <b>Tự động</b>?")
	if s := q["text"].(string); !strings.Contains(s, "không phải chế độ cẩn thận nhất") || changes() != 0 {
		t.Errorf("before the second yes: %d changes, %s", changes(), s)
	}
	yes := data(t, q, "Đồng ý dùng")
	f.pressIn(tgOwner, stranger, yes)
	q = f.tap(q, "Đồng ý dùng", "chưa xác nhận")
	if strings.Contains(q["text"].(string), "Đã đổi quyền") || !has(q, "Xem kết quả đổi quyền") || changes() != 1 {
		t.Errorf("sent: %v", q)
	}
	var by, via string
	if err := e.pool.QueryRow(t.Context(), `SELECT requested_by, via FROM permission_changes`).Scan(&by, &via); err != nil || by != "Telegram 77" || via != "telegram" {
		t.Errorf("asked by %q via %q: %v", by, via, err)
	}
	f.pressIn(tgOwner, tgOwner, yes) // twice
	f.waitIn(tgOwner, "không còn dùng nữa")
	q = f.tap(open(), "Đổi quyền", "Chưa chọn thêm được")
	if has(q, "Tự sửa tệp") || changes() != 1 {
		t.Errorf("a second change while one waits: %v", q["reply_markup"])
	}
	q = f.tap(q, "Xem kết quả đổi quyền", "chưa xác nhận")

	// The same message tells the result by itself.
	report(event.PermissionApplied, "free", "", 2)
	q = f.waitIn(tgOwner, "Đã đổi quyền sang <b>Tự động</b>")
	if q["_"] != "editMessageText" || q["message_id"] != 9.0 || !strings.Contains(q["text"].(string), "thu lại 2") || has(q, "Xem kết quả đổi quyền") {
		t.Errorf("applied: %v", q)
	}

	// Back to the most careful one needs no second yes. It fails.
	q = f.tap(f.tap(q, "Đổi quyền", "Đang dùng: <b>Tự động</b>"), "Hỏi từng việc", "chưa xác nhận")
	report(event.PermissionFailed, "ask", "the agent said no", 0)
	q = f.waitIn(tgOwner, "bị lỗi")
	if s := q["text"].(string); !strings.Contains(s, "the agent said no") || strings.Contains(s, "Đã đổi quyền") {
		t.Errorf("failed: %s", s)
	}

	// Old buttons: the mode is gone, or the run has ended since.
	old := data(t, f.tap(q, "Đổi quyền", "Quyền của task"), "Tự sửa tệp")
	e.modes(`[{"id":"ask","name":"Ask"},{"id":"free","name":"Automatic"}]`)
	f.pressIn(tgOwner, tgOwner, old)
	f.waitIn(tgOwner, "không còn chọn được")
	e.modes(threeModes)
	q = f.tap(open(), "Đổi quyền", "Quyền của task")
	old = data(t, q, "Hỏi từng việc")
	m.finish(run, "Xong")
	f.pressIn(tgOwner, tgOwner, old)
	q = f.waitIn(tgOwner, "đã thay đổi từ lúc bạn xem")
	if s := q["text"].(string); !strings.Contains(s, "từ lượt chạy sau") || changes() != 2 {
		t.Errorf("after the run: %d changes, %s", changes(), s)
	}
	if !strings.Contains(q["text"].(string), "không có agent nào đang chạy") {
		t.Errorf("the reason: %v", q["text"])
	}
	q = f.tap(q, "Hỏi từng việc", "sẽ dùng từ lượt chạy sau")
	if strings.Contains(q["text"].(string), "Đã đổi quyền") || changes() != 3 {
		t.Errorf("next run: %d changes, %v", changes(), q["text"])
	}
}

func TestTelegramWithdrawnApproval(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	f := private(t, e)
	e.task(m, "Triển khai", true)
	run := m.soon()
	m.begin(run)
	exec, ext, id, exp := uuid.MustParse(run["execution_id"].(string)), run["external_session_id"].(string), uuid.New(), time.Now().Add(time.Minute)
	m.send(m.event(ev{typ: event.ApprovalRequested, session: ext, exec: &exec, at: time.Now(), payload: event.ApprovalRequest{ApprovalID: id, ToolName: "Bash", Action: "make deploy", Decidable: true, ExpiresAt: &exp}}))
	f.waitIn(tgOwner, "xin phép dùng")
	f.write(tgOwner, tgOwner, "/inbox", nil)
	q := f.tap(f.waitIn(tgOwner, "Đang chờ bạn: 1"), "1 🔐", "make deploy")
	yes := data(t, q, "Cho phép")
	m.send(m.event(ev{typ: event.ApprovalResolved, session: ext, exec: &exec, at: time.Now(), basis: event.Measured, payload: event.ApprovalResolution{ApprovalID: id, Status: event.ApprovalWithdrawn}}))
	const gone = "đã được thu lại vì quyền của task đã đổi"
	f.pressIn(tgOwner, tgOwner, yes)
	q = f.waitIn(tgOwner, gone)
	if strings.Contains(q["text"].(string), "Đã cho phép") || has(q, "Cho phép") {
		t.Errorf("the old button: %v", q)
	}
	f.pressIn(tgOwner, tgOwner, "d:"+id.String())
	if q = f.waitIn(tgOwner, gone); has(q, "Cho phép") || !strings.Contains(q["text"].(string), "hỏi lại nếu cần") {
		t.Errorf("the request: %v", q)
	}
}

func TestTelegramPermissionReasons(t *testing.T) {
	b := &telegram{vi: true}
	for reason, want := range map[string]string{
		"": "từ lượt chạy sau",
		"Codex cannot change the permission mode while it works, so a change counts from the next run.": "Codex không đổi được quyền khi đang chạy",
		"The run is being stopped, so a change counts from the next run.":                               "đang được dừng",
		"Something new.": "từ lượt chạy sau. Something new.",
	} {
		if s := b.later(reason); !strings.Contains(s, want) {
			t.Errorf("%q: %q", reason, s)
		}
	}
}

// The warning is about the provider whose modes are shown: that of the run that works, also when
// another one is chosen for the next run.
func TestTelegramAsksOfTheActiveRun(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	m.withModes("full")
	id := m.modeTask(true, nil)
	m.begin(m.next())
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO machine_providers SELECT (jsonb_populate_record(p, '{"provider": "silent"}')).* FROM machine_providers p WHERE provider = 'fake'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE machine_providers SET descriptor = jsonb_set(descriptor, '{capabilities,approval_handling}', '{"level":"unsupported"}') WHERE provider = 'silent'`); err != nil {
		t.Fatal(err)
	}
	b := &telegram{s: e.s}
	check := func(when string, want bool) {
		t.Helper()
		if x, err := b.asks(t.Context(), uuid.MustParse(id)); err != nil || x.Approvals != want {
			t.Errorf("%s: %v, %v", when, x, err)
		}
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE tasks SET exec_config = exec_config || '{"provider": "silent"}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	check("while the first provider works", true)
	if _, err := e.pool.Exec(t.Context(), `UPDATE executions SET status = 'SUCCEEDED', ended_at = now() WHERE task_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	check("without a run", false)
}
