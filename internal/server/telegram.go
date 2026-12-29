package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/task"
)

// The Telegram bot is another way to the same functions as the web app: it talks to the
// assistant, passes messages to agents, asks for permission and reports results. It only
// calls out, so nothing has to be opened on this machine. Telegram is a service of others:
// what an agent wrote or wants to run is sent there only after the person asked for it.

// TelegramAPI is the address of the Bot API.
const TelegramAPI = "https://api.telegram.org"

type telegram struct {
	s         *Server
	http      *http.Client
	base      string // with the token: never in a log or an error
	chat      int64  // of the configuration; home says which chat is in use
	people    []int64
	vi        bool
	self      tgUser
	mu        sync.Mutex     // state and typing
	early     map[int64]bool // cancel buttons that hurry took, and whether that worked; guarded by mu
	state     tgState
	members   []tgMember // guarded by mu, as is membersAt
	membersAt time.Time
	told      map[int64]bool // people who heard that they may not use the bot
	typing    time.Time
	held      map[uuid.UUID]heldPicture // wait for a yes; guarded by mu
	pause     time.Duration             // between two looks at what is new
	draw      sync.Mutex                // held while something that came in is handled, so that follow does not draw over it
	watch     *tgWatch                  // guarded by draw
	powering  sync.Mutex                // held from a request for a power action until its message is known
}

// tgState survives a restart. It is stored under a key of its own in the settings table.
type tgState struct {
	Offset     int64                `json:"offset"`
	Home       int64                `json:"home,omitempty"`    // the private chat that took the place of the configured chat
	Config     int64                `json:"config,omitempty"`  // the configured chat at the last start; another one ends Home
	Since      time.Time            `json:"since"`             // nothing older is reported
	Talk       *uuid.UUID           `json:"talk,omitempty"`    // the open conversation with the assistant
	Before     []uuid.UUID          `json:"before,omitempty"`  // conversations before it, for a late answer
	Notes      []int64              `json:"notes,omitempty"`   // messages that say "working on it"; the answer takes their place
	Waiting    []string             `json:"waiting,omitempty"` // for the assistant, which cannot take it yet
	Thread     int64                `json:"thread,omitempty"`
	Sent       map[string]time.Time `json:"sent"`
	Ask        *tgAsk               `json:"ask,omitempty"`         // what the next words of the person are for
	Draft      *tgDraft             `json:"draft,omitempty"`       // the new task that is being put together
	Perm       *tgPerm              `json:"perm,omitempty"`        // the permission screen whose buttons work
	Project    *uuid.UUID           `json:"project,omitempty"`     // of the last task that was created here
	Power      *tgPower             `json:"power,omitempty"`       // the confirmation whose yes works
	Plug       *tgPlug              `json:"plug,omitempty"`        // the question about a plugin whose yes works
	PowerNotes []tgPowerNote        `json:"power_notes,omitempty"` // the messages about power actions
}

type (
	tgUser struct {
		ID       int64  `json:"id"`
		Username string `json:"username"`
		ReadsAll bool   `json:"can_read_all_group_messages"`
	}
	tgMessage struct {
		ID         int64           `json:"message_id"`
		Thread     int64           `json:"message_thread_id"`
		Topic      bool            `json:"is_topic_message"`
		From       *tgUser         `json:"from"`
		SenderChat *struct{}       `json:"sender_chat"`
		Chat       tgChat          `json:"chat"`
		Text       string          `json:"text"`
		Caption    string          `json:"caption"`
		Photo      json.RawMessage `json:"photo"`
		Document   json.RawMessage `json:"document"`
		Voice      json.RawMessage `json:"voice"`
		Reply      *tgMessage      `json:"reply_to_message"`
	}
	tgChat struct {
		ID int64 `json:"id"`
	}
	tgPress struct {
		ID      string     `json:"id"`
		From    tgUser     `json:"from"`
		Message *tgMessage `json:"message"`
		Data    string     `json:"data"`
	}
	tgUpdate struct {
		ID      int64      `json:"update_id"`
		Message *tgMessage `json:"message"`
		Post    *tgMessage `json:"channel_post"`
		Press   *tgPress   `json:"callback_query"`
	}
	tgButton struct {
		Text string `json:"text"`
		Data string `json:"callback_data"`
	}
)

type tgError struct {
	Code        int
	Description string
	Wait        time.Duration
}

func (e *tgError) Error() string { return "Telegram: " + e.Description }

// newTelegram returns nil when the bot is not set up.
func newTelegram(s *Server) *telegram {
	c := s.cfg.Telegram
	if c.Token == "" || c.Chat == 0 {
		return nil
	}
	api := first(c.API, TelegramAPI)
	return &telegram{s: s, http: &http.Client{Timeout: 75 * time.Second}, base: api + "/bot" + c.Token + "/", chat: c.Chat, people: c.People, vi: c.Language != "en",
		told: map[int64]bool{}, early: map[int64]bool{}, pause: 2 * time.Second}
}

func (b *telegram) say(vi, en string, a ...any) string {
	if !b.vi {
		vi = en
	}
	if len(a) == 0 {
		return vi
	}
	return fmt.Sprintf(vi, a...)
}

// call uses one method of the Bot API.
func (b *telegram) call(ctx context.Context, method string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return b.post(ctx, method, "application/json", bytes.NewReader(body), out)
}

