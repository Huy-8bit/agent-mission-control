package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"mime/multipart"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/picture"
)

// Pictures go out through the Telegram bot, only to its one chat and only after a person
// said so: with the command /anh, with a yes to the assistant, or with the button below
// the question that an agent's picture causes. The bytes must be a picture, whatever
// their name says.

const captureWait = 25 * time.Second

// captures are open questions for a picture of a page. They live in memory only.
type captures struct {
	mu sync.Mutex
	m  map[uuid.UUID]*capture
}

type capture struct {
	id, machine    uuid.UUID
	page, language string
	sent           bool
	done           chan captured
}

type captured struct {
	data   []byte
	reason string
}

func (p *captures) open(machine uuid.UUID, page, language string) *capture {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[uuid.UUID]*capture{}
	}
	x := &capture{id: uuid.New(), machine: machine, page: page, language: language, done: make(chan captured, 1)}
	p.m[x.id] = x
	return x
}

func (p *captures) close(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.m, id)
}

func (p *captures) take(machine uuid.UUID) (out []map[string]any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, x := range p.m {
		if x.machine == machine && !x.sent {
			x.sent = true
			out = append(out, map[string]any{"id": x.id, "type": "capture_page", "page": x.page, "language": x.language})
		}
	}
	return out
}

func (p *captures) answer(machine, id uuid.UUID, a captured) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[id]
	if x == nil || x.machine != machine {
		return false
	}
	select {
	case x.done <- a:
	default:
	}
	return true
}

func pictureOf(accepted bool, reason string, data []byte) captured {
	if !accepted && reason == "" {
		reason = "no reason was given"
	}
	if accepted {
		reason = ""
	}
	return captured{data, reason}
}

