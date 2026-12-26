package server

import (
	"bytes"
	"image"
	pngs "image/png"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := pngs.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// file returns the next picture that went to the chat.
func (f *fakeTelegram) file() map[string]any {
	f.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		f.mu.Lock()
		for i := f.at; i < len(f.calls); i++ {
			if f.calls[i]["file"] != nil {
				f.at = i + 1
				f.mu.Unlock()
				return f.calls[i]
			}
		}
		f.mu.Unlock()
	}
	f.t.Fatal("no picture was sent")
	return nil
}

func (f *fakeTelegram) files() (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if c["file"] != nil {
			n++
		}
	}
	return n
}

// photograph answers the next request for a picture of a page.
func (m *machine) photograph(page string, answer map[string]any) {
	m.e.t.Helper()
	for range 500 {
		for _, c := range m.taken() {
			if c["type"] != "capture_page" {
				continue
			}
			if c["page"] != page || c["language"] != "vi" {
				m.e.t.Errorf("command: %v", c)
			}
			m.e.call(m.token, "POST", "/collector/commands/"+c["id"].(string)+"/ack", answer, 204)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	m.e.t.Fatal("no picture was asked for")
}

func TestTelegramPageOnRequest(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.NoLogin = true
	m := e.machine("desk", true)
	f := startBot(t, e)
	good := map[string]any{"accepted": true, "picture": testPNG(t, 860, 1864)}

	f.write(78, tgChatID, "/anh", nil) // may not give orders
	f.wait("chưa được phép")
	f.write(tgOwner, 555, "/anh", nil) // another chat

	f.write(tgOwner, tgChatID, "/anh", nil)
	m.photograph("overview", good)
	x := f.file()
	if x["_"] != "sendPhoto" || x["field"] != "photo" || x["file"] != "overview.png" || x["chat_id"] != "-100200300" || !strings.Contains(x["caption"].(string), "Hôm nay") {
		t.Errorf("sent: %v %v %v %v %v", x["_"], x["field"], x["file"], x["chat_id"], x["caption"])
	}

	// A long one goes as a file, because Telegram would make it too small to read. The same
	// happens to one that Telegram refuses as a photo.
	f.write(tgOwner, tgChatID, "/anh@test_bot tasks", nil)
	m.photograph("tasks", map[string]any{"accepted": true, "picture": testPNG(t, 860, 6000)})
	if x := f.file(); x["_"] != "sendDocument" || x["field"] != "document" || x["file"] != "tasks.png" {
		t.Errorf("a long picture: %v %v", x["_"], x["file"])
	}
	f.refusePhoto.Store(true)
	f.write(tgOwner, tgChatID, "/anh hộp thư", nil)
	m.photograph("inbox", good)
	if x := f.file(); x["_"] != "sendDocument" {
		t.Errorf("after a refusal: %v", x["_"])
	}
	f.refusePhoto.Store(false)

	f.write(tgOwner, tgChatID, "/anh ../../.env", nil)
	if q := f.wait("Chụp trang nào?"); data(t, q, "Hộp thư") != "P:inbox" {
		t.Errorf("pages: %v", q)
	}
	f.write(tgOwner, tgChatID, "/anh", nil)
	m.photograph("overview", map[string]any{"accepted": false, "reason": "no browser"})
	f.wait("Chưa chụp được ảnh")
	f.write(tgOwner, tgChatID, "/anh", nil)
	m.photograph("overview", map[string]any{"accepted": true, "picture": []byte("AMC_TOKEN=synthetic")})
	f.wait("Chưa chụp được ảnh")
	if n := f.files(); n != 3 {
		t.Errorf("%d pictures went out instead of 3", n)
	}
}

func TestAssistantSendsPage(t *testing.T) {
	e := newEnv(t)
	e.s.cfg.NoLogin = true
	m := e.machine("desk", true)
	e.call(e.admin, "POST", "/assistant/conversations", map[string]any{"text": "Gửi ảnh Overview"}, 201)
	s := m.next()
	m.begin(s)
	call := map[string]any{"execution_id": s["execution_id"], "tool": "send_page_picture", "arguments": map[string]any{"caption": "Đây nhé"}}
	e.call(m.token, "POST", "/assistant/call", call, 409) // no bot
	f := startBot(t, e)
	for range 300 {
		if e.s.bot.Load() != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		e.call(m.token, "POST", "/assistant/call", call, 200)
	}()
	m.photograph("overview", map[string]any{"accepted": true, "picture": testPNG(t, 430, 932)})
	<-done
	if x := f.file(); x["caption"] != "Đây nhé" {
		t.Errorf("caption: %v", x["caption"])
	}
	call["arguments"] = map[string]any{"page": "settings"}
	e.call(m.token, "POST", "/assistant/call", call, 400)
	e.s.cfg.NoLogin = false
	call["arguments"] = map[string]any{}
	e.call(m.token, "POST", "/assistant/call", call, 409)
}

func TestAgentOffersPicture(t *testing.T) {
	e := newEnv(t)
	m := e.machine("desk", true)
	pic := func(name string, data []byte, ex any) map[string]any {
		return map[string]any{"name": name, "caption": "riêng tư", "data": data, "execution_id": ex}
	}
	good := testPNG(t, 400, 300)
	e.call(m.token, "POST", "/collector/pictures", pic("a.png", good, nil), 409) // no bot
	f := startBot(t, e)
	e.call(e.admin, "POST", "/tasks", map[string]any{"title": "Vẽ biểu đồ", "run": true, "exec_config": map[string]any{"provider": "fake", "machine_id": m.id, "cwd": "/work/app"}}, 201)
	run := m.soon()
	if !strings.Contains(run["instructions"].(string), "amc send-image") {
		t.Error("the agent does not know how to send a picture")
	}
	m.begin(run)

	send := func(want int, x map[string]any) {
		t.Helper()
		e.call(m.token, "POST", "/collector/pictures", x, want)
	}
	send(400, pic("a.png", []byte("TELEGRAM_BOT_TOKEN=synthetic"), run["execution_id"])) // a secret with another name
	send(400, pic(".env", good, run["execution_id"]))
	send(403, pic("a.png", good, uuid.New()))
	e.call(e.machine("other", true).token, "POST", "/collector/pictures", pic("a.png", good, run["execution_id"]), 403)
	e.call(e.admin, "POST", "/collector/pictures", pic("a.png", good, nil), 403)

	// Bytes behind the picture do not go along.
	send(202, pic("chart.png", append(good, "hidden-secret"...), run["execution_id"]))
	q := f.wait("Agent muốn gửi")
	if s := q["text"].(string); !strings.Contains(s, "Vẽ biểu đồ") || strings.Contains(s, "riêng tư") || f.files() != 0 {
		t.Fatalf("question: %s", s)
	}
	yes := data(t, q, "Gửi ảnh")
	f.press(78, yes, "x") // may not
	f.press(tgOwner, yes, "x")
	x := f.file()
	if b := x["bytes"].([]byte); x["file"] != "chart.png" || x["caption"] != "riêng tư" || bytes.Contains(b, []byte("hidden")) {
		t.Errorf("sent: %v %v", x["file"], x["caption"])
	}
	f.wait("Đã gửi")
	f.press(tgOwner, yes, "x") // a second time
	f.wait("không còn được giữ")
	send(202, pic("chart.png", good, nil))
	f.press(tgOwner, data(t, f.wait("Có ảnh gửi từ máy"), "Không gửi"), "x")
	f.wait("Không gửi")
	if f.files() != 1 {
		t.Errorf("%d pictures went out instead of 1", f.files())
	}
}