func (b *telegram) post(ctx context.Context, method, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.base+method, body)
	if err != nil {
		return errors.New("the address of the Telegram API is not valid")
	}
	req.Header.Set("Content-Type", contentType)
	res, err := b.http.Do(req)
	if err != nil {
		if u := new(url.Error); errors.As(err, &u) { // its text has the address, and so the token
			err = u.Err
		}
		return fmt.Errorf("Telegram cannot be reached: %w", err)
	}
	defer res.Body.Close()
	var a struct {
		OK          bool            `json:"ok"`
		Code        int             `json:"error_code"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 20<<20)).Decode(&a); err != nil {
		return fmt.Errorf("Telegram answered with something unreadable (%s)", res.Status)
	}
	if !a.OK {
		return &tgError{Code: a.Code, Description: a.Description, Wait: time.Duration(a.Parameters.RetryAfter) * time.Second}
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(a.Result, out)
}

// --- the two loops ---

func (b *telegram) run(ctx context.Context) {
	sleep := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	report := func(err error) {
		if ctx.Err() == nil {
			if err != nil {
				b.s.log.Warn("telegram", "error", err)
			}
			b.s.workers.set("telegram", err)
		}
	}
	for {
		err := b.begin(ctx)
		report(err)
		if err == nil {
			break
		}
		if !sleep(30 * time.Second) {
			return
		}
	}
	b.s.log.Info("the Telegram bot works", "bot", b.self.Username)
	b.s.bot.Store(b)
	defer b.s.bot.Store(nil)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			if err := b.receive(ctx); err != nil {
				report(err)
				if !sleep(5 * time.Second) {
					return
				}
			}
		}
	}()
	go func() {
		defer wg.Done()
		for sleep(b.pause) {
			err := b.tell(ctx)
			report(err)
			wait := time.Duration(0)
			if e := new(tgError); errors.As(err, &e) {
				wait = max(e.Wait, 5*time.Second)
			}
			if wait > 0 && !sleep(wait) {
				return
			}
		}
	}()
	go func() {
		defer wg.Done()
		for ctx.Err() == nil {
			news, wait := b.s.hub.Wait(powerNews), b.pause
			if err := b.followPower(ctx); err != nil && ctx.Err() == nil {
				b.s.log.Warn("telegram: power actions", "error", err)
				wait = max(wait, 2*time.Second)
				if e := new(tgError); errors.As(err, &e) {
					wait = max(wait, e.Wait)
				}
				news = nil
			}
			select {
			case <-ctx.Done():
			case <-news:
			case <-time.After(wait):
			}
		}
	}()
	wg.Wait()
}

func (b *telegram) begin(ctx context.Context) error {
	if err := b.call(ctx, "getMe", struct{}{}, &b.self); err != nil {
		return err
	}
	b.state = tgState{Since: time.Now().UTC(), Sent: map[string]time.Time{}}
	var raw json.RawMessage
	err := b.s.pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = 'telegram'`).Scan(&raw)
	if err == nil {
		err = json.Unmarshal(raw, &b.state)
	} else if errors.Is(err, pgx.ErrNoRows) {
		err = b.save(ctx)
	}
	if err != nil {
		return err
	}
	if b.state.Sent == nil {
		b.state.Sent = map[string]time.Time{}
	}
	if err := b.change(ctx, func(x *tgState) {
		if x.Config != 0 && x.Config != b.chat || x.Home != 0 && len(b.people) > 0 && !slices.Contains(b.people, x.Home) {
			x.move(0)
		}
		x.Config = b.chat
	}); err != nil {
		return err
	}
	var chat struct {
		Type string `json:"type"`
	}
	if err := b.call(ctx, "getChat", map[string]any{"chat_id": b.home()}, &chat); err != nil {
		if e := new(tgError); errors.As(err, &e) && (e.Code == 400 || e.Code == 403) {
			if b.home() > 0 {
				return fmt.Errorf("the bot @%s cannot write to the private chat; open it in Telegram and press Start: %w", b.self.Username, err)
			}
			return fmt.Errorf("the bot @%s is not in the chat of TELEGRAM_CHAT_ID; add it there: %w", b.self.Username, err)
		}
		return err
	}
	b.s.log.Info("telegram: the chat was found", "type", chat.Type, "reads_all_messages", b.self.ReadsAll || b.home() > 0)
	type command struct {
		Command     string `json:"command"`
		Description string `json:"description"`
	}
	return b.call(ctx, "setMyCommands", map[string]any{"commands": []command{
		{"tasks", b.say("📋 Công việc đang chạy và đang chờ", "📋 Tasks that run and wait")},
		{"inbox", b.say("📥 Việc cần bạn, duyệt quyền", "📥 What needs you, permissions")},
		{"usage", b.say("📊 Hạn mức các gói: đã dùng, còn lại", "📊 Limits of the plans: used and left")},
		{"giao", b.say("➕ Tạo task mới", "➕ New task")},
		{"anh", b.say("🖼 Ảnh trang Hôm nay, hoặc /anh inbox…", "🖼 Picture of the overview, or /anh inbox…")},
		{"may", b.say("💻 Máy tính: xem, cho ngủ, khởi động lại, tắt", "💻 Computers: state, sleep, restart, shut down")},
		{"plugins", b.say("🧩 Plugin: xem, bật, tắt", "🧩 Plugins: look, switch on or off")},
		{"menu", b.say("🏠 Bảng nút chính", "🏠 Main buttons")},
		{"moi", b.say("💬 Cuộc trò chuyện mới với trợ lý", "💬 New conversation with the assistant")},
		{"capnhat", b.say("⬆️ Cài bản mới của Mission Control", "⬆️ Install the new version of Mission Control")},
		{"nangcap", b.say("🛠 Giao việc sửa chính Mission Control", "🛠 Ask for a change of Mission Control itself")},
		{"help", b.say("❓ Cách dùng", "❓ How it works")},
	}}, nil)
}

func (b *telegram) save(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, at := range b.state.Sent {
		if time.Since(at) > 3*24*time.Hour {
			delete(b.state.Sent, k)
		}
	}
	_, err := b.s.pool.Exec(ctx, `INSERT INTO settings (key, value) VALUES ('telegram', $1) ON CONFLICT (key) DO UPDATE SET value = excluded.value`, b.state)
	return err
}

func (b *telegram) change(ctx context.Context, f func(*tgState)) error {
	b.mu.Lock()
	f(&b.state)
	b.mu.Unlock()
	return b.save(context.WithoutCancel(ctx))
}

func (b *telegram) now() tgState {
	b.mu.Lock()
	defer b.mu.Unlock()
	x := b.state
	x.Sent = map[string]time.Time{}
	for k, v := range b.state.Sent {
		x.Sent[k] = v
	}
	return x
}

// home is the one chat that the bot works in.
func (b *telegram) home() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state.Home != 0 {
		return b.state.Home
	}
	return b.chat
}

// --- what comes in ---

func (b *telegram) updates(ctx context.Context, wait int) (l []tgUpdate, err error) {
	err = b.call(ctx, "getUpdates", map[string]any{"offset": b.now().Offset, "timeout": wait, "allowed_updates": []string{"message", "channel_post", "callback_query"}}, &l)
	return l, err
}

func (b *telegram) receive(ctx context.Context) error {
	l, err := b.updates(ctx, 50)
	if err != nil || len(l) == 0 {
		return err
	}
	// It ends before the next getUpdates, as Telegram allows only one at a time.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() { defer close(done); b.hurry(ctx, stop) }()
	defer func() { close(stop); <-done }()
	for _, u := range l {
		// First the mark, then the work: a crash must not carry out a request twice.
		if err := b.change(ctx, func(x *tgState) { x.Offset = u.ID + 1 }); err != nil {
			return err
		}
		if b.hurried(u.ID) {
			continue
		}
		c, cancel := context.WithTimeout(context.WithValue(ctx, principalKey{}, Principal{Role: "admin", Name: "Telegram"}), 60*time.Second)
		var err error
		stops := u.stops() // does not wait for a drawing
		if !stops {
			b.draw.Lock()
		}
		switch {
		case u.Press != nil:
			err = b.press(c, u.Press)
		case u.Message != nil:
			err = b.message(c, u.Message, false)
		case u.Post != nil:
			err = b.message(c, u.Post, true)
		}
		if !stops {
			b.draw.Unlock()
		}
		cancel()
		if err != nil {
			b.s.log.Warn("telegram: a message could not be handled", "error", err)
		}
	}
	return nil
}

// stops says whether this is the cancel button of a power action.
func (u *tgUpdate) stops() bool { return u.Press != nil && strings.HasPrefix(u.Press.Data, "X:") }

// hurry carries out the cancel buttons of power actions while receive is busy with something
// slow, as a countdown does not wait. It only looks: the offset stays, so receive still gets
// every update, in order. After a crash a cancel can come twice, which is harmless.
func (b *telegram) hurry(ctx context.Context, stop <-chan struct{}) {
	wait := tgHurry
	for {
		select {
		case <-ctx.Done():
			return
		case <-stop:
			return
		case <-time.After(wait):
		}
		wait = tgHurry
		c, cancel := context.WithTimeout(ctx, powerSending)
		l, err := b.updates(c, 0)
		cancel()
		if err != nil {
			b.s.log.Debug("telegram: look for a cancel button", "error", err)
			if e := new(tgError); errors.As(err, &e) {
				wait = max(wait, e.Wait)
			}
			continue
		}
		for _, u := range l {
			if !u.stops() {
				continue
			}
			b.mu.Lock()
			_, tried := b.early[u.ID]
			b.mu.Unlock()
			if tried {
				continue
			}
			c, cancel := context.WithTimeout(ctx, powerSending)
			err := b.press(c, u.Press)
			cancel()
			if err != nil {
				b.s.log.Warn("telegram: a cancel button could not be handled", "error", err)
			}
			b.mu.Lock()
			b.early[u.ID] = err == nil // else receive tries again
			b.mu.Unlock()
		}
	}
}

// hurried says whether hurry has carried out this update.
func (b *telegram) hurried(id int64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	ok := b.early[id]
	delete(b.early, id)
	return ok
}

type tgMember struct {
	Status string `json:"status"`
	Post   bool   `json:"can_post_messages"`
	User   tgUser `json:"user"`
}

