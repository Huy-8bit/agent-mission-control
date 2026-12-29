package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/internal/picture"
	"missioncontrol/internal/task"
	"missioncontrol/providers/contracts"
)

// The screens of the bot. A screen is one message with buttons, and a button turns the
// same message into the next screen, so the chat stays short. Each function here takes the
// message to change, or 0 for a new one. Who may press is decided before, in press.

const (
	tgShort    = 900  // of a long text, before the button that shows the rest
	tgPage     = 3000 // of one page of a long text
	tgRows     = 5    // items of one page of a list
	tgCode     = 3000 // of an action that needs a yes
	askFor     = 10 * time.Minute
	watchFor   = 30 * time.Minute
	watchPause = 5 * time.Second
)

type (
	// tgWatch is the message that shows the progress of a task and is kept up to date.
	tgWatch struct {
		message int64
		task    uuid.UUID
		until   time.Time
		next    time.Time
		text    string
		change  uuid.UUID // of the permissions; then the message waits for what became of it
	}
	// tgAsk says that the bot asked for words: for the agent of a task, or for a new task.
	tgAsk struct {
		Message int64      `json:"message"`
		At      time.Time  `json:"at"`
		From    int64      `json:"from"`
		Task    *uuid.UUID `json:"task,omitempty"`
	}
	// tgDraft is never changed in place; a new one takes its place.
	tgDraft struct {
		ID      string     `json:"id"` // in the buttons, so that those of an older draft do nothing
		Text    string     `json:"text"`
		Project *uuid.UUID `json:"project,omitempty"`
		// Provider is set as soon as a screen shows it, so what runs is what was seen.
		Provider string `json:"provider,omitempty"`
		Model    string `json:"model,omitempty"` // empty: the default of the tool
		Mode     string `json:"mode,omitempty"`  // empty: the most careful one
		Team     string `json:"team,omitempty"`  // lead or solo; empty: the server decides
	}
)

// meant says whether a message answers the question: as a reply, or as the next words of the same person.
func (a *tgAsk) meant(m *tgMessage) bool {
	if m.From.ID != 0 && m.From.ID != a.From {
		return false
	}
	if m.Reply != nil {
		return m.Reply.ID == a.Message
	}
	return time.Since(a.At) < askFor
}

// forget drops an open question, because the person went on to something else.
func (b *telegram) forget(ctx context.Context) error {
	if b.now().Ask == nil {
		return nil
	}
	return b.change(ctx, func(x *tgState) { x.Ask = nil })
}

// --- text ---

// lit keeps a text of others from being read as marks.
func lit(s string) string { return strings.NewReplacer("*", "∗", "`", "'").Replace(s) }

func strong(s string) string {
	if s = strings.Join(strings.Fields(lit(s)), " "); s == "" {
		return s
	}
	return "**" + s + "**"
}

// code shows a text exactly, on lines of its own.
func code(s string) string {
	return "```\n" + strings.ReplaceAll(s, "```", "`\u200b`\u200b`") + "\n```"
}

// exactly shows what somebody is asked to allow, and says so if a part is missing.
func (b *telegram) exactly(action string) string {
	out := code(cut(action, tgCode))
	if n := utf8.RuneCountInString(action) - tgCode; n > 0 {
		out += "\n⚠️ " + b.say("Còn %d ký tự không hiện ở đây. Xem đủ trong ứng dụng web trước khi cho phép.", "%d more characters are not shown. See all of it in the web app before you allow it.", n)
	}
	return out
}

