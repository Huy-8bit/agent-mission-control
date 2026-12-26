package server

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// source puts into the database what the collector reports about the source.
func (m *machine) source(id uuid.UUID, quiet time.Duration, update any) {
	m.e.t.Helper()
	s := map[string]any{"id": id, "commit": "0123456789abcdef", "subject": "Add <b>things</b>", "uncommitted": 7, "built_at": time.Now().Add(-5 * time.Hour).Truncate(time.Hour),
		"changed_at": time.Now().Add(-quiet), "changed": 3, "files": []string{"cmd/a.go", "internal/b.go"}}
	if _, err := m.e.pool.Exec(m.e.t.Context(), `UPDATE machines SET health = health || jsonb_build_object('app_dir', '/work/app', 'source', $2::jsonb, 'update', $3::jsonb) WHERE id = $1`, m.id, s, update); err != nil {
		m.e.t.Fatal(err)
	}
}

// installs waits for the command to update and answers it.
func (m *machine) installs(answer map[string]any) map[string]any {
	m.e.t.Helper()
	for range 500 {
		for _, c := range m.taken() {
			if c["type"] != "update" {
				m.e.t.Fatalf("command: %v", c)
			}
			m.e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", answer, 204)
			return c
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.e.t.Fatal("no update was asked for")
	return nil
}

func TestTelegramUpdate(t *testing.T) {
	const stranger = 666
	e := newEnv(t)
	m := e.machine("desk", true)
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO settings (key, value) VALUES ('telegram', '{"home": 77, "config": -100200300}')`); err != nil {
		t.Fatal(err)
	}
	first, second := uuid.New(), uuid.New()
	m.source(first, time.Second, nil)
	f := startBot(t, e)
	press := func(q map[string]any, label string) { t.Helper(); f.pressIn(tgOwner, tgOwner, data(t, q, label)) }

	// While somebody still writes there is no report. The command works at any time.
	f.write(tgOwner, tgOwner, "/capnhat", nil)
	q := f.waitIn(tgOwner, "Cài bản mới của Mission Control?")
	for _, want := range []string{"0123456 Add &lt;b&gt;things", "7 tệp chưa commit", "3 tệp", "cmd/a.go", "và 1 tệp khác"} {
		if !strings.Contains(q["text"].(string), want) {
			t.Errorf("%q is missing in %v", want, q["text"])
		}
	}
	if f.said("mã mới chưa cài") != 0 {
		t.Error("a report about code that somebody still writes")
	}

	// Then one report, without names of files.
	m.source(first, time.Hour, nil)
	note := f.waitIn(tgOwner, "mã mới chưa cài")
	if strings.Contains(note["text"].(string), "a.go") {
		t.Errorf("names went out without a request: %v", note["text"])
	}

	// Nobody else can start it, not even with the right data.
	yes := data(t, q, "Cập nhật ngay")
	f.pressIn(tgOwner, stranger, yes)
	f.pressIn(stranger, stranger, yes)
	f.pressIn(tgChatID, tgOwner, yes) // the chat that is not in use any more
	f.write(stranger, stranger, "/capnhat", nil)
	f.waitIn(stranger, "chưa được phép")
	if c := m.taken(); len(c) != 0 {
		t.Fatalf("a stranger started it: %v", c)
	}
	e.call(m.token, "POST", "/app/update", map[string]any{}, 403) // the token of the collector
	e.call(e.token("viewer", nil), "POST", "/app/update", map[string]any{}, 403)
	ws := uuid.MustParse(e.call(e.admin, "POST", "/workspaces", map[string]any{"name": "Shop"}, 201)["id"].(string))
	e.call(e.token("mcp", &ws), "POST", "/app/update", map[string]any{}, 403)

	// Not while a run is at work, neither to look nor with an old button.
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Việc A", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/other"}}, 201)
	run := m.soon()
	m.begin(run)
	press(note, "Xem và cập nhật")
	q = f.waitIn(tgOwner, "1 lượt chạy đang làm dở")
	if !strings.Contains(q["text"].(string), "Việc A") {
		t.Errorf("which run: %v", q["text"])
	}
	f.pressIn(tgOwner, tgOwner, yes)
	f.waitIn(tgOwner, "Còn agent đang chạy")
	m.finish(run, "Xong")
	f.waitIn(tgOwner, "chờ bạn duyệt")

	// The code changed after the question: it is shown again, here by the server.
	m.source(second, time.Hour, nil)
	f.pressIn(tgOwner, tgOwner, yes)
	f.waitIn(tgOwner, "Mã nguồn đã đổi")
	f.waitIn(tgOwner, "Cài bản mới của Mission Control?")
	press(q, "Kiểm tra lại")
	q = f.waitIn(tgOwner, "Cài bản mới của Mission Control?")
	// And here by the collector, which looks at the files themselves.
	press(q, "Cập nhật ngay")
	if c := m.installs(map[string]any{"accepted": false, "reason": sourceChanged}); c["source"] != second.String() {
		t.Errorf("command: %v", c)
	}
	f.waitIn(tgOwner, "Mã nguồn đã đổi")
	q = f.waitIn(tgOwner, "Cài bản mới của Mission Control?")

	press(q, "Cập nhật ngay")
	id := m.installs(map[string]any{"accepted": true})["id"]
	f.waitIn(tgOwner, "Đang cập nhật. Tôi sẽ báo")
	var actor string
	if err := e.pool.QueryRow(t.Context(), `SELECT actor FROM audit_log WHERE action = 'app.update'`).Scan(&actor); err != nil || actor != "Telegram 77 (admin)" {
		t.Errorf("audit: %q %v", actor, err)
	}
	now := time.Now().UTC()
	report := func(state, step, runs, text string) {
		t.Helper()
		u := map[string]any{"id": id, "state": state, "step": step, "error": text, "started_at": now, "ended_at": nil}
		if state != "running" {
			u["ended_at"], u["id"], u["runs"] = now.Add(time.Minute), uuid.New(), runs
		}
		m.source(second, time.Hour, u)
	}
	report("running", "build", "", "")
	f.write(tgOwner, tgOwner, "/capnhat", nil)
	f.waitIn(tgOwner, "Đang có một lần cập nhật chạy")
	report("failed", "build", "old", "a compile error")
	f.waitIn(tgOwner, "Chưa thay gì, bản cũ vẫn chạy")
	report("failed", "replace", "old", "it did not answer")
	f.waitIn(tgOwner, "đã quay về bản cũ")
	report("failed", "replace", "", "both are gone")
	f.waitIn(tgOwner, "Không rõ bản nào đang chạy")
	report("done", "collector", "new", "")
	f.waitIn(tgOwner, "đã chạy bản mới")
	time.Sleep(100 * time.Millisecond)
	if n := f.said("mã mới chưa cài"); n != 1 {
		t.Errorf("%d reports of new code within an hour", n)
	}
}

// Without news from the collector the message says so, and approving a task keeps the button.
func TestTelegramUpdateUnknownSource(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	if _, err := e.pool.Exec(t.Context(), `UPDATE machines SET health = health || '{"app_dir": "/work/app"}' WHERE id = $1`, m.id); err != nil {
		t.Fatal(err)
	}
	f := startBot(t, e)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Sửa tool", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	run := m.soon()
	m.begin(run)
	m.finish(run, "Xong")
	f.press(tgOwner, data(t, f.wait("chờ bạn duyệt"), "Duyệt, xong việc"), "x")
	f.press(tgOwner, data(t, f.wait("Bạn đã duyệt"), "Cập nhật tool"), "x")
	f.press(tgOwner, data(t, f.wait("không đọc được mã nguồn"), "Cập nhật ngay"), "x")
	if c := m.installs(map[string]any{"accepted": true}); c["source"] != nil {
		t.Errorf("command: %v", c)
	}
	f.wait("Đang cập nhật")
}