func (b *telegram) admins(ctx context.Context) ([]tgMember, error) {
	b.mu.Lock()
	l, at := b.members, b.membersAt
	b.mu.Unlock()
	if l == nil || time.Since(at) > time.Minute {
		l = nil
		if err := b.call(ctx, "getChatAdministrators", map[string]any{"chat_id": b.home()}, &l); err != nil {
			return nil, err
		}
		b.mu.Lock()
		b.members, b.membersAt = l, time.Now()
		b.mu.Unlock()
	}
	return l, nil
}

// allowed says whether this person may give orders. In a group or a channel these are the
// people of the configuration, or else only its owner: whoever may write here can start agents.
func (b *telegram) allowed(ctx context.Context, user int64) (bool, error) {
	if len(b.people) > 0 {
		return slices.Contains(b.people, user), nil
	}
	if home := b.home(); home > 0 {
		return user == home, nil
	}
	l, err := b.admins(ctx)
	return slices.ContainsFunc(l, func(m tgMember) bool { return m.Status == "creator" && m.User.ID == user }), err
}

// channelAllowed is about a post in a channel, which does not say who wrote it. It counts
// only when everybody who can post there may give orders.
func (b *telegram) channelAllowed(ctx context.Context) (bool, error) {
	l, err := b.admins(ctx)
	if err != nil {
		return false, err
	}
	for _, m := range l {
		if m.User.ID == b.self.ID || m.Status != "creator" && !m.Post {
			continue
		}
		if ok, err := b.allowed(ctx, m.User.ID); err != nil || !ok {
			return false, err
		}
	}
	return len(l) > 0, nil
}

var (
	tgCommand = regexp.MustCompile(`^/([A-Za-z0-9_]+)(?:@([A-Za-z0-9_]+))?(?:\s+([\s\S]*))?$`)
	tgTask    = regexp.MustCompile(`^t_([0-9a-f]{8})$`)
	// Only the last line of a message about a task, never a code inside an answer.
	tgFooter = regexp.MustCompile(`↩️[^\n]*/t_([0-9a-f]{8})\s*$`)
)

func (b *telegram) message(ctx context.Context, m *tgMessage, channel bool) error {
	if m.Chat.ID != b.home() {
		if !channel && m.From != nil && m.From.ID == m.Chat.ID {
			return b.meet(ctx, m.From.ID)
		}
		b.s.log.Info("telegram: a message from another chat was ignored", "chat", m.Chat.ID)
		return nil
	}
	if m.Topic {
		if err := b.change(ctx, func(x *tgState) { x.Thread = m.Thread }); err != nil {
			return err
		}
	}
	if channel {
		if ok, err := b.channelAllowed(ctx); err != nil {
			return err
		} else if !ok {
			if b.told[0] {
				return nil
			}
			b.told[0] = true
			return b.send(ctx, b.say("Tôi chưa nhận lệnh trong kênh này. Bài đăng không cho biết ai viết, mà ngoài chủ kênh còn người khác đăng được. Hãy bỏ quyền đăng bài của họ, hoặc thêm mã Telegram của họ vào TELEGRAM_USER_IDS nếu họ cũng được ra lệnh.",
				"I take no orders in this channel. A post does not say who wrote it, and others than the owner can post here. Take that right from them, or add their Telegram IDs to TELEGRAM_USER_IDS if they may give orders too."), nil)
		}
		b.told[0] = false
	} else if m.From == nil || m.SenderChat != nil {
		return b.send(ctx, b.say("Tôi không biết ai đã viết tin này, vì nó được gửi ẩn danh. Hãy tắt chế độ ẩn danh của quản trị viên rồi gửi lại.", "This was sent anonymously, so I cannot tell who wrote it. Turn off anonymous posting and send it again."), nil)
	}
	text := strings.TrimSpace(first(m.Text, m.Caption))
	if channel {
		m.From = &tgUser{}
	} else if ok, err := b.allowed(ctx, m.From.ID); err != nil {
		return err
	} else if !ok {
		if b.told[m.From.ID] {
			return nil
		}
		b.told[m.From.ID] = true
		return b.send(ctx, b.say("Bạn chưa được phép ra lệnh cho Mission Control. Mã Telegram của bạn là %d. Chủ nhóm có thể thêm mã này vào TELEGRAM_USER_IDS.", "You may not give orders to Mission Control. Your Telegram ID is %d. The owner can add it to TELEGRAM_USER_IDS.", m.From.ID), nil)
	}
	if m.Photo != nil || m.Document != nil || m.Voice != nil {
		return b.send(ctx, b.say("Tôi chưa nhận được ảnh, tệp hay tin thoại qua Telegram. Hãy viết bằng chữ, hoặc đính kèm tệp trong ứng dụng web.", "Pictures, files and voice do not work here yet. Write it as text, or attach the file in the web app."), nil)
	}
	if n := len(b.self.Username) + 1; n > 1 && len(text) >= n && strings.EqualFold(text[:n], "@"+b.self.Username) {
		text = strings.TrimSpace(text[n:]) // a mention only says who is meant
	}
	if text == "" {
		return nil
	}
	err := b.order(ctx, m, text)
	return b.explain(ctx, err)
}

// meet answers somebody who writes to the bot in private while it works in another chat.
// Who may give orders can bring it here, with a button. Others are refused, once.
func (b *telegram) meet(ctx context.Context, user int64) error {
	ok, err := b.allowed(ctx, user)
	if e := new(tgError); err != nil && !errors.As(err, &e) {
		return err
	}
	if ok {
		return b.sendTo(ctx, user, b.say("Tôi đang làm việc ở một chat khác. Chuyển hẳn sang chat riêng này?\n\nLệnh, câu trả lời, thông báo và nút duyệt sẽ chỉ ở đây. Chat cũ ngừng hoạt động.",
			"I work in another chat now. Move to this private chat?\n\nOrders, answers, reports and approvals will be only here. The old chat stops working."),
			[][]tgButton{{{b.say("Dùng chat riêng này", "Use this private chat"), tgMove}}})
	}
	if b.told[user] {
		return nil
	}
	if len(b.told) > 1000 { // anybody can find a bot
		clear(b.told)
	}
	b.told[user] = true
	return b.sendTo(ctx, user, b.say("Đây là bot riêng, bạn chưa được phép dùng. Mã Telegram của bạn là %d.", "This bot is private and you may not use it. Your Telegram ID is %d.", user), nil)
}

const tgHurry = 500 * time.Millisecond // between two looks for a cancel button while something slow is done

const tgMove = "home" // the data of the button that brings the bot into a private chat

// sendTo sends a short text to a chat that may not be the one in use.
func (b *telegram) sendTo(ctx context.Context, chat int64, text string, keys [][]tgButton) error {
	in := map[string]any{"chat_id": chat, "text": text}
	if len(keys) > 0 {
		in["reply_markup"] = map[string]any{"inline_keyboard": keys}
	}
	return b.call(ctx, "sendMessage", in, nil)
}

// move makes another chat the one in use. Questions that are still open are asked there again.
func (x *tgState) move(home int64) {
	x.Home, x.Thread, x.Notes, x.Ask, x.Draft, x.Perm, x.Power, x.Plug = home, 0, nil, nil, nil, nil, nil, nil // messages of the other chat
	x.PowerNotes = slices.DeleteFunc(slices.Clone(x.PowerNotes), func(n tgPowerNote) bool { return n.open() }) // told again there
	for i := range x.PowerNotes {
		x.PowerNotes[i].Message, x.PowerNotes[i].Over = 0, true
	}
	for k := range x.Sent {
		if strings.HasPrefix(k, "ask:") {
			delete(x.Sent, k)
		}
	}
	if home == 0 { // others may read there, so a private conversation does not go on
		x.Talk, x.Before, x.Waiting = nil, nil, nil
	}
}