// span is a length of time in the largest unit.
func (b *telegram) span(d time.Duration) string {
	switch {
	case d < time.Minute:
		return b.say("dưới 1 phút", "under 1 min")
	case d < time.Hour:
		return b.say("%d phút", "%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return b.say("%d giờ", "%d h", int(d.Hours()))
	}
	return b.say("%d ngày", "%d days", int(d.Hours()/24))
}

// leaves cuts a long text into pages. Code that goes on over a border is closed and opened again.
func leaves(text string, most int) []string {
	out := split(text, most)
	open := false
	for i, p := range out {
		if open {
			p = "```\n" + p
		}
		if open = strings.Count(p, "```")%2 == 1; open {
			p += "\n```"
		}
		out[i] = p
	}
	return out
}

// brief shows the beginning of a long text and a button for all of it.
func (b *telegram) brief(text, more string) (string, [][]tgButton) {
	if utf8.RuneCountInString(text) <= tgShort*3/2 {
		return text, nil
	}
	return leaves(text, tgShort)[0] + "\n…", [][]tgButton{{{"📖 " + b.say("Xem thêm", "Show more"), more}}}
}

// --- sending ---

// put shows a screen in the given message, or in a new one. It returns the message that has it.
func (b *telegram) put(ctx context.Context, at int64, text string, keys [][]tgButton) (int64, error) {
	if keys == nil {
		keys = [][]tgButton{}
	}
	return b.deliver(ctx, at, text, map[string]any{"inline_keyboard": keys})
}

func (b *telegram) deliver(ctx context.Context, at int64, text string, under any) (int64, error) {
	in := map[string]any{"text": markup(text), "parse_mode": "HTML", "link_preview_options": map[string]any{"is_disabled": true}, "reply_markup": under}
	method := "sendMessage"
	if at != 0 {
		method = "editMessageText"
		in["chat_id"], in["message_id"] = b.home(), at
	} else {
		in = b.to(in)
	}
	for try := 0; ; try++ {
		var err error
		if at != 0 {
			err = b.call(ctx, method, in, nil)
		} else {
			var m tgMessage
			if err = b.call(ctx, method, in, &m); err == nil {
				return m.ID, nil
			}
		}
		e := new(tgError)
		switch {
		case err == nil:
			return at, nil
		case !errors.As(err, &e) || e.Code != 400:
			return at, err
		case at != 0 && strings.Contains(e.Description, "not modified"):
			return at, nil
		case try == 0 && strings.Contains(e.Description, "parse"): // rather without bold letters than not at all
			in["text"] = unmarked(text)
			delete(in, "parse_mode")
		case at != 0: // too old to change, or deleted
			return b.deliver(ctx, 0, text, under)
		default:
			return 0, err
		}
	}
}

func (b *telegram) show(ctx context.Context, id uuid.UUID) error { return b.card(ctx, 0, id, "") }

// --- which screen ---

// screen carries out a button of this file. It reports false for the others.
func (b *telegram) screen(ctx context.Context, verb, rest string, m *tgMessage) (bool, error) {
	if verb != "N" && verb != "D" && verb != "M" {
		if err := b.forget(ctx); err != nil {
			return true, err
		}
	}
	arg, tail, _ := strings.Cut(rest, ":")
	page, _ := strconv.Atoi(first(tail, "0"))
	switch verb {
	case "m":
		return true, b.menu(ctx, m.ID)
	case "H":
		return true, b.help(ctx, m.ID)
	case "l":
		return true, b.list(ctx, m.ID, arg, page)
	case "i":
		page, _ = strconv.Atoi(first(arg, "0"))
		return true, b.inbox(ctx, m.ID, page)
	case "G":
		return true, b.usage(ctx, m.ID)
	case "j", "J", "S": // a power action
		id, err := uuid.Parse(arg)
		switch {
		case verb == "S":
			return true, b.powerDo(ctx, m.ID, arg)
		case verb == "J":
			if id, err = uuid.Parse(tail); err != nil {
				return true, nil
			}
			return true, b.powerAsk(ctx, m.ID, id, arg, "")
		case verb == "j" && arg == "":
			return true, b.computers(ctx, m.ID, page)
		case err != nil:
			return true, nil
		case tail == "no":
			if err := b.change(ctx, func(x *tgState) { x.Power = nil }); err != nil {
				return true, err
			}
			return true, b.computer(ctx, m.ID, id, "👌 "+b.say("Không làm gì cả.", "Nothing was done."))
		}
		return true, b.computer(ctx, m.ID, id, "")
	case "B", "b", "T", "Y": // a plugin
		return true, b.plugScreen(ctx, m.ID, verb, arg, tail)
	case "P":
		if picture.IsPage(arg) {
			return true, b.photograph(ctx, arg)
		}
		return true, b.pages(ctx, m.ID)
	case "k":
		if err := b.change(ctx, func(x *tgState) { x.leave() }); err != nil {
			return true, err
		}
		return true, b.send(ctx, "💬 "+b.say("Đã mở cuộc trò chuyện mới. Bạn muốn làm gì?", "A new conversation. What do you want to do?"), nil)
	case "o", "a":
		return true, b.permit(ctx, m.ID, verb, arg, tail)
	case "N":
		return true, b.compose(ctx, m, "")
	case "D":
		return true, b.draft(ctx, m, arg, tail)
	}
	id, err := uuid.Parse(arg)
	if err != nil {
		return false, nil
	}
	switch verb {
	case "t":
		return true, b.card(ctx, m.ID, id, "")
	case "w":
		return true, b.progress(ctx, m.ID, id)
	case "r":
		return true, b.result(ctx, m.ID, id, -1)
	case "R":
		return true, b.result(ctx, m.ID, id, page)
	case "A":
		return true, b.answer(ctx, m.ID, id, page)
	case "M":
		x, err := b.read(ctx, id)
		if err != nil {
			return true, err
		}
		return true, b.question(ctx, m, &id, "✍️ "+b.say("Viết tin cho agent của việc:", "Write to the agent of:")+"\n"+strong(x.Title)+b.footer(id))
	case "v":
		return true, b.permissions(ctx, m.ID, id, "")
	case "z":
		c, err := b.readChange(ctx, id)
		if err != nil {
			return true, err
		}
		return true, b.changed(ctx, m.ID, c)
	case "d":
		return true, b.approval(ctx, m.ID, id, "")
	case "y", "n":
		return true, b.decided(ctx, m.ID, id, verb == "y", tail)
	case "c", "g", "e", "s":
		return true, b.act(ctx, m.ID, verb, id)
	}
	return false, nil
}

func (b *telegram) back(text, data string) []tgButton { return []tgButton{{"⬅️ " + text, data}} }

// pager is the row that turns pages, or nothing.
func pager(at, of int, data func(int) string) []tgButton {
	var row []tgButton
	if at > 0 {
		row = append(row, tgButton{"◀️", data(at - 1)})
	}
	if of > 1 {
		row = append(row, tgButton{fmt.Sprintf("%d/%d", at+1, of), "-"})
	}
	if at < of-1 {
		row = append(row, tgButton{"▶️", data(at + 1)})
	}
	return row
}

// grid leaves out empty rows.
func grid(rows ...[]tgButton) [][]tgButton {
	return slices.DeleteFunc(rows, func(r []tgButton) bool { return len(r) == 0 })
}

// --- menu, help, pages ---

func (b *telegram) menu(ctx context.Context, at int64) error {
	need, run, err := b.counts(ctx)
	if err != nil {
		return err
	}
	text := "🛠 **Mission Control**\n\n🟡 " + b.say("Đang chờ bạn: %d", "Needs you: %d", need) + "\n🔵 " + b.say("Đang chạy: %d", "Running: %d", run) +
		"\n\n" + b.say("Bấm nút, hoặc cứ nhắn để hỏi và giao việc.", "Press a button, or just write.")
	_, err = b.put(ctx, at, text, [][]tgButton{
		{{"📋 " + b.say("Công việc", "Tasks"), "l:" + listOpen}, {"📥 " + b.say("Hộp thư", "Inbox"), "i:0"}},
		{{"➕ " + b.say("Task mới", "New task"), "N:"}, {"🖼 " + b.say("Ảnh trang", "Picture"), "P:"}},
		{{"💬 " + b.say("Trò chuyện mới", "New chat"), "k:"}, {"⬆️ " + b.say("Bản mới", "Update"), "u:" + uuid.Nil.String()}},
		{{"📊 " + b.say("Hạn mức", "Usage"), "G:"}, {"💻 " + b.say("Máy tính", "Computers"), "j:"}},
		{{"🧩 " + b.say("Plugin", "Plugins"), "B:"}, {"❓ " + b.say("Cách dùng", "Help"), "H:"}},
	})
	return err
}

func (b *telegram) help(ctx context.Context, at int64) error {
	text := b.say(`**Tôi là trợ lý của Mission Control.**

💬 Cứ nhắn để hỏi hoặc giao việc. Trước khi thay đổi gì, tôi hỏi bạn bằng nút.
↩️ Trả lời (reply) tin của một task để nhắn cho agent của nó.

📋 /tasks: việc đang chạy, đang chờ; dừng, chạy tiếp, xem kết quả, đổi quyền
📥 /inbox: việc cần bạn, duyệt quyền
📊 /usage: hạn mức của gói, đã dùng và còn lại
💻 /may: máy tính đang chạy gì; cho ngủ, khởi động lại, tắt máy
🧩 /plugins: plugin đang có, bật hoặc tắt
➕ /giao: tạo task, chọn dự án và quyền bằng nút
🖼 /anh: ảnh trang Hôm nay (có dữ liệu thật)
💬 /moi: cuộc trò chuyện mới
🛠 /nangcap <yêu cầu>: sửa chính Mission Control
⬆️ /capnhat: xem và cài bản mới

Trong kênh, chỉ cần đăng bài. Trong nhóm, bot thường chỉ thấy lệnh bắt đầu bằng / và tin trả lời cho bot. Dùng /hoi <câu hỏi>, hoặc tắt Group Privacy trong BotFather rồi thêm bot lại vào nhóm.`,
		`**I am the assistant of Mission Control.**

💬 Just write to ask something or to give work. Before I change anything, I ask you with buttons.
↩️ Reply to the message of a task to write to its agent.

📋 /tasks: what runs and waits; stop, continue, see the result, change the permissions
📥 /inbox: what needs you, permissions
📊 /usage: limits of the plan, used and left
💻 /may: what runs on the computers; sleep, restart, shut down
🧩 /plugins: the plugins; switch one on or off
➕ /giao: new task, with buttons for the project and the permissions
🖼 /anh: a picture of the overview (real data)
💬 /moi: new conversation
🛠 /nangcap <request>: change Mission Control itself
⬆️ /capnhat: see and install the new version

In a channel just post. In a group a bot usually sees only commands and replies to it. Use /hoi <question>, or turn off Group Privacy in BotFather and add the bot again.`)
	if home := b.home(); home > 0 { // the last paragraph is about channels and groups
		text = text[:strings.LastIndex(text, "\n\n")]
		if home != b.chat {
			text += "\n" + b.say("📣 /kenh: đưa bot về chat cũ", "📣 /kenh: bring the bot back to the old chat")
		}
	}
	_, err := b.put(ctx, at, text, [][]tgButton{b.back(b.say("Bảng nút", "Menu"), "m:")})
	return err
}

func (b *telegram) pages(ctx context.Context, at int64) error {
	var keys [][]tgButton
	for i, p := range picture.Pages {
		if i%2 == 0 {
			keys = append(keys, nil)
		}
		keys[len(keys)-1] = append(keys[len(keys)-1], tgButton{b.pageName(p), "P:" + p})
	}
	_, err := b.put(ctx, at, "🖼 "+b.say("Chụp trang nào? Ảnh có dữ liệu thật.", "Which page? The picture shows real data."), append(keys, b.back(b.say("Bảng nút", "Menu"), "m:")))
	return err
}

// --- list of tasks ---

const (
	listOpen   = "open"
	listReady  = "ready"
	listRecent = "recent"
)

// tgTasks gives the columns that the views of the task list use, so that the bot and the web app count the same.
const tgTasks = ` FROM (SELECT id, title, status, origin, project_id, ` + needsPerson + ` AS needs_person, status_at, last_activity_at, archived_at IS NOT NULL AS archived, confirmed_at IS NOT NULL AS confirmed
 FROM tasks WHERE merged_into IS NULL AND stage IS NULL AND NOT assistant) x`

func (b *telegram) counts(ctx context.Context) (need, run int, err error) {
	err = b.s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE `+viewWaiting+`), count(*) FILTER (WHERE `+viewRunning+`)`+tgTasks).Scan(&need, &run)
	return need, run, err
}

func (b *telegram) list(ctx context.Context, at int64, view string, page int) error {
	cond, ok := map[string]string{listOpen: `((` + viewWaiting + `) OR (` + viewRunning + `))`, listReady: `NOT archived AND ` + known + ` AND NOT needs_person AND status IN ('DRAFT', 'READY')`, listRecent: viewRecent}[view]
	if !ok {
		view = listOpen
		return b.list(ctx, at, view, 0)
	}
	need, run, err := b.counts(ctx)
	if err != nil {
		return err
	}
	var total int
	if err := b.s.pool.QueryRow(ctx, `SELECT count(*)`+tgTasks+` WHERE `+cond).Scan(&total); err != nil {
		return err
	}
	of := max(1, (total+tgRows-1)/tgRows)
	page = min(max(page, 0), of-1)
	rows, err := b.s.pool.Query(ctx, `SELECT id, title, status, needs_person, (SELECT name FROM projects p WHERE p.id = x.project_id), status_at`+tgTasks+` WHERE `+cond+
		` ORDER BY needs_person DESC, last_activity_at DESC, id LIMIT $1 OFFSET $2`, tgRows, page*tgRows)
	if err != nil {
		return err
	}
	type row struct {
		ID      uuid.UUID
		Title   string
		Status  string
		Needs   bool
		Project *string
		At      time.Time
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return err
	}
	var t strings.Builder
	t.WriteString("📋 " + strong(b.say("Công việc", "Tasks")) + "\n🟡 " + b.say("Đang chờ bạn: %d", "Needs you: %d", need) + " · 🔵 " + b.say("Đang chạy: %d", "Running: %d", run) + "\n")
	var numbers []tgButton
	for i, x := range l {
		icon, state := b.status(task.Status(x.Status))
		if x.Needs {
			icon = "🟡"
		}
		n := page*tgRows + i + 1
		fmt.Fprintf(&t, "\n%d. %s %s\n      %s · %s", n, icon, strong(cut(x.Title, 80)), state, b.span(time.Since(x.At)))
		if x.Project != nil {
			t.WriteString(" · " + lit(cut(*x.Project, 30)))
		}
		numbers = append(numbers, tgButton{fmt.Sprintf("%d %s", n, icon), "t:" + x.ID.String()})
	}
	if len(l) == 0 {
		t.WriteString("\n" + b.say("Không có việc nào ở đây.", "Nothing here."))
	}
	tab := func(name, text string) tgButton {
		if name == view {
			text = "· " + text + " ·"
		}
		return tgButton{text, "l:" + name}
	}
	_, err = b.put(ctx, at, t.String(), grid(numbers, pager(page, of, func(n int) string { return fmt.Sprintf("l:%s:%d", view, n) }),
		[]tgButton{tab(listOpen, b.say("Đang mở", "Open")), tab(listReady, b.say("Chưa chạy", "Not run")), tab(listRecent, b.say("Gần đây", "Recent"))},
		[]tgButton{{"➕ " + b.say("Task mới", "New task"), "N:"}, {"🔄 " + b.say("Làm mới", "Refresh"), fmt.Sprintf("l:%s:%d", view, page)}, {"🏠", "m:"}}))
	return err
}

// --- inbox and permissions ---

var tgKinds = map[string][3]string{
	"approval": {"🔐", "xin phép", "asks for permission"}, "question": {"❓", "hỏi bạn", "asks you"}, "review": {"🟡", "có kết quả, chờ bạn duyệt", "result to review"},
	"failed": {"🔴", "bị lỗi", "failed"}, "interrupted": {"🔴", "bị ngắt giữa chừng", "was interrupted"}, "blocked": {"⛔️", "bị chặn", "is blocked"},
	"message_failed": {"✉️", "tin nhắn chưa gửi được", "message not sent"}, "file_failed": {"📎", "tệp chưa tới agent", "file not delivered"},
	"machine_offline": {"🔌", "máy mất kết nối", "machine offline"}, "provider_problem": {"🔑", "công cụ AI chưa đăng nhập", "AI tool not signed in"},
}

// inbox lists by the same rules as the inbox of the web app.
func (b *telegram) inbox(ctx context.Context, at int64, page int) error {
	type row struct {
		Task     *uuid.UUID
		Title    string
		Kind     string
		Approval *uuid.UUID
		At       time.Time
	}
	rows, err := b.s.pool.Query(ctx, inboxSQL+`SELECT i.task_id, coalesce(i.task_title, i.title, ''), i.kind, CASE WHEN i.state = 'PENDING' THEN i.approval_id END, i.at FROM i WHERE i.kind <> 'result'
 AND NOT EXISTS (SELECT 1 FROM inbox_dismissed d WHERE d.key = i.key) AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.id = i.task_id AND t.assistant) ORDER BY i.o, i.at DESC, i.key LIMIT 200`)
	if err != nil {
		return err
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return err
	}
	of := max(1, (len(l)+tgRows-1)/tgRows)
	page = min(max(page, 0), of-1)
	var t strings.Builder
	t.WriteString("📥 " + strong(b.say("Đang chờ bạn: %d", "Needs you: %d", len(l))) + "\n")
	var numbers []tgButton
	for i, x := range l[page*tgRows : min(len(l), (page+1)*tgRows)] {
		k, ok := tgKinds[x.Kind]
		if !ok {
			k = [3]string{"🟡", x.Kind, x.Kind}
		}
		n := page*tgRows + i + 1
		fmt.Fprintf(&t, "\n%d. %s %s\n      %s · %s", n, k[0], strong(cut(x.Title, 80)), b.say(k[1], k[2]), b.span(time.Since(x.At)))
		switch {
		case x.Approval != nil:
			numbers = append(numbers, tgButton{fmt.Sprintf("%d %s", n, k[0]), "d:" + x.Approval.String()})
		case x.Task != nil:
			numbers = append(numbers, tgButton{fmt.Sprintf("%d %s", n, k[0]), "t:" + x.Task.String()})
		}
	}
	if len(l) == 0 {
		t.WriteString("\n✨ " + b.say("Không có gì cần bạn.", "Nothing needs you."))
	}
	_, err = b.put(ctx, at, t.String(), grid(numbers, pager(page, of, func(n int) string { return fmt.Sprintf("i:%d", n) }),
		[]tgButton{{"📋 " + b.say("Công việc", "Tasks"), "l:" + listOpen}, {"🔄 " + b.say("Làm mới", "Refresh"), fmt.Sprintf("i:%d", page)}, {"🏠", "m:"}}))
	return err
}

func (b *telegram) decide(id uuid.UUID) [][]tgButton {
	return [][]tgButton{{{"✅ " + b.say("Cho phép", "Allow"), "y:" + id.String()}, {"⛔️ " + b.say("Từ chối", "Refuse"), "n:" + id.String()}}}
}

type tgApproval struct {
	Tool, Action, Title string
	Open                bool
	Mine                bool // of the assistant
	Withdrawn           bool // taken back, as the permission mode changed
	Input               map[string]any
	Run                 uuid.UUID // that asks
}

func (b *telegram) readApproval(ctx context.Context, id uuid.UUID) (x tgApproval, err error) {
	err = b.s.pool.QueryRow(ctx, `SELECT v.tool_name, coalesce(v.action, ''), coalesce(v.task_title, ''), v.status = 'PENDING' AND v.decidable, coalesce(t.assistant, false), v.input, v.status = $2, coalesce(v.execution_id, $3) FROM v_approvals v LEFT JOIN tasks t ON t.id = v.task_id WHERE v.id = $1`, id, event.ApprovalWithdrawn, uuid.Nil).
		Scan(&x.Tool, &x.Action, &x.Title, &x.Open, &x.Mine, &x.Input, &x.Withdrawn, &x.Run)
	return x, err
}

// chosen names who would do a task that the assistant asks to create. The action of the
// request holds only the description, so without this the person cannot see it.
func (b *telegram) chosen(tool string, input map[string]any) string {
	if tool != "mcp__mission-control__create_task" {
		return ""
	}
	var s string
	for _, f := range [][3]string{{"provider", "Công cụ AI", "AI tool"}, {"model", "Model", "Model"}, {"permission_mode", "Quyền", "Permissions"}} {
		if v, _ := input[f[0]].(string); v != "" {
			s += b.say(f[1], f[2]) + ": " + strong(cut(v, 80)) + "\n"
		}
	}
	return s
}

// approval shows what exactly an agent wants to do.
func (b *telegram) approval(ctx context.Context, at int64, id uuid.UUID, note string) error {
	x, err := b.readApproval(ctx, id)
	if err != nil {
		return err
	}
	what, err := b.wanted(ctx, x)
	if err != nil {
		return err
	}
	text, keys := note+"🔐 "+b.say("Xin phép dùng %s", "Asks to use %s", strong(x.Tool))+"\n"+lit(cut(x.Title, 90))+"\n\n"+what, [][]tgButton{}
	if x.Open {
		keys = b.decideOn(id, x)
	} else if x.Withdrawn {
		text += "\n" + b.withdrawn()
	} else {
		text += "\n" + b.say("Không trả lời được ở đây nữa: đã có câu trả lời hoặc đã hết hạn.", "It cannot be answered here any more: it is resolved or expired.")
	}
	_, err = b.put(ctx, at, text, append(keys, b.back(b.say("Hộp thư", "Inbox"), "i:0")))
	return err
}

func (b *telegram) decided(ctx context.Context, at int64, id uuid.UUID, yes bool, stamp string) error {
	x, err := b.readApproval(ctx, id)
	if err != nil {
		return err
	}
	what := code(cut(strings.TrimPrefix(x.Action, "mcp__mission-control__"), 200))
	if x.power() {
		if yes && x.Open && !freshYes(stamp) {
			return b.approval(ctx, at, id, "⌛️ "+b.say("Tin này đã cũ nên lần bấm vừa rồi không được tính. Xem lại và bấm lần nữa nếu vẫn muốn.", "This message was old, so the press did not count. Look again, and press once more if you still want it.")+"\n\n")
		}
		if what, _, err = b.powerLine(ctx, x.Input); err != nil {
			return err
		}
	} else if x.plugs() {
		if line, _, err := b.plugWanted(ctx, x.Input); err != nil {
			return err
		} else if line != "" {
			what = line
		}
	} else if x.changes() != "" {
		what = first(b.changeLine(ctx, x), what)
	}
	line, in := "✅ "+strong(b.say("Đã cho phép", "Allowed")), "approve"
	if !yes {
		line, in = "⛔️ "+strong(b.say("Đã từ chối", "Refused")), "reject"
	}
	if err := b.s.actAs(ctx, "Telegram", b.s.decideApproval, "POST", id, map[string]any{"decision": in}, nil); err != nil {
		e := new(apiError)
		if !errors.As(err, &e) {
			return err
		}
		line = "⚠️ " + b.reason(e.Message)
		if now, err := b.readApproval(ctx, id); err != nil {
			return err
		} else if now.Withdrawn {
			line = b.withdrawn()
		}
	}
	text, keys := line+" · "+lit(x.Tool)+"\n"+lit(cut(x.Title, 90)), [][]tgButton{b.back(b.say("Hộp thư", "Inbox"), "i:0")}
	if x.Mine { // the title is only the first question of the conversation
		text, keys = line, nil
	}
	_, err = b.put(ctx, at, text+"\n"+what, keys)
	return err
}

func (b *telegram) withdrawn() string {
	return "↩️ " + b.say("Yêu cầu này đã được thu lại vì quyền của task đã đổi. Agent sẽ hỏi lại nếu cần.", "This request was taken back because the permission mode changed. The agent asks again if needed.")
}

// --- one task ---

type tgView struct {
	ID        uuid.UUID
	Title     string
	Status    string
	Reason    *string
	Result    *string
	Error     *string
	Assistant bool
	Updates   bool
	At        time.Time
	Project   *string
	Mode      *string
	Runnable  bool       // a machine and a provider are chosen
	Ran       bool       // at least once
	Staged    bool       // it works in stages
	Run       *uuid.UUID // the active run, of the task or of a stage
	Started   *time.Time
	CanStop   bool
	Review    uuid.UUID // what a yes of the person completes: the task or a stage of it
	Talk      uuid.UUID // what has the conversation: the task or the last stage that ran
	Approval  *uuid.UUID
	Listens   bool // the provider takes messages, now or as a new run
}

func (b *telegram) read(ctx context.Context, id uuid.UUID) (x tgView, err error) {
	err = b.s.pool.QueryRow(ctx, `WITH own AS (SELECT c.* FROM tasks c WHERE c.id = $1 OR c.parent_task_id = $1 AND c.stage IS NOT NULL),
 wait AS (SELECT id, result FROM own WHERE id <> $1 AND status = 'WAITING_FOR_USER' ORDER BY (stage ->> 'index')::int LIMIT 1),
 run AS (SELECT e.id, e.started_at, e.can_cancel FROM v_executions e WHERE e.task_id IN (SELECT id FROM own) AND e.status IN ('QUEUED', 'DISPATCHED', 'RUNNING') ORDER BY (e.status = 'QUEUED'), e.requested_at LIMIT 1)