// capturePage lets a connected machine take a picture of a page of this app.
func (s *Server) capturePage(ctx context.Context, page, language string) ([]byte, error) {
	if !picture.IsPage(page) {
		return nil, invalidField("page", "Pictures can be taken of these pages: "+strings.Join(picture.Pages, ", "))
	}
	if !s.cfg.NoLogin {
		return nil, conflict("Pictures of pages need a server without login (AMC_LOGIN=off).")
	}
	rows, err := s.pool.Query(ctx, `SELECT id FROM machines WHERE NOT virtual AND amc_machine_connected(last_seen_at) ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	machines, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	if len(machines) == 0 {
		return nil, conflict("No machine is connected that can take the picture.")
	}
	ctx, cancel := context.WithTimeout(ctx, captureWait)
	defer cancel()
	reason := ""
	for _, m := range machines {
		x := s.captures.open(m, page, language)
		s.hub.Wake("commands")
		select {
		case a := <-x.done:
			s.captures.close(x.id)
			if a.reason == "" {
				return a.data, nil
			}
			reason = a.reason // another machine may have a browser
		case <-ctx.Done():
			s.captures.close(x.id)
			return nil, conflict("The machine did not answer in time. Is its collector up to date?")
		case <-s.closing.Done():
			s.captures.close(x.id)
			return nil, conflict("The server is stopping.")
		}
	}
	return nil, conflict("The picture could not be taken: %s", reason)
}

// chatBot returns the bot while it works.
func (s *Server) chatBot() (*telegram, error) {
	if b := s.bot.Load(); b != nil {
		return b, nil
	}
	return nil, conflict("Telegram is not connected. The person connects it with the command amc telegram.")
}

// collectorPicture takes a picture of an agent or of a person at the machine. It waits
// here until somebody in the chat allows it.
func (s *Server) collectorPicture(w http.ResponseWriter, r *http.Request) error {
	machine, err := machineOf(r)
	if err != nil {
		return err
	}
	var in struct {
		ExecutionID *uuid.UUID `json:"execution_id"`
		Name        string     `json:"name"`
		Caption     string     `json:"caption"`
		Data        []byte     `json:"data"`
	}
	if err := readJSON(r, picture.MaxSize*3/2, &in); err != nil {
		return err
	}
	b, err := s.chatBot()
	if err != nil {
		return err
	}
	name := cleanFileName(in.Name)
	if err := picture.CheckPath(name); err != nil {
		return badRequest("%s", err)
	}
	x := heldPicture{name: name, caption: in.Caption, at: time.Now()}
	if in.ExecutionID != nil {
		if err := s.pool.QueryRow(r.Context(), `SELECT t.id, t.title FROM executions e JOIN tasks t ON t.id = e.task_id WHERE e.id = $1 AND e.machine_id = $2 AND e.status IN ('DISPATCHED', 'RUNNING')`,
			in.ExecutionID, machine).Scan(&x.task, &x.title); errors.Is(err, pgx.ErrNoRows) {
			return &apiError{Status: 403, Code: "forbidden", Message: "This run is not active on this machine."}
		} else if err != nil {
			return err
		}
	}
	if x.data, x.ext, x.size, err = picture.Clean(in.Data); err != nil {
		return badRequest("The picture cannot be sent: %s", err)
	}
	if err := b.offer(r.Context(), x); err != nil {
		return fromTelegram(err)
	}
	w.WriteHeader(http.StatusAccepted)
	return nil
}

// fromTelegram makes an error of the Bot API readable for the caller.
func fromTelegram(err error) error {
	if e := new(tgError); errors.As(err, &e) {
		return conflict("Telegram did not take the picture: %s", e.Description)
	}
	return err
}

// sendPage is the tool of the assistant. The person has approved the call.
func (x *assist) sendPage() (any, error) {
	b, err := x.s.chatBot()
	if err != nil {
		return nil, err
	}
	page := first(x.a.Page, "overview")
	if err := b.page(x.ctx, page, x.a.Caption, "Assistant"); err != nil {
		return nil, fromTelegram(err)
	}
	return map[string]any{"sent": page, "to": "the Telegram chat"}, nil
}

// --- the bot ---

const (
	photoSize  = 10 << 20 // limits of sendPhoto
	photoSides = 10000
	photoRatio = 2.5 // a longer one is scaled down until nobody can read it
	tgCaption  = 1000
	heldFor    = time.Hour
	heldMost   = 5
)

type heldPicture struct {
	name, ext, caption, title string
	task                      uuid.UUID
	data                      []byte
	size                      image.Point
	at                        time.Time
}

// asPhoto says whether Telegram shows the picture well by itself. Others go as a file.
func asPhoto(bytes int, size image.Point) bool {
	long, short := max(size.X, size.Y), min(size.X, size.Y)
	return bytes <= photoSize && size.X+size.Y <= photoSides && short > 0 && float64(long) <= photoRatio*float64(short)
}

// picture sends a cleaned picture to the chat.
func (b *telegram) picture(ctx context.Context, x heldPicture) error {
	method, field := "sendDocument", "document"
	if asPhoto(len(x.data), x.size) {
		method, field = "sendPhoto", "photo"
	}
	err := b.upload(ctx, method, field, x)
	if e := new(tgError); errors.As(err, &e) && e.Code == 400 && method == "sendPhoto" {
		err = b.upload(ctx, "sendDocument", "document", x)
	}
	return err
}

func (b *telegram) upload(ctx context.Context, method, field string, x heldPicture) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	in := b.to(map[string]any{})
	if x.caption != "" {
		in["caption"] = cut(x.caption, tgCaption)
	}
	for k, v := range in {
		if err := w.WriteField(k, fmt.Sprint(v)); err != nil {
			return err
		}
	}
	f, err := w.CreateFormFile(field, strings.TrimSuffix(strings.TrimSuffix(x.name, ".jpeg"), x.ext)+x.ext)
	if err != nil {
		return err
	}
	if _, err := f.Write(x.data); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return b.post(ctx, method, w.FormDataContentType(), &body, nil)
}

// page takes a picture of a page and sends it.
func (b *telegram) page(ctx context.Context, page, caption, by string) error {
	if err := b.call(ctx, "sendChatAction", b.to(map[string]any{"action": "upload_photo"}), nil); err != nil { // only a courtesy
		b.s.log.Debug("telegram: chat action", "error", err)
	}
	language := "en"
	if b.vi {
		language = "vi"
	}
	raw, err := b.s.capturePage(ctx, page, language)
	if err != nil {
		return err
	}
	x := heldPicture{name: page + ".png", caption: first(caption, "Mission Control · "+b.pageName(page))}
	if x.data, x.ext, x.size, err = picture.Clean(raw); err != nil {
		return conflict("The picture could not be taken: %s", err)
	}
	if err := b.picture(ctx, x); err != nil {
		return err
	}
	b.s.audit(ctx, by, "telegram.picture", "page", page, nil)
	return nil
}

var tgPages = map[string][2]string{
	"overview": {"Hôm nay", "Today"}, "inbox": {"Hộp thư", "Inbox"}, "tasks": {"Công việc", "Tasks"},
	"activity": {"Hoạt động", "Activity"}, "agents": {"Agent", "Agents"}, "analytics": {"Phân tích", "Analytics"},
}

func (b *telegram) pageName(page string) string { return b.say(tgPages[page][0], tgPages[page][1]) }

// photograph is the command /anh. Who may give orders wrote it, and that is the consent.
func (b *telegram) photograph(ctx context.Context, want string) error {
	want = strings.ToLower(strings.TrimSpace(want))
	if want == "" {
		want = "overview"
	}
	for _, p := range picture.Pages {
		if want == p || want == strings.ToLower(tgPages[p][0]) {
			return b.page(ctx, p, "", "Telegram")
		}
	}
	return b.pages(ctx, 0)
}

// offer keeps a picture and asks the chat for it. Its content stays here until then.
func (b *telegram) offer(ctx context.Context, x heldPicture) error {
	id := uuid.New()
	b.mu.Lock()
	if b.held == nil {
		b.held = map[uuid.UUID]heldPicture{}
	}
	for len(b.held) > 0 {
		var oldest uuid.UUID
		for k, v := range b.held {
			if oldest == uuid.Nil || v.at.Before(b.held[oldest].at) {
				oldest = k
			}
		}
		if len(b.held) < heldMost && time.Since(b.held[oldest].at) < heldFor {
			break
		}
		delete(b.held, oldest)
	}
	b.held[id] = x
	b.mu.Unlock()
	who := b.say("Có ảnh gửi từ máy của bạn", "A picture from your machine")
	if x.title != "" {
		who = b.say("Agent muốn gửi bạn một ảnh", "An agent wants to send you a picture") + "\n" + x.title
	}
	err := b.send(ctx, "🖼 "+who+"\n"+cut(x.name, 100)+fmt.Sprintf(" (%d×%d)", x.size.X, x.size.Y),
		[][]tgButton{{{"✅ " + b.say("Gửi ảnh", "Send it"), "p:" + id.String()}, {"⛔️ " + b.say("Không gửi", "Do not send"), "q:" + id.String()}}})
	if err != nil {
		b.release(id)
	}
	return err
}

// release gives a kept picture away, once.
func (b *telegram) release(id uuid.UUID) (heldPicture, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	x, ok := b.held[id]
	delete(b.held, id)
	return x, ok && time.Since(x.at) < heldFor
}

// offered carries out the two buttons of offer.
func (b *telegram) offered(ctx context.Context, id uuid.UUID, yes bool, done func(string) error) error {
	x, ok := b.release(id)
	switch {
	case !yes:
		return done("⛔️ " + b.say("Không gửi", "Not sent"))
	case !ok:
		return done("⚠️ " + b.say("Ảnh này không còn được giữ. Hãy nhờ gửi lại.", "This picture is not kept any more. Ask for it again."))
	}
	if err := b.picture(ctx, x); err != nil {
		b.mu.Lock()
		b.held[id] = x // the button works again
		b.mu.Unlock()
		b.s.log.Warn("telegram: a picture was not sent", "error", err)
		return b.send(ctx, b.say("⚠️ Chưa gửi được ảnh. Hãy bấm lại sau ít phút.", "⚠️ The picture was not sent. Press the button again in some minutes."), nil)
	}
	b.s.audit(ctx, "Telegram", "telegram.picture", "task", taskOr(x.task), map[string]any{"name": x.name})
	return done("✅ " + b.say("Đã gửi", "Sent"))
}

func taskOr(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}