func (b *telegram) moveTo(ctx context.Context, chat int64) error {
	old, notes := b.home(), b.now().Notes
	if old == chat {
		return b.send(ctx, b.say("Tôi đang ở chat này rồi.", "I am in this chat already."), nil)
	}
	b.watch = nil
	home := chat
	if chat == b.chat {
		home = 0
	}
	if err := b.change(ctx, func(x *tgState) { x.move(home) }); err != nil {
		return err
	}
	b.s.audit(ctx, "Telegram", "telegram.move", "chat", fmt.Sprint(chat), map[string]any{"from": old})
	for _, id := range notes {
		_ = b.call(ctx, "deleteMessage", map[string]any{"chat_id": old, "message_id": id}, nil)
	}
	// The bot may have been taken out of the old chat, which does not matter any more.
	if err := b.sendTo(ctx, old, b.say("Tôi đã chuyển sang chat khác. Ở đây không còn nhận lệnh hay thông báo.", "I moved to another chat. No orders or reports here any more."), nil); err != nil {
		b.s.log.Debug("telegram: the old chat", "error", err)
	}
	if err := b.send(ctx, b.say("✅ Từ giờ tôi làm việc ở chat này. Cứ nhắn bình thường, hoặc gõ /help.", "✅ I work in this chat from now on. Just write, or send /help."), nil); err != nil {
		return err
	}
	b.mu.Lock()
	held := b.held
	b.held = nil
	b.mu.Unlock()
	for _, x := range held { // their buttons are in the old chat
		if err := b.offer(ctx, x); err != nil {
			return err
		}
	}
	return nil
}

// goBack returns to the chat of the configuration.
func (b *telegram) goBack(ctx context.Context) error {
	if err := b.call(ctx, "getChat", map[string]any{"chat_id": b.chat}, nil); err != nil {
		if e := new(tgError); errors.As(err, &e) {
			return b.send(ctx, b.say("Tôi không còn ở chat cũ nên vẫn làm việc ở đây.", "I am not in the old chat any more, so I stay here."), nil)
		}
		return err
	}
	return b.moveTo(ctx, b.chat)
}

// explain tells the person why something did not work. Only errors of our own go back as errors.
func (b *telegram) explain(ctx context.Context, err error) error {
	if e := new(apiError); errors.As(err, &e) {
		return b.send(ctx, "⚠️ "+b.reason(e.Message), nil)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return b.send(ctx, b.say("Không còn tìm thấy mục này.", "This does not exist any more."), nil)
	}
	if e := new(tgError); err != nil && !errors.As(err, &e) {
		return errors.Join(err, b.send(ctx, b.say("⚠️ Có lỗi khi xử lý, xem nhật ký của máy chủ.", "⚠️ Something went wrong. See the log of the server."), nil))
	}
	return err
}

func (b *telegram) order(ctx context.Context, m *tgMessage, text string) error {
	if c := tgCommand.FindStringSubmatch(text); c != nil {
		if c[2] != "" && !strings.EqualFold(c[2], b.self.Username) {
			return nil // for another bot of the group
		}
		name, rest := strings.ToLower(c[1]), strings.TrimSpace(c[3])
		if err := b.forget(ctx); err != nil {
			return err
		}
		if t := tgTask.FindStringSubmatch(name); t != nil {
			id, err := b.find(ctx, t[1])
			if err != nil {
				return err
			}
			return b.show(ctx, id)
		}
		switch name {
		case "start", "menu":
			return b.menu(ctx, 0)
		case "help", "trogiup":
			return b.help(ctx, 0)
		case "tasks", "viec", "status":
			return b.list(ctx, 0, listOpen, 0)
		case "inbox", "hopthu":
			return b.inbox(ctx, 0, 0)
		case "usage", "hanmuc":
			return b.usage(ctx, 0)
		case "may", "computers", "machines":
			return b.computers(ctx, 0, 0)
		case "plugins", "plugin":
			return b.plugins(ctx, 0, 0)
		case "giao", "task":
			return b.compose(ctx, m, rest)
		case "moi", "new":
			if err := b.change(ctx, func(x *tgState) { x.leave() }); err != nil {
				return err
			}
			if rest == "" {
				return b.send(ctx, b.say("Đã mở cuộc trò chuyện mới. Bạn muốn làm gì?", "A new conversation. What do you want to do?"), nil)
			}
			return b.ask(ctx, rest)
		case "anh", "image":
			return b.photograph(ctx, rest)
		case "kenh", "channel":
			return b.goBack(ctx)
		case "capnhat", "install":
			return b.offerUpdate(ctx)
		case "nangcap", "update":
			return b.improve(ctx, rest)
		case "hoi", "ask":
			if rest != "" {
				return b.ask(ctx, rest)
			}
		}
		return b.help(ctx, 0)
	}
	if ask := b.now().Ask; ask != nil && ask.meant(m) {
		if err := b.forget(ctx); err != nil {
			return err
		}
		if ask.Task != nil {
			return b.pass(ctx, *ask.Task, text)
		}
		return b.words(ctx, text)
	}
	// In a channel a message does not name its author, but only trusted people can post there.
	if m.Reply != nil && (m.From.ID == 0 || m.Reply.From != nil && m.Reply.From.ID == b.self.ID) {
		if t := tgFooter.FindStringSubmatch(m.Reply.Text); t != nil {
			id, err := b.find(ctx, t[1])
			if err != nil {
				return err
			}
			return b.pass(ctx, id, text)
		}
	}
	return b.ask(ctx, text)
}

func (b *telegram) find(ctx context.Context, code string) (id uuid.UUID, err error) {
	rows, err := b.s.pool.Query(ctx, `SELECT id FROM tasks WHERE id >= ($1 || '-0000-0000-0000-000000000000')::uuid AND id <= ($1 || '-ffff-ffff-ffff-ffffffffffff')::uuid AND merged_into IS NULL AND NOT assistant LIMIT 2`, code)
	if err != nil {
		return id, err
	}
	l, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return id, err
	}
	if len(l) != 1 {
		return id, notFound("task")
	}
	return l[0], nil
}

const tgStyle = "\n\n" + contextOpen + `
The person writes and reads this in Telegram on a phone. Answer in short lines, the most important first. Lists with •, at most one level. No tables, no headings, no code unless asked. Use **bold** only for a few words. Name a task with a link /tasks/<id>. If they want to see a page, use send_page_picture; the picture arrives in this chat.
` + contextClose

// ask writes to the assistant: in the open conversation, or in a new one.
func (b *telegram) ask(ctx context.Context, text string) error {
	text += tgStyle
	sent, err := b.write(ctx, text)
	if err == nil && !sent {
		err = b.change(ctx, func(x *tgState) { x.Waiting = append(x.Waiting, text) })
	}
	if err != nil {
		return err
	}
	// An answer takes a while, so the person sees at once that the words have arrived.
	var note tgMessage
	if err := b.call(ctx, "sendMessage", b.to(map[string]any{"text": b.say("⏳ Đã nhận, tôi đang làm…", "⏳ Got it, working on it…"), "disable_notification": true}), &note); err != nil {
		return err
	}
	return b.change(ctx, func(x *tgState) { x.Notes = append(x.Notes, note.ID) })
}