SELECT t.id, t.title, t.status, t.status_reason, coalesce(nullif(t.result, ''), (SELECT result FROM wait)), t.error, t.assistant, `+changesApp+`, t.status_at, (SELECT name FROM projects p WHERE p.id = t.project_id),
 (SELECT e.config ->> 'permission_mode' FROM executions e WHERE e.task_id IN (SELECT id FROM own) ORDER BY e.requested_at DESC LIMIT 1),
 t.workflow IS NOT NULL OR coalesce(t.exec_config ->> 'provider', '') <> '' AND t.exec_config ->> 'machine_id' IS NOT NULL,
 EXISTS (SELECT 1 FROM executions e WHERE e.task_id IN (SELECT id FROM own)), t.workflow IS NOT NULL,
 (SELECT id FROM run), (SELECT started_at FROM run), coalesce((SELECT can_cancel FROM run), false), coalesce((SELECT id FROM wait), t.id),
 coalesce((SELECT e.task_id FROM executions e WHERE t.workflow IS NOT NULL AND e.task_id IN (SELECT id FROM own) ORDER BY (e.status IN ('DISPATCHED', 'RUNNING')) DESC, e.started_at DESC NULLS LAST LIMIT 1), t.id),
 (SELECT v.id FROM v_approvals v WHERE v.task_id IN (SELECT id FROM own) AND v.status = 'PENDING' AND v.decidable ORDER BY v.requested_at LIMIT 1),
 coalesce((SELECT 'unsupported' <> ANY(ARRAY[coalesce(p.descriptor #>> '{capabilities,session_resume,level}', 'unsupported'), coalesce(p.descriptor #>> '{capabilities,live_messages,level}', 'unsupported')])
  FROM executions e JOIN machine_providers p ON p.machine_id = e.machine_id AND p.provider = e.provider WHERE e.task_id IN (SELECT id FROM own) ORDER BY e.requested_at DESC LIMIT 1), false)
FROM tasks t WHERE t.id = $1 AND t.merged_into IS NULL`, id).
		Scan(&x.ID, &x.Title, &x.Status, &x.Reason, &x.Result, &x.Error, &x.Assistant, &x.Updates, &x.At, &x.Project, &x.Mode, &x.Runnable, &x.Ran, &x.Staged,
			&x.Run, &x.Started, &x.CanStop, &x.Review, &x.Talk, &x.Approval, &x.Listens)
	return x, err
}

func (b *telegram) status(s task.Status) (icon, text string) {
	switch s {
	case task.WaitingForUser:
		return "🟡", b.say("Có kết quả, chờ bạn duyệt", "Result to review")
	case task.WaitingForApproval:
		return "🔐", b.say("Chờ bạn cho phép", "Waits for your permission")
	case task.Blocked:
		return "🟡", b.say("Đang chờ bạn hoặc đang chờ việc khác", "Needs you or waits for another task")
	case task.Queued:
		return "🔵", b.say("Đang xếp hàng", "Waits in the queue")
	case task.Running, task.Planning, task.WaitingForAgent, task.Retrying:
		return "🔵", b.say("Đang chạy", "Running")
	case task.Failed:
		return "🔴", b.say("Lỗi", "Error")
	case task.Interrupted:
		return "🔴", b.say("Bị dừng giữa chừng", "Interrupted")
	case task.Completed:
		return "🟢", b.say("Xong", "Done")
	case task.Ready, task.Draft:
		return "⚪️", b.say("Chưa bắt đầu", "Not started")
	case task.Cancelled:
		return "⚪️", b.say("Đã huỷ", "Cancelled")
	}
	return "⚪️", b.say("Chưa rõ", "Unclear")
}

func (b *telegram) headline(x tgView) string {
	icon, text := b.status(task.Status(x.Status))
	return icon + " " + text + "\n" + strong(x.Title)
}

// footer ends a message about a task. An answer to such a message goes to the agent.
func (b *telegram) footer(id uuid.UUID) string {
	return "\n\n↩️ " + b.say("Trả lời tin này để nhắn cho agent", "Reply to write to the agent") + " · /t_" + id.String()[:8]
}

func (b *telegram) buttons(x tgView) [][]tgButton {
	id, idle := x.ID.String(), x.Run == nil
	var ask, look, next, tool []tgButton
	if x.Approval != nil {
		ask = append(ask, tgButton{"🔐 " + b.say("Xem việc xin phép", "See the permission"), "d:" + x.Approval.String()})
	}
	if x.Ran {
		look = append(look, tgButton{"📊 " + b.say("Tiến độ", "Progress"), "w:" + id})
	}
	if idle && (deref(x.Result) != "" || deref(x.Error) != "" || x.Ran && deref(x.Reason) != "") {
		look = append(look, tgButton{"📄 " + b.say("Xem kết quả", "See the result"), "r:" + id})
	}
	if x.CanStop {
		look = append(look, tgButton{"⏹ " + b.say("Dừng", "Stop"), "s:" + x.Run.String()})
	}
	switch s := task.Status(x.Status); {
	case s == task.WaitingForUser:
		next = append(next, tgButton{"✅ " + b.say("Duyệt, xong việc", "Approve"), "c:" + id})
	case idle && x.Ran && (s == task.Failed || s == task.Interrupted || s == task.Cancelled):
		label := b.say("Chạy tiếp", "Continue")
		if !x.Listens && !x.Staged {
			label = b.say("Chạy lại", "Run again")
		}
		next = append(next, tgButton{"▶️ " + label, "g:" + id})
	case idle && x.Runnable && (s == task.Ready || s == task.Draft):
		next = append(next, tgButton{"▶️ " + b.say("Chạy", "Run"), "e:" + id})
	}
	if x.Listens {
		next = append(next, tgButton{"✍️ " + b.say("Nhắn agent", "Write to it"), "M:" + id})
	}
	if x.Updates && idle && (x.Status == string(task.WaitingForUser) || x.Status == string(task.Completed)) {
		tool = append(tool, tgButton{"⬆️ " + b.say("Cập nhật tool", "Install"), "u:" + id})
	}
	return grid(ask, look, next, tool)
}

// card shows one task. The note says what has just happened.
func (b *telegram) card(ctx context.Context, at int64, id uuid.UUID, note string) error {
	text, keys, err := b.cardOf(ctx, id, note)
	if err != nil {
		return err
	}
	_, err = b.put(ctx, at, text, keys)
	return err
}

func (b *telegram) cardOf(ctx context.Context, id uuid.UUID, note string) (string, [][]tgButton, error) {
	x, err := b.read(ctx, id)
	if err != nil {
		return "", nil, err
	}
	perm, err := b.s.permissionOf(ctx, id)
	if err != nil {
		return "", nil, err
	}
	keys := b.buttons(x)
	if perm != nil && len(perm.Modes) > 1 {
		keys = append(keys, []tgButton{{"🛡 " + b.say("Đổi quyền", "Permissions"), "v:" + id.String()}})
	}
	if note != "" {
		note += "\n\n"
	}
	since := x.At
	if x.Run != nil && x.Started != nil {
		since = *x.Started
	}
	facts := []string{"⏱ " + b.span(time.Since(since))}
	if x.Project != nil {
		facts = append(facts, "📁 "+lit(cut(*x.Project, 40)))
	}
	if m := deref(x.Mode); m != "" {
		facts = append(facts, "🛡 "+lit(b.modeName(ctx, m)))
	}
	return note + b.headline(x) + "\n\n" + strings.Join(facts, " · ") + b.footer(id),
		append(keys, []tgButton{{"⬅️ " + b.say("Công việc", "Tasks"), "l:" + listOpen}, {"🔄 " + b.say("Làm mới", "Refresh"), "t:" + id.String()}}), nil
}

// act changes a task and shows it again.
func (b *telegram) act(ctx context.Context, at int64, verb string, id uuid.UUID) error {
	note := ""
	run := id
	if verb == "s" { // the button names the run, so that it never stops a later one
		if err := b.s.pool.QueryRow(ctx, `SELECT `+workOf+` FROM executions e JOIN tasks x ON x.id = e.task_id WHERE e.id = $1`, run).Scan(&id); err != nil {
			return err
		}
	}
	x, err := b.read(ctx, id)
	if err != nil {
		return err
	}
	switch verb {
	case "c":
		if err := b.s.actAs(ctx, "Telegram", b.s.setTaskStatus, "POST", x.Review, map[string]any{"status": "COMPLETED"}, nil); err != nil {
			return err
		}
		note = "🟢 " + b.say("Bạn đã duyệt", "You approved it")
	case "s":
		if err := b.s.actAs(ctx, "Telegram", b.s.cancelExecution, "POST", run, nil, nil); err != nil {
			return err
		}
		note = "⏹ " + b.say("Đã yêu cầu dừng", "Asked to stop")
	case "g", "e":
		if x.Run != nil {
			break // pressed twice
		}
		c := channel{Mechanism: viaNone}
		if verb == "g" && !x.Staged {
			if c, err = b.s.channelTo(ctx, &id, nil, nil); err != nil {
				return err
			}
		}
		if c.Mechanism == viaNone { // nothing to go on with, so it starts again
			err = b.s.actAs(ctx, "Telegram", b.s.runTask, "POST", id, nil, nil)
			note = "🔵 " + b.say("Đã cho chạy", "Started")
		} else {
			err = b.s.actAs(ctx, "Telegram", b.s.sendMessage, "POST", id, map[string]any{"text": b.say("Hãy làm tiếp từ chỗ đang dở.", "Go on from where you stopped.")}, nil)
			note = "🔵 " + b.say("Đang chạy tiếp", "It goes on")
		}
		if err != nil {
			return err
		}
	}
	return b.card(ctx, at, id, note)
}

// result shows how a task ended: the beginning (page -1), or one page of all.
func (b *telegram) result(ctx context.Context, at int64, id uuid.UUID, page int) error {
	x, err := b.read(ctx, id)
	if err != nil {
		return err
	}
	text := first(deref(x.Result), deref(x.Error), deref(x.Reason))
	if x.Status == string(task.Failed) || x.Status == string(task.Interrupted) {
		text = first(strings.TrimSpace(deref(x.Reason)+"\n"+deref(x.Error)), text)
	}
	text = first(plain(text), b.say("Lượt chạy không để lại kết quả bằng chữ.", "The run left no written result."))
	var keys [][]tgButton
	if page < 0 {
		text, keys = b.brief(text, "R:"+id.String()+":0")
		if x.Status == string(task.WaitingForUser) {
			row := []tgButton{{"✅ " + b.say("Duyệt, xong việc", "Approve"), "c:" + id.String()}}
			if x.Listens {
				row = append(row, tgButton{"✍️ " + b.say("Nhắn agent", "Write to it"), "M:" + id.String()})
			}
			keys = append(keys, row)
		}
		keys = append(keys, b.back(b.say("Về task", "The task"), "t:"+id.String()))
	} else {
		text, keys = b.leaf(text, page, "R:"+id.String())
		keys = append(keys, b.back(b.say("Thu gọn", "Less"), "r:"+id.String()))
	}
	_, err = b.put(ctx, at, "📄 "+strong(x.Title)+"\n\n"+text+b.footer(id), keys)
	return err
}

func (b *telegram) leaf(text string, page int, data string) (string, [][]tgButton) {
	l := leaves(text, tgPage)
	page = min(max(page, 0), len(l)-1)
	return l[page], grid(pager(page, len(l), func(n int) string { return fmt.Sprintf("%s:%d", data, n) }))
}

// answer shows one page of a long answer of the assistant.
func (b *telegram) answer(ctx context.Context, at int64, run uuid.UUID, page int) error {
	var text string
	if err := b.s.pool.QueryRow(ctx, `SELECT coalesce(e.result, '') FROM executions e JOIN tasks t ON t.id = e.task_id WHERE e.id = $1 AND t.assistant`, run).Scan(&text); err != nil {
		return err
	}
	text, keys := b.leaf(first(plain(text), "✅"), page, "A:"+run.String())
	_, err := b.put(ctx, at, text, keys)
	return err
}

// --- progress ---

var tgSteps = map[string]string{"read": "📖", "edited": "✏️", "searched": "🔎", "delegated": "🤖", "tested": "🧪", "ran": "💻", "tool": "🔧"}

// progress shows the last steps of a task, and keeps the message up to date while it runs.
func (b *telegram) progress(ctx context.Context, at int64, id uuid.UUID) error {
	x, text, err := b.steps(ctx, id)
	if err != nil {
		return err
	}
	if at, err = b.put(ctx, at, text, b.under(x)); err != nil {
		return err
	}
	if x.Run != nil {
		b.watch = &tgWatch{message: at, task: id, until: time.Now().Add(watchFor), next: time.Now().Add(watchPause), text: text}
	}
	return nil
}

func (b *telegram) under(x tgView) [][]tgButton {
	keys := b.buttons(x)
	for i := range keys { // the first button would lead to this same screen
		keys[i] = slices.DeleteFunc(keys[i], func(k tgButton) bool { return strings.HasPrefix(k.Data, "w:") })
	}
	return append(grid(keys...), []tgButton{{"⬅️ " + b.say("Về task", "The task"), "t:" + x.ID.String()}, {"🔄 " + b.say("Làm mới", "Refresh"), "w:" + x.ID.String()}})
}

func (b *telegram) steps(ctx context.Context, id uuid.UUID) (x tgView, text string, err error) {
	if x, err = b.read(ctx, id); err != nil {
		return x, "", err
	}
	const ses = `WITH ses AS (SELECT ts.session_id FROM task_sessions ts JOIN tasks c ON c.id = ts.task_id WHERE c.id = $1 OR c.parent_task_id = $1 AND c.stage IS NOT NULL) `
	var steps, failed, files int
	var said, source *string
	var part *float64
	if err = b.s.pool.QueryRow(ctx, ses+`SELECT (SELECT count(*) FROM tool_calls WHERE session_id IN (SELECT * FROM ses)), (SELECT count(*) FROM tool_calls WHERE session_id IN (SELECT * FROM ses) AND status = 'FAILED'),
 (SELECT count(DISTINCT path) FROM file_changes WHERE session_id IN (SELECT * FROM ses)),
 (SELECT left(payload ->> 'text', 1000) FROM events WHERE session_id IN (SELECT * FROM ses) AND event_type = 'message.assistant' AND coalesce(payload ->> 'text', '') <> '' AND (payload ->> 'synthetic') IS DISTINCT FROM 'true' ORDER BY occurred_at DESC LIMIT 1),
 (v.progress ->> 'value')::float8, v.progress ->> 'source' FROM v_tasks v WHERE v.id = $1`, id).Scan(&steps, &failed, &files, &said, &part, &source); err != nil {
		return x, "", err
	}
	rows, err := b.s.pool.Query(ctx, ses+`SELECT kind, name, left(coalesce(command, input_summary, ''), 400), status, at FROM tool_calls WHERE session_id IN (SELECT * FROM ses) ORDER BY at DESC, id DESC LIMIT 5`, id)
	if err != nil {
		return x, "", err
	}
	type step struct {
		Kind, Name, Label, Status string
		At                        time.Time
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[step])
	if err != nil {
		return x, "", err
	}
	var t strings.Builder
	t.WriteString(b.headline(x))
	if x.Run != nil && x.Started != nil {
		t.WriteString("\n⏱ " + b.span(time.Since(*x.Started)))
	}
	if part != nil {
		n := min(max(int(*part*10+0.5), 0), 10)
		from := map[string][2]string{"reported": {"agent tự báo", "reported by the agent"}, "acceptance_criteria": {"theo tiêu chí đã đạt", "by criteria"}, "child_tasks": {"theo phần đã xong", "by finished parts"}}[deref(source)]
		fmt.Fprintf(&t, "\n%s%s %d%% %s", strings.Repeat("▓", n), strings.Repeat("░", 10-n), int(*part*100+0.5), b.say(from[0], from[1]))
	}
	t.WriteString("\n\n📊 " + b.say("%d bước · %d lỗi · %d tệp đã sửa", "%d steps · %d failed · %d files changed", steps, failed, files))
	slices.Reverse(l)
	for _, s := range l {
		mark := ""
		switch s.Status {
		case "RUNNING":
			mark = " ⏳"
		case "FAILED":
			mark = " ❌"
		}
		label := strings.Join(strings.Fields(first(s.Label, s.Name)), " ")
		t.WriteString("\n" + tgSteps[activityKind(s.Kind, s.Name, s.Label)] + " `" + strings.ReplaceAll(cut(label, 70), "`", "'") + "`" + mark)
	}
	if len(l) == 0 {
		t.WriteString("\n" + b.say("Chưa có bước nào được ghi lại.", "No step is recorded yet."))
	}
	if s := strings.TrimSpace(deref(said)); s != "" {
		t.WriteString("\n\n💬 " + lit(cut(plain(s), 400)))
	}
	if x.Run != nil {
		t.WriteString("\n\n🔄 " + b.say("Tin này tự cập nhật trong 30 phút", "This message updates itself for 30 minutes"))
	}
	return x, t.String() + b.footer(id), nil
}

// follow brings the watched message up to date. The next button that is pressed waits for it.
func (b *telegram) follow(ctx context.Context) error {
	if !b.draw.TryLock() {
		return nil
	}
	defer b.draw.Unlock()
	w := b.watch
	if w == nil || time.Now().Before(w.next) {
		return nil
	}
	if time.Now().After(w.until) {
		b.watch = nil
		return nil
	}
	w.next = time.Now().Add(watchPause)
	if w.change != uuid.Nil {
		c, err := b.readChange(ctx, w.change)
		if err == nil && c.Status == event.PermissionPending {
			return nil
		}
		if err == nil {
			err = b.changed(ctx, w.message, c)
		}
		b.watch = nil
		if e := new(tgError); errors.As(err, &e) && e.Wait > 0 {
			return err
		}
		if err != nil {
			b.s.log.Debug("telegram: permissions", "error", err)
		}
		return nil
	}
	x, text, err := b.steps(ctx, w.task)
	if err == nil && text != w.text {
		w.text = text
		_, err = b.deliver(ctx, w.message, text, map[string]any{"inline_keyboard": b.under(x)})
	}
	if e := new(tgError); errors.As(err, &e) && e.Wait > 0 {
		return err // the loop waits as long as Telegram wants
	}
	if err != nil {
		b.s.log.Debug("telegram: progress", "error", err)
	}
	if err != nil || x.Run == nil {
		b.watch = nil
	}
	return nil
}

// --- questions for words, and new tasks ---

// question asks the person to write something. Telegram opens the answer to it.
func (b *telegram) question(ctx context.Context, m *tgMessage, about *uuid.UUID, text string) error {
	id, err := b.deliver(ctx, 0, text, map[string]any{"force_reply": true, "input_field_placeholder": b.say("Viết ở đây…", "Write here…")})
	if err != nil {
		return err
	}
	return b.change(ctx, func(x *tgState) { x.Ask = &tgAsk{Message: id, At: time.Now().UTC(), From: m.From.ID, Task: about} })
}

func (b *telegram) compose(ctx context.Context, m *tgMessage, text string) error {
	if text != "" {
		if err := b.change(ctx, func(x *tgState) { x.Draft = nil }); err != nil {
			return err
		}
		return b.words(ctx, text)
	}
	if err := b.change(ctx, func(x *tgState) { x.Draft = nil }); err != nil {
		return err
	}
	return b.question(ctx, m, nil, "➕ "+strong(b.say("Task mới", "New task"))+"\n"+b.say("Bạn muốn agent làm gì? Chưa có gì chạy cho tới khi bạn bấm nút tạo.", "What should the agent do? Nothing runs until you press the button."))
}

// words takes the request of a new task, or the corrected one of the open draft.
func (b *telegram) words(ctx context.Context, text string) error {
	d := &tgDraft{ID: uuid.NewString()[:8], Text: text}
	if old := b.now().Draft; old != nil {
		d.Project, d.Provider, d.Model, d.Mode, d.Team = old.Project, old.Provider, old.Model, old.Mode, old.Team
	}
	if d.Project == nil {
		l, err := b.projects(ctx)
		if err != nil {
			return err
		}
		last := b.now().Project
		for _, p := range l {
			if len(l) == 1 || last != nil && *last == p.ID {
				d.Project = &p.ID
			}
		}
	}
	if err := b.change(ctx, func(x *tgState) { x.Draft = d }); err != nil {
		return err
	}
	if d.Project == nil {
		return b.choose(ctx, 0, d, 0)
	}
	return b.preview(ctx, 0, d, "")
}

type tgProject struct {
	ID      uuid.UUID
	Name    string
	Root    string
	Machine *uuid.UUID
	Model   string
}

// projects are those with a folder: an agent needs one to work in.
func (b *telegram) projects(ctx context.Context) ([]tgProject, error) {
	rows, err := b.s.pool.Query(ctx, `SELECT p.id, CASE WHEN count(*) OVER (PARTITION BY lower(p.name)) > 1 THEN p.name || ' · ' || w.name ELSE p.name END, p.root, p.machine_id, p.model
 FROM projects p JOIN workspaces w ON w.id = p.workspace_id AND w.archived_at IS NULL WHERE p.root IS NOT NULL ORDER BY lower(p.name), p.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[tgProject])
}

// target finds the project of a draft and the machine that would do the work.
func (b *telegram) target(ctx context.Context, d *tgDraft) (p *tgProject, t *execTarget, err error) {
	l, err := b.projects(ctx)
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(l, func(p tgProject) bool { return d.Project != nil && p.ID == *d.Project })
	if i < 0 {
		return nil, nil, nil
	}
	t, err = b.s.pickTarget(ctx, l[i].Root, l[i].Machine, d.Provider)
	return &l[i], t, err
}

// offers are the providers for a task of a project, each once: those that can work now, and
// those that cannot with the reason. Simulated ones are left out when a real one can work.
func (b *telegram) offers(ctx context.Context, p *tgProject) (ready, not []execTarget, err error) {
	all, err := b.s.execTargets(ctx)
	if err != nil {
		return nil, nil, err
	}
	seen := map[string]bool{}
	for _, x := range all {
		if p.Machine != nil && x.MachineID != *p.Machine || seen[x.Provider] {
			continue
		}
		seen[x.Provider] = true
		t, err := b.s.pickTarget(ctx, p.Root, p.Machine, x.Provider)
		if e := new(apiError); errors.As(err, &e) {
			x.Reason = e.Message
			not = append(not, x)
		} else if err != nil {
			return nil, nil, err
		} else {
			ready = append(ready, *t)
		}
	}
	simulated := func(t execTarget) bool { return t.Simulated }
	if slices.ContainsFunc(ready, func(t execTarget) bool { return !t.Simulated }) {
		ready, not = slices.DeleteFunc(ready, simulated), slices.DeleteFunc(not, simulated)
	}
	return ready, not, nil
}

// unasked says what a provider without approvals does not do. Empty for one that asks.
func (b *telegram) unasked(t *execTarget) string {
	if t.Approvals {
		return ""
	}
	s := "ℹ️ " + b.say("Công cụ này không hỏi bạn từng bước khi đang chạy, nên không có gì để duyệt từ Telegram.", "This tool does not ask you step by step during a run, so there is nothing to approve from Telegram.")
	if !slices.ContainsFunc(t.Modes, func(m contracts.ExecutionMode) bool { return m.ID == "auto" }) {
		s += " " + b.say("Nó cũng không có chế độ tự động (auto).", "It has no automatic mode either.")
	}
	return s
}

// providers lets the person choose who does a new task.
func (b *telegram) providers(ctx context.Context, at int64, d *tgDraft, ready, not []execTarget, note string) error {
	key := func(text, do string) tgButton { return tgButton{text, "D:" + d.ID + ":" + do} }
	text := "🤖 " + strong(b.say("Dùng công cụ AI nào?", "Which AI tool?")) + "\n\n" + lit(cut(d.Text, 200)) + "\n"
	var keys [][]tgButton
	for _, t := range ready {
		if len(t.Provider) > 48 { // it does not fit into a button
			continue
		}
		name := first(t.Name, t.Provider)
		text += "\n• " + strong(name)
		if s := b.unasked(&t); s != "" {
			text += "\n      " + s
		}
		keys = append(keys, []tgButton{key(cut(name, 50), "V:"+t.Provider)})
	}
	for _, t := range not {
		text += "\n⏸ " + strong(first(t.Name, t.Provider)) + ": " + lit(b.reason(t.Reason))
	}
	if note != "" {
		text += "\n\n" + note
	}
	last := []tgButton{key("📁 "+b.say("Đổi dự án", "Project"), "p")}
	if d.Provider != "" {
		last = append(last, key("⬅️ "+b.say("Quay lại", "Back"), ""))
	}
	_, err := b.put(ctx, at, text, append(keys, last, []tgButton{key("✖️ "+b.say("Bỏ", "Discard"), "x")}))
	return err
}

// models lets the person choose among the models of the chosen provider.
func (b *telegram) models(ctx context.Context, at int64, d *tgDraft) error {
	_, t, err := b.target(ctx, d)
	if e := new(apiError); errors.As(err, &e) {
		return b.preview(ctx, at, d, "")
	} else if err != nil {
		return err
	}
	if t == nil {
		return b.choose(ctx, at, d, 0)
	}
	key := func(text, do string) tgButton { return tgButton{text, "D:" + d.ID + ":" + do} }
	keys := [][]tgButton{{key(b.say("Tự động", "Automatic"), "O:")}}
	for _, m := range t.Models {
		if len(m.ID) > 48 { // it does not fit into a button
			continue
		}
		keys = append(keys, []tgButton{key(cut(first(m.Name, m.ID), 50), "O:"+m.ID)})
	}
	_, err = b.put(ctx, at, "🧠 "+strong(b.say("Dùng model nào?", "Which model?"))+"\n"+lit(first(t.Name, t.Provider))+"\n\n"+
		b.say("Tự động: model của dự án; nếu dự án không chọn thì model mạnh cho agent chính, còn một agent dùng model mặc định của công cụ.", "Automatic: the model of the project; without one, a strong model for a main agent, and the tool's default for a single agent."),
		append(keys, []tgButton{key("⬅️ "+b.say("Quay lại", "Back"), "")}))
	return err
}

// tgModes are the texts of the usual modes. The names come from the provider; others are shown as they are.
var tgModes = map[string]string{
	"Ask": "Hỏi từng việc", "Each action that needs permission waits for your decision in Mission Control": "Việc nào cần xin phép đều chờ bạn duyệt",
	"Accept edits": "Tự sửa tệp", "File edits in the working directory are accepted; other actions wait for your decision": "Được tự sửa tệp trong thư mục làm việc; các việc khác chờ bạn duyệt",
	"Plan only": "Chỉ đọc và lập kế hoạch", "The agent reads and plans, and does not change files": "Agent chỉ đọc và lên kế hoạch, không sửa tệp",
	"Do not ask": "Không hỏi", "Actions that are not already allowed are refused": "Việc nào chưa được cho phép sẵn thì bị từ chối",
	"Automatic": "Tự động", "The provider's own checks decide which actions may run": "Công cụ AI tự quyết định việc nào được chạy, không hỏi bạn",
	"Read only": "Chỉ đọc",
	"Commands run in a sandbox that can read files but not write them, without network": "Lệnh chạy trong sandbox đọc được tệp nhưng không ghi được, không có mạng",
	"Edit in the folder": "Sửa trong thư mục",
	"Commands and edits can write only in the working directory and in temporary folders, without network. Nothing is asked: the sandbox refuses the rest": "Lệnh và thao tác sửa chỉ ghi được trong thư mục làm việc và thư mục tạm, không có mạng. Không hỏi gì: sandbox từ chối phần còn lại",
}

func (b *telegram) mode(s string) string {
	if t := tgModes[s]; b.vi && t != "" {
		return t
	}
	return s
}

// modeName turns the ID of a mode into its name, if a provider still offers it.
func (b *telegram) modeName(ctx context.Context, id string) string {
	var name string
	if err := b.s.pool.QueryRow(ctx, `SELECT coalesce(nullif(m ->> 'name', ''), $1) FROM machine_providers p, jsonb_array_elements(CASE jsonb_typeof(p.descriptor -> 'execution_modes') WHEN 'array' THEN p.descriptor -> 'execution_modes' ELSE '[]' END) m WHERE m ->> 'id' = $1 LIMIT 1`, id).Scan(&name); err != nil {
		return id
	}
	return b.mode(name)
}

// tgTitle is the title of the task that a request becomes: its first line.
func tgTitle(text string) string {
	return cut(strings.TrimSpace(strings.SplitN(text, "\n", 2)[0]), 90)
}

func (b *telegram) descriptor(ctx context.Context, t *execTarget) (d contracts.Descriptor, err error) {
	err = b.s.pool.QueryRow(ctx, `SELECT descriptor FROM machine_providers WHERE machine_id = $1 AND provider = $2`, t.MachineID, t.Provider).Scan(&d)
	return d, err
}

// canLead says whether the provider of a target can share work among workers.
func (b *telegram) canLead(ctx context.Context, t *execTarget) (bool, error) {
	d, err := b.descriptor(ctx, t)
	return hasWorkers(d), err
}

// model names the model that a run of the draft would get, and why, by the same rules as the run.
func (b *telegram) model(ctx context.Context, d *tgDraft, p *tgProject, t *execTarget) (string, error) {
	desc, err := b.descriptor(ctx, t)
	if err != nil {
		return "", err
	}
	pick, err := modelPicker(ctx, b.s.pool, desc)
	if err != nil {
		return "", err
	}
	lead := hasWorkers(desc) && first(d.Team, teamFor(tgTitle(d.Text), d.Text, 0)) == teamLead
	id := pick(runModel(d.Model, p.Model, lead))
	if id == "" {
		return b.say("Model mặc định của công cụ", "Default model of the tool"), nil
	}
	name := id
	if i := slices.IndexFunc(t.Models, func(m contracts.Model) bool { return m.ID == id }); i >= 0 {
		name = first(t.Models[i].Name, id)
	}
	switch {
	case d.Model != "":
	case p.Model != "":
		name += b.say(" (theo dự án)", " (set by the project)")
	case lead:
		name += b.say(" (cho agent chính)", " (for the main agent)")
	}
	return name, nil
}

// who says who would do the work of a draft.
func (b *telegram) who(d *tgDraft) string {
	switch d.Team {
	case teamLead:
		return "👥 " + b.say("Agent chính + worker", "Main agent + workers")
	case teamSolo:
		return "👤 " + b.say("Một agent", "One agent")
	}
	if teamFor(tgTitle(d.Text), d.Text, 0) == teamLead {
		return "👥 " + b.say("Tự động: agent chính + worker", "Automatic: main agent + workers")
	}
	return "👤 " + b.say("Tự động: một agent", "Automatic: one agent")
}

// preview shows what would be created.
func (b *telegram) preview(ctx context.Context, at int64, d *tgDraft, note string) error {
	p, t, err := b.target(ctx, d)
	if e := new(apiError); errors.As(err, &e) {
		note = "⚠️ " + b.reason(e.Message)
	} else if err != nil {
		return err
	}
	if p == nil {
		return b.choose(ctx, at, d, 0)
	}
	ready, not, err := b.offers(ctx, p)
	if err != nil {
		return err
	}
	if d.Provider == "" && len(ready) > 1 {
		return b.providers(ctx, at, d, ready, not, note)
	}
	if d.Provider == "" && t != nil {
		next := *d
		next.Provider = t.Provider
		if err := b.change(ctx, func(x *tgState) { x.Draft = &next }); err != nil {
			return err
		}
		d = &next
	}
	if note != "" {
		note = "\n\n" + note
	}
	key := func(text, do string) tgButton { return tgButton{text, "D:" + d.ID + ":" + do} }
	text := "➕ " + strong(b.say("Task mới", "New task")) + "\n\n" + lit(cut(d.Text, 700)) + "\n\n📁 " + strong(p.Name)
	keys := [][]tgButton{{key("📁 "+b.say("Đổi dự án", "Project"), "p"), key("✏️ "+b.say("Sửa yêu cầu", "Edit"), "t")}}
	var choices []tgButton
	if slices.ContainsFunc(ready, func(x execTarget) bool { return x.Provider != d.Provider }) {
		choices = append(choices, key("🤖 "+b.say("Đổi công cụ AI", "AI tool"), "v"))
	}
	if t != nil && len(t.Models) > 0 {
		choices = append(choices, key("🧠 "+b.say("Đổi model", "Model"), "o"))
	}
	if len(choices) > 0 {
		keys = append([][]tgButton{choices}, keys...)
	}
	if t != nil {
		model, err := b.model(ctx, d, p, t)
		if err != nil {
			return err
		}
		text += "\n🤖 " + strong(first(t.Name, t.Provider)) + " · " + lit(model)
	}
	if t != nil && len(t.Modes) > 0 {
		i := max(0, slices.IndexFunc(t.Modes, func(m contracts.ExecutionMode) bool { return m.ID == d.Mode }))
		text += "\n🛡 " + strong(b.mode(first(t.Modes[i].Name, t.Modes[i].ID)))
		if s := t.Modes[i].Description; s != "" {
			text += "\n      " + lit(b.mode(s))
		}
		lead, err := b.canLead(ctx, t)
		if err != nil {
			return err
		}
		if lead {
			text += "\n" + b.who(d)
			keys = append([][]tgButton{{key("👥 "+b.say("Đổi người làm", "Who works"), "w")}}, keys...)
		} else {
			text += "\n👤 " + b.say("Một agent (công cụ này không có worker)", "One agent (this tool has no workers)")
		}
		if s := b.unasked(t); s != "" {
			text += "\n" + s
		}
		keys = append([][]tgButton{{key("▶️ "+b.say("Tạo và chạy", "Create and run"), "go")}, {key("💾 "+b.say("Chỉ tạo", "Only create"), "save"), key("🛡 "+b.say("Đổi quyền", "Permissions"), "m")}}, keys...)
	} else {
		keys = append(keys, []tgButton{key("🔄 "+b.say("Thử lại", "Try again"), "")})
	}
	_, err = b.put(ctx, at, text+note, append(keys, []tgButton{key("✖️ "+b.say("Bỏ", "Discard"), "x")}))
	return err
}

func (b *telegram) choose(ctx context.Context, at int64, d *tgDraft, page int) error {
	l, err := b.projects(ctx)
	if err != nil {
		return err
	}
	if len(l) == 0 {
		_, err = b.put(ctx, at, "📁 "+b.say("Chưa có dự án nào có thư mục. Hãy thêm dự án trong ứng dụng web, rồi thử lại.", "No project has a folder yet. Add one in the web app, then try again."), nil)
		return err
	}
	const most = 8
	of := (len(l) + most - 1) / most
	page = min(max(page, 0), of-1)
	var keys [][]tgButton
	for _, p := range l[page*most : min(len(l), (page+1)*most)] {
		keys = append(keys, []tgButton{{cut(p.Name, 50), "D:" + d.ID + ":P:" + p.ID.String()}})
	}
	_, err = b.put(ctx, at, "📁 "+strong(b.say("Làm trong dự án nào?", "In which project?"))+"\n\n"+lit(cut(d.Text, 200)),
		append(keys, grid(pager(page, of, func(n int) string { return fmt.Sprintf("D:%s:p:%d", d.ID, n) }), []tgButton{{"✖️ " + b.say("Bỏ", "Discard"), "D:" + d.ID + ":x"}})...))
	return err
}

// draft carries out a button below a new task.
func (b *telegram) draft(ctx context.Context, m *tgMessage, id, rest string) error {
	if err := b.forget(ctx); err != nil {
		return err
	}
	d := b.now().Draft
	if d == nil || d.ID != id {
		_, err := b.put(ctx, m.ID, b.say("Bản nháp này không còn dùng nữa.", "This draft is not in use any more."), [][]tgButton{{{"➕ " + b.say("Task mới", "New task"), "N:"}}})
		return err
	}
	do, arg, _ := strings.Cut(rest, ":")
	next := *d
	show := func(note string) error {
		if err := b.change(ctx, func(x *tgState) { x.Draft = &next }); err != nil {
			return err
		}
		return b.preview(ctx, m.ID, &next, note)
	}
	// Buttons of another provider or project, such as a second yes, must die with it.
	renew := func() { next.ID = uuid.NewString()[:8] }
	switch do {
	case "p":
		page, _ := strconv.Atoi(first(arg, "0"))
		return b.choose(ctx, m.ID, d, page)
	case "P":
		p, err := uuid.Parse(arg)
		if err != nil {
			return nil
		}
		next.Project, next.Provider, next.Model, next.Mode = &p, "", "", "" // a freer mode was meant for the other project
		renew()
		return show("")
	case "v", "V":
		p, _, err := b.target(ctx, d)
		if e := new(apiError); err != nil && !errors.As(err, &e) {
			return err
		}
		if p == nil {
			return b.choose(ctx, m.ID, d, 0)
		}
		ready, not, err := b.offers(ctx, p)
		if err != nil {
			return err
		}
		if do == "v" || !slices.ContainsFunc(ready, func(t execTarget) bool { return t.Provider == arg }) {
			return b.providers(ctx, m.ID, d, ready, not, "")
		}
		if arg != d.Provider { // models and modes are those of one provider
			next.Provider, next.Model, next.Mode = arg, "", ""
			renew()
		}
		return show("")
	case "o":
		return b.models(ctx, m.ID, d)
	case "O":
		_, t, err := b.target(ctx, d)
		if e := new(apiError); errors.As(err, &e) {
			return show("")
		} else if err != nil {
			return err
		}
		if t != nil && arg != "" && !slices.ContainsFunc(t.Models, func(x contracts.Model) bool { return x.ID == arg }) {
			return b.models(ctx, m.ID, d)
		}
		next.Model = arg
		return show("")
	case "t":
		return b.question(ctx, m, nil, "✏️ "+b.say("Viết lại yêu cầu của task:", "Write the request again:"))
	case "m", "M", "A":
		return b.modes(ctx, m.ID, d, do, arg, func(mode string) error { next.Mode = mode; return show("") })
	case "w": // automatic, main agent with workers, one agent
		next.Team = map[string]string{"": teamLead, teamLead: teamSolo}[next.Team]
	case "go", "save":
		return b.create(ctx, m.ID, d, do == "go")
	case "x":
		if err := b.change(ctx, func(x *tgState) { x.Draft = nil }); err != nil {
			return err
		}
		_, err := b.put(ctx, m.ID, "✖️ "+b.say("Đã bỏ, chưa tạo gì.", "Discarded. Nothing was created."), [][]tgButton{b.back(b.say("Bảng nút", "Menu"), "m:")})
		return err
	}
	return show("")
}

// modes lets the person choose what the agent may do without asking. The server does not know
// what a mode of a provider allows, only that the first is the most careful. So each other
// one needs a second yes.
func (b *telegram) modes(ctx context.Context, at int64, d *tgDraft, do, want string, choose func(string) error) error {
	_, t, err := b.target(ctx, d)
	if e := new(apiError); errors.As(err, &e) {
		return b.preview(ctx, at, d, "")
	} else if err != nil {
		return err
	}
	if t == nil {
		return b.choose(ctx, at, d, 0)
	}
	key := func(text, do string) tgButton { return tgButton{text, "D:" + d.ID + ":" + do} }
	back := []tgButton{key("⬅️ "+b.say("Quay lại", "Back"), "")}
	if i := slices.IndexFunc(t.Modes, func(m contracts.ExecutionMode) bool { return m.ID == want }); do != "m" && i >= 0 {
		if i == 0 || do == "A" {
			return choose(want)
		}
		m := t.Modes[i]
		_, err := b.put(ctx, at, b.warning(t, m),
			[][]tgButton{{key("⚠️ "+b.say("Đồng ý dùng", "Yes, use it"), "A:"+m.ID)}, {key("🛡 "+b.say("Giữ chế độ cẩn thận nhất", "Keep the most careful one"), "M:"+t.Modes[0].ID)}})
		return err
	}
	text := "🛡 " + strong(b.say("Agent được tự làm đến đâu?", "What may the agent do by itself?")) + "\n"
	var keys [][]tgButton
	for i, m := range t.Modes {
		if len(m.ID) > 48 { // it does not fit into a button
			continue
		}
		name := b.mode(first(m.Name, m.ID))
		text += "\n• " + strong(name) + ": " + lit(b.mode(m.Description))
		if i == 0 {
			name = "🛡 " + name
		}
		keys = append(keys, []tgButton{key(name, "M:"+m.ID)})
	}
	if s := b.unasked(t); s != "" {
		text += "\n\n" + s
	}
	_, err = b.put(ctx, at, text, append(keys, back))
	return err
}

func (b *telegram) create(ctx context.Context, at int64, d *tgDraft, run bool) error {
	p, t, err := b.target(ctx, d)
	// reset drops a choice that is no longer offered and shows the draft again.
	reset := func(drop func(*tgDraft), warning string) error {
		next := *d
		drop(&next)
		if err := b.change(ctx, func(x *tgState) { x.Draft = &next }); err != nil {
			return err
		}
		return b.preview(ctx, at, &next, "⚠️ "+warning)
	}
	if e := new(apiError); errors.As(err, &e) {
		all, err := b.s.execTargets(ctx)
		if err != nil {
			return err
		}
		if d.Provider != "" && !slices.ContainsFunc(all, func(x execTarget) bool {
			return x.Provider == d.Provider && (p.Machine == nil || x.MachineID == *p.Machine)
		}) {
			return reset(func(x *tgDraft) { x.ID, x.Provider, x.Model, x.Mode = uuid.NewString()[:8], "", "", "" }, b.say("Công cụ AI đã chọn không còn. Chưa tạo gì; xem lại rồi bấm tạo.", "The chosen AI tool is gone. Nothing was created; look again, then create."))
		}
		return b.preview(ctx, at, d, "") // it says why this one cannot work now
	} else if err != nil {
		return err
	}
	if p == nil || d.Provider == "" || len(t.Modes) == 0 {
		return b.preview(ctx, at, d, "")
	}
	if d.Model != "" && !slices.ContainsFunc(t.Models, func(m contracts.Model) bool { return m.ID == d.Model }) {
		return reset(func(x *tgDraft) { x.Model = "" }, b.say("Model đã chọn không còn, nên đã về Tự động. Xem lại rồi bấm tạo.", "The chosen model is gone, so it is automatic now. Look again, then create."))
	}
	// Always named: the default of the workspace may be a freer one than what the message shows.
	mode := t.Modes[0].ID
	if d.Mode != "" {
		if !slices.ContainsFunc(t.Modes, func(m contracts.ExecutionMode) bool { return m.ID == d.Mode }) {
			return reset(func(x *tgDraft) { x.Mode = "" }, b.say("Quyền đã chọn không còn, nên đã về mức cẩn thận nhất. Xem lại rồi bấm tạo.", "The chosen mode is gone, so the most careful one is set. Look again, then create."))
		}
		mode = d.Mode
	}
	lead, err := b.canLead(ctx, t)
	if err != nil {
		return err
	}
	team := d.Team
	if !lead {
		team = "" // the preview offered no choice
	}
	// First the mark, then the work: a second press must not make a second task.
	if err := b.change(ctx, func(x *tgState) { x.Draft = nil }); err != nil {
		return err
	}
	title := tgTitle(d.Text)
	in := map[string]any{"title": title, "project_id": p.ID, "run": run,
		"exec_config": execConfig{Provider: t.Provider, MachineID: &t.MachineID, Cwd: p.Root, Model: d.Model, PermissionMode: mode, Team: team}}
	if title != d.Text {
		in["description"] = d.Text
	}
	var out struct {
		ID uuid.UUID `json:"id"`
	}
	if err := b.s.actAs(ctx, "Telegram", b.s.createTask, "POST", uuid.Nil, in, &out); err != nil {
		return errors.Join(err, b.change(ctx, func(x *tgState) { x.Draft = d }))
	}
	if err := b.change(ctx, func(x *tgState) { x.Project = &p.ID }); err != nil {
		return err
	}
	note := "✅ " + b.say("Đã tạo", "Created")
	if run {
		note = "✅ " + b.say("Đã tạo và cho chạy", "Created and started")
	}
	return b.card(ctx, at, out.ID, note)
}