// write reports false when the first answer of the conversation has not begun yet. The
// provider takes no second message then, so it has to wait.
func (b *telegram) write(ctx context.Context, text string) (bool, error) {
	if id := b.now().Talk; id != nil {
		_, err := b.s.message(ctx, *id, messageInput{Text: text})
		if err == nil {
			return true, nil
		}
		if e := new(apiError); !errors.As(err, &e) && !errors.Is(err, pgx.ErrNoRows) {
			return false, err
		}
		var busy bool
		if err := b.s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM executions WHERE task_id = $1 AND status IN ('QUEUED', 'DISPATCHED', 'RUNNING'))`, id).Scan(&busy); err != nil || busy {
			return false, err
		}
		// The conversation is gone or cannot go on. A new one can.
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := b.s.actAs(ctx, "Telegram", b.s.startConversation, "POST", uuid.Nil, map[string]any{"text": text}, &out); err != nil {
		return false, err
	}
	return true, b.change(ctx, func(x *tgState) { x.leave(); x.Talk = &out.ID })
}

// leave ends the open conversation. Its last answer is still brought here.
func (x *tgState) leave() {
	if x.Talk != nil {
		x.Before = append(x.Before, *x.Talk)
		x.Before = x.Before[max(0, len(x.Before)-5):]
	}
	x.Talk = nil
}

// goOn sends what the person wrote while the conversation could not take it.
func (b *telegram) goOn(ctx context.Context) error {
	var text []string
	if len(b.now().Waiting) == 0 {
		return nil
	}
	if err := b.change(ctx, func(x *tgState) { text, x.Waiting = x.Waiting, nil }); err != nil || len(text) == 0 {
		return err
	}
	sent, err := b.write(context.WithValue(ctx, principalKey{}, Principal{Role: "admin", Name: "Telegram"}), strings.Join(text, "\n\n"))
	if e := new(apiError); errors.As(err, &e) {
		return b.explain(ctx, err)
	}
	if err != nil || !sent {
		return errors.Join(err, b.change(ctx, func(x *tgState) { x.Waiting = append(text, x.Waiting...) }))
	}
	return nil
}

// pass sends a message to the agent of a task.
func (b *telegram) pass(ctx context.Context, id uuid.UUID, text string) error {
	x, err := b.read(ctx, id)
	if err != nil {
		return err
	}
	if err := b.s.actAs(ctx, "Telegram", b.s.sendMessage, "POST", x.Talk, map[string]any{"text": text}, nil); err != nil {
		return err
	}
	return b.send(ctx, "✅ "+b.say("Đã chuyển cho agent của việc này.", "Passed on to the agent of this task.")+"\n"+lit(cut(x.Title, 90)),
		[][]tgButton{{{"📊 " + b.say("Tiến độ", "Progress"), "w:" + id.String()}}})
}

// --- buttons ---

func (b *telegram) press(ctx context.Context, p *tgPress) error {
	answer := func(text string) error {
		return b.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": p.ID, "text": cut(text, 190)}, nil)
	}
	if p.Message == nil {
		return answer("")
	}
	moves := p.Data == tgMove && p.Message.Chat.ID == p.From.ID
	if p.Message.Chat.ID != b.home() && !moves {
		return answer(b.say("Bot không còn dùng chat này.", "The bot does not use this chat any more."))
	}
	if ok, err := b.allowed(ctx, p.From.ID); err != nil {
		return err
	} else if !ok {
		return answer(b.say("Bạn chưa được phép làm việc này.", "You may not do this."))
	}
	if moves {
		_ = answer("")
		return b.explain(ctx, b.moveTo(ctx, p.From.ID))
	}
	ctx = context.WithValue(ctx, principalKey{}, Principal{Role: "admin", Name: fmt.Sprintf("Telegram %d", p.From.ID)})
	verb, rest, _ := strings.Cut(p.Data, ":")
	if verb == "X" { // also from hurry, so nothing here may need draw; Telegram has to wait
		id, err := uuid.Parse(rest)
		if err != nil {
			return answer("")
		}
		err = b.explain(ctx, b.powerStop(ctx, p.Message.ID, id))
		if err := answer(""); err != nil {
			b.s.log.Debug("telegram: answer to a button", "error", err)
		}
		return err
	}
	// Telegram shows a waiting button until it has an answer.
	if err := answer(""); err != nil {
		b.s.log.Debug("telegram: answer to a button", "error", err)
	}
	if b.watch != nil && b.watch.message == p.Message.ID { // this message shows something else now
		b.watch = nil
	}
	if dealt, err := b.powerShown(ctx, p.Message.ID, verb); dealt || err != nil {
		return b.explain(ctx, err)
	}
	p.Message.From = &p.From // who presses; until here it was the bot, who wrote the message
	if known, err := b.screen(ctx, verb, rest, p.Message); known {
		return b.explain(ctx, err)
	}
	id, err := uuid.Parse(rest)
	if err != nil {
		return nil
	}
	return b.explain(ctx, b.do(ctx, verb, id, p.Message))
}

func (b *telegram) do(ctx context.Context, verb string, id uuid.UUID, m *tgMessage) error {
	done := func(line string, keep ...[]tgButton) error { // the other buttons go, so nothing is pressed twice
		in := map[string]any{"chat_id": b.home(), "message_id": m.ID, "text": cut(m.Text, 3800) + "\n\n" + line}
		if len(keep) > 0 {
			in["reply_markup"] = map[string]any{"inline_keyboard": keep}
		}
		return b.call(ctx, "editMessageText", in, nil)
	}
	switch verb {
	case "u":
		return b.offerUpdate(ctx)
	case "U": // the ID is that of the source that the message shows
		if err := b.s.startUpdate(ctx, uuid.Nil, &id); err != nil {
			if e := new(apiError); errors.As(err, &e) && strings.Contains(e.Message, sourceChanged) {
				if err := done("⚠️ " + b.say("Mã nguồn đã đổi sau tin này. Xem lại bên dưới.", "The source changed after this message. Look again below.")); err != nil {
					return err
				}
				return b.offerUpdate(ctx)
			}
			return err
		}
		p := who(ctx)
		b.s.audit(ctx, p.Name+" ("+p.Role+")", "app.update", "source", id.String(), nil)
		return done("⏳ " + b.say("Đang cập nhật. Tôi sẽ báo khi xong, thường mất vài phút.", "Updating. I tell you when it is done, usually after some minutes."))
	case "p", "q":
		return b.offered(ctx, id, verb == "p", func(line string) error { return done(line) })
	case "x":
		return done(b.say("Để sau.", "Not now."))
	}
	return nil
}

// --- a change of the app itself ---

func (b *telegram) improve(ctx context.Context, text string) error {
	if text == "" {
		return b.send(ctx, b.say("Viết yêu cầu ngay sau lệnh, ví dụ: /nangcap thêm nút sao chép kết quả ở trang task", "Write the request after the command, for example: /nangcap add a button that copies the result of a task"), nil)
	}
	id, err := b.s.improveApp(ctx, "Telegram", text)
	if err != nil {
		return err
	}
	return b.show(ctx, id)
}

// offerUpdate shows what an installation would bring now, and asks for the second yes.
func (b *telegram) offerUpdate(ctx context.Context) error {
	h, err := b.s.appHome(ctx)
	if err != nil {
		return err
	}
	if h.Update != nil && h.Update.State == "running" {
		return b.send(ctx, "⏳ "+b.say("Đang có một lần cập nhật chạy rồi. Tôi sẽ báo khi xong.", "An update is running already. I tell you when it is done."), nil)
	}
	again := [][]tgButton{{{b.say("Kiểm tra lại", "Check again"), "u:" + uuid.Nil.String()}}}
	busy, err := b.s.activeRuns(ctx, h.Machine)
	if err != nil {
		return err
	}
	if len(busy) > 0 {
		var t strings.Builder
		t.WriteString("🟡 " + b.say("Chưa cập nhật được: còn %d lượt chạy đang làm dở.", "Not now: %d runs are still at work.", len(busy)))
		for _, x := range busy[:min(len(busy), 10)] {
			if x.Assistant {
				t.WriteString("\n• " + b.say("Trợ lý đang trả lời", "The assistant is answering"))
			} else {
				t.WriteString("\n• " + cut(x.Title, 90) + " /t_" + x.TaskID.String()[:8])
			}
		}
		return b.send(ctx, t.String()+"\n\n"+b.say("Chờ xong hoặc dừng chúng, rồi thử lại.", "Wait for them or stop them, then try again."), again)
	}
	var t strings.Builder
	t.WriteString(b.say("Cài bản mới của Mission Control?", "Install the new version of Mission Control?") + "\n\n")
	id := uuid.Nil
	if x := h.Source; x == nil {
		t.WriteString("⚠️ " + b.say("Tôi không đọc được mã nguồn khác gì bản đang chạy. Nếu cài, toàn bộ mã đang có trên máy được cài, kể cả phần chưa commit.",
			"I cannot tell how the source differs from the version that runs. Everything in the source folder would be installed, with changes that are not committed."))
	} else {
		id = x.ID
		commit := b.say("chưa có", "none yet")
		if x.Commit != "" {
			commit = x.Commit[:min(len(x.Commit), 7)] + " " + x.Subject
		}
		t.WriteString(b.say("Sẽ cài mã đang có trên máy:", "This is installed:") + "\n• Commit: " + commit + "\n• " +
			b.say("Kèm %d tệp chưa commit", "With %d files that are not committed", x.Uncommitted) + "\n\n")
		if x.Changed == 0 {
			t.WriteString(b.say("Không thấy tệp nào mới hơn bản đang chạy. Bạn vẫn có thể cài lại.", "No file is newer than the version that runs. You can install it again."))
		} else {
			t.WriteString(b.say("Mới hơn bản đang chạy: %d tệp", "Newer than the version that runs: %d files", x.Changed))
			for _, f := range x.Files {
				t.WriteString("\n• " + cut(f, 100))
			}
			if n := x.Changed - len(x.Files); n > 0 {
				t.WriteString("\n" + b.say("và %d tệp khác", "and %d more", n))
			}
		}
	}
	t.WriteString("\n\n" + b.say("Tôi sao lưu dữ liệu và chạy thử trên một bản sao trước. Ứng dụng ngừng khoảng một phút. Nếu bản mới không lên, bản cũ được đưa lại.",
		"I back up the data and try it on a copy first. The app is away for about a minute. If the new version does not start, the old one comes back."))
	return b.send(ctx, t.String(), [][]tgButton{{{b.say("Cập nhật ngay", "Install now"), "U:" + id.String()}, {b.say("Để sau", "Not now"), "x:" + id.String()}}})
}

const (
	sourceQuiet = 5 * time.Minute // somebody may still be writing
	sourcePause = time.Hour       // between two reports about the same installed version
)

// newSource tells whether there is new code to report. It waits until nothing runs, so
// that the button works and no half of a change is offered.
func (b *telegram) newSource(ctx context.Context, sent map[string]time.Time) (*appSource, error) {
	l, err := b.s.appHomes(ctx)
	if err != nil || len(l) == 0 || !l[0].Connected {
		return nil, err
	}
	h := l[0]
	x := h.Source
	if x == nil || x.Changed == 0 || x.ChangedAt == nil || time.Since(*x.ChangedAt) < sourceQuiet || h.Update != nil && h.Update.State == "running" {
		return nil, nil
	}
	if _, ok := sent["source:"+x.ID.String()]; ok || time.Since(sent[buildKey(x)]) < sourcePause {
		return nil, nil
	}
	busy, err := b.s.activeRuns(ctx, h.Machine)
	if err != nil || len(busy) > 0 {
		return nil, err
	}
	return x, nil
}

func buildKey(x *appSource) string { return fmt.Sprintf("build:%d", x.BuiltAt.Unix()) }

// updated reports how an update went.
func (b *telegram) updated(u appUpdate) string {
	if u.State == "done" {
		return "✅ " + b.say("Mission Control đã chạy bản mới.", "Mission Control runs the new version.")
	}
	text := b.say("Cập nhật bị lỗi. Không rõ bản nào đang chạy.", "The update failed. It is not known which version runs.")
	switch {
	case u.Runs == "old" && u.Step == "replace":
		text = b.say("Cập nhật bị lỗi: bản mới không chạy được, nên đã quay về bản cũ.", "The update failed: the new version did not start, so the old one is back.")
	case u.Runs == "old":
		text = b.say("Cập nhật bị lỗi. Chưa thay gì, bản cũ vẫn chạy.", "The update failed. Nothing was replaced; the old version still runs.")
	case u.Runs == "new":
		text = b.say("Ứng dụng đã là bản mới, nhưng collector trên máy chưa thay được.", "The app is new, but the collector on the machine could not be replaced.")
	}
	return "🔴 " + text + "\n" + cut(u.Error, 1200)
}

// --- what goes out ---

func (b *telegram) tell(ctx context.Context) error {
	if err := b.follow(ctx); err != nil {
		return err
	}
	answered := func() { // the answer takes the place of "working on it"
		var notes []int64
		if len(b.now().Notes) == 0 || b.change(ctx, func(x *tgState) { notes, x.Notes = x.Notes, nil }) != nil {
			return
		}
		for _, id := range notes {
			if err := b.call(ctx, "deleteMessage", map[string]any{"chat_id": b.home(), "message_id": id}, nil); err != nil {
				b.s.log.Debug("telegram: delete a note", "error", err)
			}
		}
	}
	if err := b.goOn(ctx); err != nil {
		return err
	}
	st := b.now()
	talks := slices.Clone(st.Before)
	if st.Talk != nil {
		talks = append(talks, *st.Talk)
	}
	var err error
	once := func(key, text string, keys [][]tgButton) {
		if _, sent := st.Sent[key]; err != nil || sent {
			return
		}
		home := b.home()
		err = b.send(ctx, text, keys)
		if e := new(tgError); err != nil && errors.As(err, &e) && e.Code == 400 { // this text will never go through
			b.s.log.Warn("telegram: a report was refused", "key", key, "error", err)
			err = nil
		}
		if err == nil {
			err = b.change(ctx, func(x *tgState) {
				if at := cmp.Or(x.Home, b.chat); at == home || !strings.HasPrefix(key, "ask:") { // else the new chat has to hear it
					x.Sent[key] = time.Now().UTC()
				}
			})
		}
	}

	settings, serr := b.s.loadSettings(ctx)
	if serr != nil {
		return serr
	}
	// Answers of the assistant in the conversations that are held here.
	if len(talks) > 0 {
		type answer struct {
			ID     uuid.UUID
			Live   bool
			Status string
			Text   string
		}
		rows, qerr := b.s.pool.Query(ctx, `SELECT id, status IN ('QUEUED', 'DISPATCHED', 'RUNNING'), status, coalesce(nullif(result, ''), error, status_reason, '') FROM executions
 WHERE task_id = ANY($1) AND (ended_at IS NULL OR ended_at > greatest($2, now() - interval '1 day')) ORDER BY requested_at`, talks, st.Since)
		if qerr != nil {
			return qerr
		}
		l, qerr := pgx.CollectRows(rows, pgx.RowToStructByPos[answer])
		if qerr != nil {
			return qerr
		}
		for _, x := range l {
			switch {
			case x.Live:
				b.mu.Lock()
				quiet := time.Since(b.typing) > 5*time.Second
				b.mu.Unlock()
				if quiet {
					_ = b.type_(ctx)
				}
			case st.Sent["run:"+x.ID.String()] != (time.Time{}):
			case x.Status == string(task.Completed):
				answered()
				text, keys := b.brief(first(plain(x.Text), "✅"), "A:"+x.ID.String()+":0")
				once("run:"+x.ID.String(), text, keys)
			default:
				answered()
				once("run:"+x.ID.String(), "⚠️ "+b.say("Trợ lý dừng giữa chừng.", "The assistant stopped.")+"\n"+cut(b.reason(x.Text), 600), nil)
			}
		}
	}

	type ask struct {
		ID     uuid.UUID
		Tool   string
		Action string
		TaskID *uuid.UUID
		Title  *string
		Mine   bool
		Input  map[string]any
		Run    uuid.UUID
	}
	rows, qerr := b.s.pool.Query(ctx, `SELECT v.id, v.tool_name, coalesce(v.action, ''), v.task_id, v.task_title, coalesce(v.task_id = ANY($1), false), v.input, coalesce(v.execution_id, $3) FROM v_approvals v LEFT JOIN tasks t ON t.id = v.task_id
 WHERE v.status = 'PENDING' AND v.decidable AND NOT v.simulated AND (NOT coalesce(t.assistant, false) OR v.task_id = ANY($1)) AND v.requested_at > $2 ORDER BY v.requested_at`, talks, st.Since, uuid.Nil)
	if qerr != nil {
		return qerr
	}
	asks, qerr := pgx.CollectRows(rows, pgx.RowToStructByPos[ask])
	if qerr != nil {
		return qerr
	}
	for _, a := range asks {
		if a.Mine { // the person asked for this here, so there is nothing to hide
			if _, sent := st.Sent["ask:"+a.ID.String()]; sent {
				continue
			}
			answered()
			x := tgApproval{Tool: a.Tool, Action: strings.TrimPrefix(a.Action, "mcp__mission-control__"), Open: true, Mine: true, Input: a.Input, Run: a.Run}
			what, werr := b.wanted(ctx, x)
			if werr != nil {
				return werr
			}
			once("ask:"+a.ID.String(), "🔐 "+b.say("Tôi cần bạn đồng ý:", "I need your yes:")+"\n"+what, b.decideOn(a.ID, x))
		} else if settings.Notify["approval"] {
			// What it wants to run can hold data of a project, so it is shown on request only.
			once("ask:"+a.ID.String(), "🔐 "+b.say("Agent xin phép dùng %s", "An agent asks to use %s", strong(a.Tool))+"\n"+first(lit(deref(a.Title)), b.say("Phiên không thuộc task nào", "A session without a task")),
				[][]tgButton{{{"🔎 " + b.say("Xem chi tiết để trả lời", "See the details"), "d:" + a.ID.String()}}})
		}
	}

	type note struct {
		ID    uuid.UUID
		Kind  string
		Title string
		Link  *string
	}
	rows, qerr = b.s.pool.Query(ctx, `SELECT id, kind, title, link FROM notifications WHERE created_at > greatest($1, now() - interval '1 day') AND kind IN ('task_failed', 'task_waiting', 'machine_offline') ORDER BY created_at`, st.Since)
	if qerr != nil {
		return qerr
	}
	notes, qerr := pgx.CollectRows(rows, pgx.RowToStructByPos[note])
	if qerr != nil {
		return qerr
	}
	for _, n := range notes {
		key := "note:" + n.ID.String()
		if _, sent := st.Sent[key]; sent {
			continue
		}
		if n.Kind == "machine_offline" {
			once(key, "🔌 "+b.say("Máy mất kết nối. Mở máy và gõ amc trong terminal.", "A machine is offline. Wake it up and type amc in a terminal.")+"\n"+n.Title, nil)
			continue
		}
		id, perr := uuid.Parse(strings.TrimPrefix(deref(n.Link), "/tasks/"))
		if perr != nil {
			continue
		}
		x, rerr := b.read(ctx, id)
		if errors.Is(rerr, pgx.ErrNoRows) || rerr == nil && x.Assistant {
			continue
		}
		if rerr != nil {
			return rerr
		}
		once(key, b.headline(x)+b.footer(x.ID), b.buttons(x))
	}

	ups, uerr := b.s.updates(ctx)
	if uerr != nil {
		return uerr
	}
	for _, u := range ups {
		if u.EndedAt == nil || u.EndedAt.Before(st.Since) {
			continue
		}
		once("update:"+u.ID.String(), b.updated(u), nil)
	}
	fresh, serr := b.newSource(ctx, b.now().Sent)
	if serr != nil {
		return serr
	}
	if fresh != nil && err == nil {
		key := "source:" + fresh.ID.String()
		// Only numbers: the names of the files are shown on request.
		once(key, "🆕 "+b.say("Mission Control có mã mới chưa cài: %d tệp mới hơn bản đang chạy, %d tệp chưa commit.", "Mission Control has new code that is not installed: %d files are newer than the version that runs, %d are not committed.", fresh.Changed, fresh.Uncommitted),
			[][]tgButton{{{b.say("Xem và cập nhật", "Look and install"), "u:" + uuid.Nil.String()}}})
		if err == nil {
			err = b.change(ctx, func(x *tgState) { x.Sent[buildKey(fresh)] = time.Now().UTC() })
		}
	}
	return err
}

func (b *telegram) type_(ctx context.Context) error {
	b.mu.Lock()
	b.typing = time.Now()
	b.mu.Unlock()
	if err := b.call(ctx, "sendChatAction", b.to(map[string]any{"action": "typing"}), nil); err != nil { // only a courtesy
		b.s.log.Debug("telegram: typing", "error", err)
	}
	return nil
}

func (b *telegram) to(in map[string]any) map[string]any {
	in["chat_id"] = b.home()
	if t := b.now().Thread; t != 0 {
		in["message_thread_id"] = t
	}
	return in
}

const tgMost = 3800 // characters of one message; Telegram allows 4096

func (b *telegram) send(ctx context.Context, text string, keys [][]tgButton) error {
	parts := split(text, tgMost)
	for i, p := range parts {
		in := b.to(map[string]any{"text": markup(p), "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true}})
		if i == len(parts)-1 && len(keys) > 0 {
			in["reply_markup"] = map[string]any{"inline_keyboard": keys}
		}
		err := b.call(ctx, "sendMessage", in, nil)
		if e := new(tgError); errors.As(err, &e) && e.Code == 400 { // rather without bold letters than not at all
			in["text"] = unmarked(p)
			delete(in, "parse_mode")
			err = b.call(ctx, "sendMessage", in, nil)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func split(text string, most int) (out []string) {
	for utf8.RuneCountInString(text) > most {
		r := []rune(text)
		head := string(r[:most])
		if i := strings.LastIndexByte(head, '\n'); i > len(head)/2 {
			head = head[:i]
		}
		out = append(out, head)
		text = strings.TrimLeft(text[len(head):], "\n")
	}
	return append(out, text)
}

func cut(s string, most int) string {
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most-1]) + "…"
}

var (
	mdTask = regexp.MustCompile(`\[([^\]\n]+)\]\((?:https?://[^)\s/]+)?/tasks/([0-9a-f]{8})[0-9a-f-]*[^)\s]*\)`)
	mdPage = regexp.MustCompile(`\[([^\]\n]+)\]\(/[^)\s]*\)`)
	mdLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)
	mdHead = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*$`)
	mdItem = regexp.MustCompile(`(?m)^(\s*)[-*]\s+`)
	// Code comes first in the text or not at all: marks inside it stay as they are.
	mdMark = regexp.MustCompile("(?s)```[a-z]*\n(.*?)```|`([^`\n]+)`|\\*\\*([^*\n]+)\\*\\*")
	mdTags = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
)

// markup writes the few marks that Telegram shows. Everything else in the text is only text.
func markup(s string) string {
	var out strings.Builder
	at := 0
	for _, m := range mdMark.FindAllStringSubmatchIndex(s, -1) {
		out.WriteString(mdTags.Replace(s[at:m[0]]))
		for i, tag := range []string{"pre", "code", "b"} {
			if from, to := m[2+2*i], m[3+2*i]; from >= 0 {
				out.WriteString("<" + tag + ">" + mdTags.Replace(s[from:to]) + "</" + tag + ">")
			}
		}
		at = m[1]
	}
	return out.String() + mdTags.Replace(s[at:])
}

// unmarked is the text without the marks, for when Telegram refuses them.
func unmarked(s string) string { return mdMark.ReplaceAllString(s, "$1$2$3") }

// plain turns Markdown into text for a phone. A link to a task becomes a command that opens it here.
func plain(s string) string {
	s = mdTask.ReplaceAllString(s, "$1 (/t_$2)")
	s = mdPage.ReplaceAllString(s, "$1")
	s = mdLink.ReplaceAllString(s, "$1: $2")
	s = mdHead.ReplaceAllStringFunc(s, func(h string) string {
		return "**" + strings.ReplaceAll(strings.TrimSpace(strings.TrimLeft(h, "#")), "**", "") + "**"
	})
	return strings.TrimSpace(mdItem.ReplaceAllString(s, "$1• "))
}

// reason puts the most frequent refusals into the language of the chat.
func (b *telegram) reason(s string) string {
	if !b.vi {
		return s
	}
	best, out := 0, s
	for en, vi := range map[string]string{
		"This request is already resolved":         "Yêu cầu này đã được trả lời rồi.",
		"This request was resolved at the same":    "Yêu cầu này vừa được trả lời ở nơi khác.",
		"This request expired":                     "Yêu cầu này đã hết hạn. Nhắn agent làm lại nếu bạn vẫn muốn.",
		"The machine is offline":                   "Máy đang mất kết nối nên câu trả lời chưa tới được agent.",
		"Telegram did not take the picture":        "Telegram không nhận ảnh này.",
		"The picture could not be taken":           "Chưa chụp được ảnh. Máy của bạn cần có Chrome hoặc Edge, và trang phải tải xong.",
		"The machine did not answer in time":       "Máy chưa trả lời kịp. Collector trên máy có thể là bản cũ.",
		"No machine is connected that can take":    "Chưa có máy nào kết nối để chụp ảnh. Gõ amc trong terminal trên máy của bạn.",
		"Pictures of pages need a server":          "Chỉ chụp được ảnh trang khi máy chủ chạy không cần đăng nhập (AMC_LOGIN=off).",
		"No machine is connected":                  "Chưa có máy nào kết nối. Gõ amc trong terminal trên máy của bạn.",
		"This task or session already has":         "Việc này đang chạy hoặc đang xếp hàng rồi.",
		"This directory is not below an allowed":   "Thư mục này chưa được phép cho agent làm việc.",
		"A task cannot go from":                    "Trạng thái hiện tại của task không cho làm việc này.",
		"The app can be updated only when nothing": "Còn agent đang chạy. Chờ chúng xong hoặc dừng chúng, rồi bấm cập nhật lại.",
		"An update is running already":             "Đang có một lần cập nhật chạy rồi.",
		"The machine did not answer. Is":           "Máy chưa trả lời. Collector trên máy có thể là bản cũ hoặc đang bận.",
		"This task has no conversation yet":        "Việc này chưa chạy lần nào nên chưa có agent để nhắn.",
		"This session is open in its own client":   "Phiên này đang mở ở ứng dụng khác nên không nhắn từ đây được.",
		"This conversation cannot be continued":    "Không tiếp tục được cuộc trò chuyện này. Có thể máy đang tắt chức năng chạy task.",
		"This execution cannot be cancelled":       "Không dừng được: lượt chạy đã xong hoặc đang dừng rồi.",
		"This folder is not allowed":               "Thư mục của dự án chưa được phép trên máy nào đang kết nối. Cho phép nó trong ứng dụng web.",
		"The provider is not installed":            "Công cụ AI chưa được cài trên máy này.",
		"The machine is offline.":                  "Máy đang mất kết nối.",
		"This provider does not support execution": "Công cụ AI này không chạy task được.",
		"The collector has no allowed directories": "Trên máy này chưa cho phép thư mục nào.",
		"Execution is off in the":                  "Chức năng chạy task đang tắt.",
		"This provider takes no sub-agents":        "Công cụ AI này không nhận agent phụ từ Mission Control, nên một agent làm việc. Hãy chọn solo hoặc auto.",
		"This provider cannot work in a new":       "Công cụ AI này không làm được trong Git worktree mới. Hãy tắt lựa chọn đó.",
		"This provider cannot run the assistant":   "Công cụ AI này không chạy được trợ lý.",
		"Choose a machine and a provider first":    "Task này chưa chọn máy và công cụ AI. Hãy đặt trong ứng dụng web.",
		"Every stage is completed or running":      "Mọi giai đoạn đã xong hoặc đang chạy.",
		"This task did not work on the source":     "Task này không sửa mã nguồn của Mission Control.",
		"No connected machine has the source":      "Không máy nào đang kết nối có mã nguồn của Mission Control, hoặc collector ở đó là bản cũ.",
		// changes of the permission mode
		"No agent runs now, so a change":        "Hiện không có agent nào đang chạy, nên đổi sẽ có hiệu lực từ lượt chạy sau.",
		"The run is being stopped, so a change": "Lượt chạy đang được dừng, nên đổi sẽ có hiệu lực từ lượt chạy sau.",
		"This is a conversation with the":       "Đây là cuộc trò chuyện với trợ lý. Trợ lý luôn hỏi bạn trước khi thay đổi gì.",
		"Choose a machine and a provider for":   "Hãy chọn máy và công cụ AI cho task này trước.",
		"This machine does not offer this":      "Máy này không còn công cụ AI đó.",
		"The provider does not offer this perm": "Công cụ AI không có chế độ quyền này.",
		"A change to ":                          "Đang có một lần đổi quyền chờ xác nhận. Chờ kết quả đã.",
		"Another change of the permission mode": "Đang có một lần đổi quyền chờ xác nhận. Chờ kết quả đã.",
		"The task has this permission mode":     "Task đang dùng đúng quyền này rồi.",
		"The runs of this task are changing":    "Các lượt chạy của task đang thay đổi. Thử lại.",
		"The provider did not confirm the new":  "Công cụ AI không xác nhận kịp. Chưa rõ quyền đã đổi hay chưa.",
		"The collector refused the change":      "Máy không nhận lần đổi quyền này.",
		"this provider cannot change the perm":  "Công cụ AI này không đổi được quyền khi đang chạy.",
		"this run is not active on this":        "Lượt chạy này không còn hoạt động trên máy.",
		"execution is disabled in this":         "Máy này đang tắt chức năng chạy task.",
		// plugins
		"Only an approved plugin can be":        "Plugin này cần được duyệt trước khi bật.",
		"The plugin changed after the question": "Plugin đã thay đổi từ lúc bạn xem. Hãy xem lại rồi xác nhận lần nữa.",
		"This plugin does not exist":            "Plugin này không còn nữa.",
		"This workspace does not exist":         "Workspace này không còn nữa.",
		// power actions of a machine
		"Only a person switches a machine off": "Chỉ người dùng mới được tắt máy hoặc cho máy ngủ.",
		"This machine cannot do that":          "Máy này không làm được việc đó.",
		"Its collector is too old for this":    "Collector trên máy này quá cũ, chưa làm được việc này. Hãy cập nhật trước.",
		"The owner of this machine switched":   "Chủ máy đã tắt các lệnh nguồn điện.",
		"Other tasks run on this machine now":  "Máy này đang chạy những task khác. Hãy xem lại rồi xác nhận lần nữa.",
		"Another power action is on its way":   "Máy này đang có một lệnh nguồn điện khác.",
		"It is too late to cancel":             "Đã quá muộn để huỷ.",
		"This power action is over":            "Lệnh nguồn điện này đã kết thúc.",
		"macOS did not allow it":               "macOS không cho phép. Trên máy đó, mở System Settings > Privacy & Security > Automation và cho phép System Events đối với chương trình đã chạy collector.",
		"The computer did not answer the":      "Máy chưa trả lời câu hỏi cấp quyền kịp lúc. Hãy trả lời ngay trên máy đó rồi thử lại.",
		"The time for this action was over":    "Đã quá thời gian của lệnh nên không có gì được thực hiện.",
		"The collector did not say why":        "Collector không cho biết lý do.",
	} {
		if len(en) > best && strings.HasPrefix(s, en) { // the most exact one, as a map has no order
			best, out = len(en), vi
		}
	}
	return out
}
