package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The computers: what runs there, and to put one to sleep, restart it or shut it down. Telegram
// keeps a press while the server is away and brings it later, without its time. So a yes counts
// for a short time after its question only. Whoever asked for a power action, and in whatever
// way: this chat hears of it while it can still be cancelled.

const (
	powerYes     = 60 * time.Second // a yes counts for this long after its question was shown
	powerRows    = 10               // names in a list; the others are counted
	powerPatient = 24 * time.Hour   // to wait for a late result of an unknown outcome
	powerSending = 10 * time.Second // one slow message must not use up a countdown
	powerNews    = "telegram:power" // wakes followPower
)

type (
	// tgPower binds the yes of the confirmation to what it showed. One press uses it up.
	tgPower struct {
		ID      string      `json:"id"`
		At      time.Time   `json:"at"`
		Machine uuid.UUID   `json:"machine"`
		Action  string      `json:"action"`
		Seen    []uuid.UUID `json:"seen"` // the runs that the text counted
	}
	// tgPowerNote is a message about a request. Only followPower draws it.
	tgPowerNote struct {
		ID      uuid.UUID `json:"id"` // of the request
		Message int64     `json:"message"`
		At      time.Time `json:"at"`
		Status  string    `json:"status,omitempty"` // as shown; empty before the first time
		Text    string    `json:"text,omitempty"`
		Late    bool      `json:"late,omitempty"` // somebody pressed cancel in vain
		Over    bool      `json:"over,omitempty"` // it shows the end
	}
)

func (n tgPowerNote) open() bool {
	return n.Status == "" || (&powerRequest{Status: n.Status}).open()
}

// setPower puts a note in the place of the one about the same request in the message was. The
// list is never changed in place, as now hands it out.
func (x *tgState) setPower(was int64, n tgPowerNote) {
	l := slices.DeleteFunc(slices.Clone(x.PowerNotes), func(o tgPowerNote) bool {
		return o.ID == n.ID && o.Message == was || time.Since(o.At) > 2*powerPatient
	})
	x.PowerNotes = append(l, n)
}

// --- words ---

func (b *telegram) powerName(action string) string {
	switch action {
	case "sleep":
		return b.say("Ngủ", "Sleep")
	case "restart":
		return b.say("Khởi động lại", "Restart")
	case "shutdown":
		return b.say("Tắt máy", "Shut down")
	}
	return lit(cut(action, 40))
}

func powerIcon(action string) string {
	switch action {
	case "sleep":
		return "😴"
	case "restart":
		return "🔁"
	}
	return "📴"
}

func (b *telegram) powerWhy(reason string) string {
	switch reason {
	case "offline":
		return b.say("Máy đang mất kết nối nên không ra lệnh cho máy được. Không đánh thức hay bật máy từ đây được.", "The machine is offline, so nothing can be asked of it. It cannot be woken or switched on from here.")
	case "unsupported":
		return b.say("Hệ điều hành của máy này chưa được hỗ trợ. Hiện mới có macOS.", "Its operating system is not supported. For now only macOS is.")
	case "disabled":
		return b.say("Chủ máy đã tắt các lệnh nguồn điện trong cấu hình collector trên máy đó.", "The owner of this machine switched power actions off, in the collector's settings on that machine.")
	case "collector_outdated":
		return b.say("Collector trên máy này quá cũ, chưa làm được việc này. Hãy cập nhật trước.", "Its collector is too old for this. Update it first.")
	}
	return b.say("Lúc này không điều khiển nguồn điện của máy được.", "Nothing can be done with its power now.")
}

func (b *telegram) powerVia(via string) string {
	switch via {
	case viaTelegram:
		return "Telegram"
	case viaAssistant:
		return b.say("trợ lý", "the assistant")
	case "web":
		return b.say("trang web", "the web app")
	}
	return "API"
}

func (b *telegram) powerError(s string) string {
	const refused = "The system refused the command: "
	if why, ok := strings.CutPrefix(s, refused); ok {
		return b.say("Hệ điều hành từ chối lệnh: ", refused) + why
	}
	return b.reason(s)
}

// powerStatus says what has become of a request. DONE is no proof that the machine is off.
func (b *telegram) powerStatus(r *powerRequest) string {
	switch r.Status {
	case powerRequested:
		return "⏳ " + b.say("Đang chờ máy nhận lệnh. Nếu máy không trả lời kịp thì không có gì xảy ra.", "Waiting for the machine to take it. Without an answer in time, nothing happens.")
	case powerCountdown:
		return "⏳ " + b.say("Máy đã nhận lệnh và đang đếm ngược.", "The machine took it and counts down.")
	case powerRunning:
		return "⚙️ " + b.say("Máy đang thực hiện, không huỷ được nữa.", "The machine is carrying it out. It cannot be cancelled any more.")
	case powerDone:
		s := "✅ " + b.say("Hệ điều hành đã nhận lệnh.", "The system accepted it.")
		if r.Action != "sleep" {
			s += " " + b.say("Ứng dụng còn dữ liệu chưa lưu vẫn có thể chặn lại.", "An app with unsaved work can still stop it.")
		}
		return s
	case powerFailed:
		return "🔴 " + b.say("Thất bại:", "Failed:") + " " + lit(cut(b.powerError(first(deref(r.Error), b.say("không rõ lý do", "no reason given"))), 600))
	case powerCancelled:
		return "↩️ " + b.say("Đã huỷ, không có gì được thực hiện.", "Cancelled, nothing was done.")
	case powerExpired:
		return "⌛️ " + b.say("Hết hạn, không có gì được thực hiện.", "Expired, nothing was done.")
	}
	return "❔ " + b.say("Chưa biết: máy không báo lại kết quả.", "Unknown: the machine did not report what happened.")
}

// powerAfter says what nobody can do from here afterwards.
func (b *telegram) powerAfter(action string) string {
	var s string
	switch action {
	case "sleep":
		s = b.say("Không đánh thức được máy từ đây: phải có người làm ngay tại máy. Collector của máy sẽ mất kết nối.", "It cannot be woken from here: somebody has to do that at the machine. Its collector goes offline.")
	case "restart":
		s = b.say("Collector của máy sẽ mất kết nối. Sau khi khởi động lại, có thể cần người đăng nhập và chạy collector. Nếu máy không lên lại thì không bật được từ đây.", "Its collector goes offline. After the restart somebody may have to sign in and start the collector. If it does not come back, it cannot be started from here.")
	default:
		s = b.say("Không bật lại được máy từ đây: phải có người làm ngay tại máy. Collector của máy sẽ mất kết nối.", "It cannot be started again from here: somebody has to do that at the machine. Its collector goes offline.")
	}
	return "⚠️ " + s + " " + b.say("Nếu Mission Control chạy trên chính máy này thì trang web và bot cũng dừng theo.", "If Mission Control itself runs on this machine, the web app and this bot stop too.")
}

// powerList names the first ones and counts the others.
func (b *telegram) powerList(names []string, more string) string {
	var t strings.Builder
	for _, n := range names[:min(len(names), powerRows)] {
		t.WriteString("\n• " + lit(cut(strings.Join(strings.Fields(n), " "), 90)))
	}
	if n := len(names) - powerRows; n > 0 {
		t.WriteString("\n" + fmt.Sprintf(more, n))
	}
	return t.String()
}

// powerHit lists what the action interrupts or pauses.
func (b *telegram) powerHit(action string, tasks []string, sessions []powerSession) string {
	head, others := b.say("%d task sẽ bị ngắt:", "Tasks that are interrupted: %d", len(tasks)), b.say("Phiên khác đang làm việc trên máy cũng bị ngắt:", "Other sessions that work there are cut off too:")
	if action == "sleep" {
		head, others = b.say("%d task sẽ tạm dừng và có thể lỗi:", "Tasks that pause and can fail: %d", len(tasks)), b.say("Phiên khác đang làm việc trên máy cũng tạm dừng:", "Other sessions that work there pause too:")
	}
	s := b.say("Không có task nào của Mission Control đang chạy trên máy.", "No task of Mission Control runs on it now.")
	if len(tasks) > 0 {
		s = strong(head) + b.powerList(tasks, b.say("và %d task khác", "and %d more"))
	}
	if len(sessions) > 0 {
		s += "\n\n" + others + b.powerSessions(sessions)
	}
	return s
}

func (b *telegram) powerSessions(l []powerSession) string {
	names := make([]string, len(l))
	for i, x := range l {
		names[i] = first(deref(x.Title), b.say("Phiên ", "Session ")+x.ID.String()[:8])
	}
	more := b.say("và %d phiên khác", "and %d more")
	if len(l) >= 50 { // powerOf reads no more
		more = b.say("và ít nhất %d phiên khác", "and at least %d more")
	}
	return b.powerList(names, more)
}

func powerTitles(l []powerTask) []string {
	out := make([]string, len(l))
	for i, t := range l {
		out[i] = t.Title
	}
	return out
}

// --- screens ---

// computers lists the machines. A single one is shown at once.
func (b *telegram) computers(ctx context.Context, at int64, page int) error {
	rows, err := b.s.pool.Query(ctx, `SELECT m.id, m.display_name, amc_machine_connected(m.last_seen_at), (SELECT count(*) FROM executions e WHERE e.machine_id = m.id AND e.status IN ('DISPATCHED', 'RUNNING')),
 (SELECT r.action FROM power_requests r WHERE r.machine_id = m.id AND `+powerOpen+`) FROM machines m WHERE NOT m.virtual ORDER BY 3 DESC, lower(m.display_name), m.id`)
	if err != nil {
		return err
	}
	type row struct {
		ID        uuid.UUID
		Name      string
		Connected bool
		Runs      int
		Power     *string
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return err
	}
	if len(l) == 1 {
		return b.computer(ctx, at, l[0].ID, "")
	}
	of := max(1, (len(l)+tgRows-1)/tgRows)
	page = min(max(page, 0), of-1)
	text := "💻 " + strong(b.say("Máy tính", "Computers")) + "\n"
	var keys [][]tgButton
	for _, x := range l[page*tgRows : min(len(l), (page+1)*tgRows)] {
		icon, state := b.connection(x.Connected)
		text += "\n" + icon + " " + strong(cut(x.Name, 80)) + "\n      " + state + " · " + b.say("đang chạy: %d", "running: %d", x.Runs)
		if x.Power != nil {
			text += " · ⏳ " + b.powerName(*x.Power)
		}
		keys = append(keys, []tgButton{{icon + " " + cut(x.Name, 40), "j:" + x.ID.String()}})
	}
	if len(l) == 0 {
		text += "\n" + b.say("Chưa có máy nào. Gõ amc trong terminal trên máy của bạn.", "No machine yet. Type amc in a terminal on your computer.")
	}
	keys = append(keys, pager(page, of, func(n int) string { return fmt.Sprintf("j::%d", n) }),
		[]tgButton{{"🔄 " + b.say("Làm mới", "Refresh"), fmt.Sprintf("j::%d", page)}, {"🏠", "m:"}})
	_, err = b.put(ctx, at, text, grid(keys...))
	return err
}

func (b *telegram) connection(on bool) (icon, state string) {
	if on {
		return "🟢", b.say("đang kết nối", "connected")
	}
	return "🔌", b.say("mất kết nối", "offline")
}

// computer shows one machine with the actions that work now, or why none does.
func (b *telegram) computer(ctx context.Context, at int64, id uuid.UUID, note string) error {
	p, err := b.s.powerOf(ctx, id)
	if err != nil {
		return err
	}
	icon, state := b.connection(p.Connected)
	text := "💻 " + strong(p.MachineName) + "\n" + icon + " " + state + "\n\n"
	if len(p.Tasks) > 0 {
		text += b.say("Task đang chạy: %d", "Running tasks: %d", len(p.Tasks)) + b.powerList(powerTitles(p.Tasks), b.say("và %d task khác", "and %d more"))
	} else {
		text += b.say("Không có task nào của Mission Control đang chạy trên máy.", "No task of Mission Control runs on it now.")
	}
	if len(p.Sessions) > 0 {
		text += "\n\n" + b.say("Phiên khác đang làm việc trên máy:", "Other sessions that work there:") + b.powerSessions(p.Sessions)
	}
	var keys [][]tgButton
	switch {
	case p.Active != nil:
		text += "\n\n" + strong(b.powerName(p.Active.Action)) + ": " + b.powerStatus(p.Active)
		if p.Active.Status != powerRunning {
			keys = append(keys, b.cancelKey(p.Active.ID))
		}
	case p.Reason != nil:
		text += "\n\n" + b.powerWhy(*p.Reason)
	default:
		var row []tgButton
		for _, a := range []string{"sleep", "restart", "shutdown"} {
			if slices.Contains(p.Actions, a) {
				row = append(row, tgButton{powerIcon(a) + " " + b.powerName(a), "J:" + a + ":" + id.String()})
			}
		}
		keys = append(keys, row)
	}
	if len(p.Recent) > 0 && !p.Recent[0].open() {
		r := &p.Recent[0]
		text += "\n\n" + b.say("Lần gần nhất (%s trước): %s.", "Last time (%s ago): %s.", b.span(time.Since(r.RequestedAt)), b.powerName(r.Action)) + " " + b.powerStatus(r)
	}
	if note != "" {
		text += "\n\n" + note
	}
	_, err = b.put(ctx, at, text, grid(append(keys, []tgButton{{"💻 " + b.say("Máy tính", "Computers"), "j:"}, {"🔄 " + b.say("Làm mới", "Refresh"), "j:" + id.String()}, {"🏠", "m:"}})...))
	return err
}

func (b *telegram) cancelKey(request uuid.UUID) []tgButton {
	return []tgButton{{"✖️ " + b.say("Huỷ", "Cancel"), "X:" + request.String()}}
}

// powerAsk is the question before an action. Its yes is good for exactly what it shows.
func (b *telegram) powerAsk(ctx context.Context, at int64, id uuid.UUID, action, note string) error {
	p, err := b.s.powerOf(ctx, id)
	if err != nil {
		return err
	}
	if p.Active != nil || !slices.Contains(p.Actions, action) { // the screen says why
		return b.computer(ctx, at, id, note)
	}
	d := &tgPower{ID: uuid.NewString()[:8], Machine: id, Action: action, Seen: []uuid.UUID{}}
	for _, t := range p.Tasks {
		d.Seen = append(d.Seen, t.ExecutionID)
	}
	name := strong(p.MachineName)
	ask, yes := b.say("Tắt máy %s?", "Shut down %s?", name), b.say("Có, tắt máy", "Yes, shut it down")
	switch action {
	case "sleep":
		ask, yes = b.say("Cho %s ngủ?", "Put %s to sleep?", name), b.say("Có, cho máy ngủ", "Yes, put it to sleep")
	case "restart":
		ask, yes = b.say("Khởi động lại %s?", "Restart %s?", name), b.say("Có, khởi động lại", "Yes, restart it")
	}
	if note != "" {
		note += "\n\n"
	}
	text := note + powerIcon(action) + " " + ask + "\n\n" + b.powerHit(action, powerTitles(p.Tasks), p.Sessions) + "\n\n" + b.powerAfter(action) + "\n\n" +
		b.say("Lệnh chạy sau %d giây kể từ khi bạn đồng ý, trước lúc đó vẫn huỷ được. Nút đồng ý có hiệu lực trong %d giây.", "It happens %d seconds after your yes; until then you can cancel. The yes button works for %d seconds.", p.DelaySec, int(powerYes.Seconds()))
	// Round takes the monotonic clock away, which stands still while a computer sleeps.
	d.At = time.Now().UTC().Round(0)
	if err := b.change(ctx, func(x *tgState) { x.Power = d }); err != nil {
		return err
	}
	_, err = b.put(ctx, at, text, [][]tgButton{{{powerIcon(action) + " " + yes, "S:" + d.ID}, {b.say("Không", "No"), "j:" + id.String() + ":no"}}})
	return err
}

func fresh(at time.Time) bool {
	age := time.Now().Round(0).Sub(at)
	return age >= -time.Second && age <= powerYes
}

// powerDo takes the yes.
func (b *telegram) powerDo(ctx context.Context, at int64, ticket string) error {
	d := b.now().Power
	if d != nil && d.ID == ticket {
		// First the mark, then the work: a second press must not do it again.
		if err := b.change(ctx, func(x *tgState) { x.Power = nil }); err != nil {
			return err
		}
	}
	if d == nil || d.ID != ticket || !fresh(d.At) {
		_, err := b.put(ctx, at, "⌛️ "+b.say("Nút này đã quá hạn hoặc đã dùng rồi, nên lần bấm này không làm gì cả. Nếu vẫn muốn, hãy mở lại máy và xác nhận lần nữa.", "This button is out of date or was used already, so this press did nothing. If you still want it, open the machine again and confirm once more."),
			[][]tgButton{{{"💻 " + b.say("Máy tính", "Computers"), "j:"}}})
		return err
	}
	// Until the note is there, followPower must not take the request for one of somebody else.
	b.powering.Lock()
	r, err := b.s.requestPower(ctx, d.Machine, d.Action, d.Seen, who(ctx).Name, viaTelegram, nil)
	if err == nil {
		err = b.change(ctx, func(x *tgState) { x.setPower(at, tgPowerNote{ID: r.ID, Message: at, At: r.RequestedAt}) })
	}
	b.powering.Unlock()
	b.s.hub.Wake(powerNews)
	if e := new(apiError); errors.As(err, &e) {
		note := "⚠️ " + b.reason(e.Message)
		if e.Code == "power_runs_changed" {
			return b.powerAsk(ctx, at, d.Machine, d.Action, note)
		}
		return b.computer(ctx, at, d.Machine, note)
	}
	return err
}

// powerStop cancels a request, or lets the message say why that is not possible any more.
func (b *telegram) powerStop(ctx context.Context, at int64, id uuid.UUID) error {
	r, err := b.s.readPower(ctx, id)
	if err != nil {
		return err
	}
	_, err = b.s.cancelPower(ctx, r.MachineID, id, who(ctx).Name, viaTelegram)
	e := new(apiError)
	if err != nil && !errors.As(err, &e) {
		return err
	}
	defer b.s.hub.Wake(powerNews)
	return b.change(ctx, func(x *tgState) {
		x.setPower(at, tgPowerNote{ID: id, Message: at, At: time.Now().UTC(), Late: err != nil})
	})
}

// powerShown keeps the message of a request that is open from turning into something else, as by
// a second press of its yes. It reports whether the press is dealt with.
func (b *telegram) powerShown(ctx context.Context, message int64, verb string) (bool, error) {
	l := b.now().PowerNotes
	i := slices.IndexFunc(l, func(n tgPowerNote) bool { return n.Message == message })
	if i < 0 {
		return false, nil
	}
	if l[i].open() || verb == "S" {
		return true, nil
	}
	// The person goes on to another screen in this message.
	return false, b.change(ctx, func(x *tgState) {
		n := l[i]
		n.Message, n.Over = 0, true
		x.setPower(message, n)
	})
}

// --- messages about requests ---

type tgPowerLook struct {
	Request powerRequest
	Left    float64 // seconds, by the clock that decides
}

// followPower tells the chat about every request and keeps those messages up to date. It has a
// loop of its own, so that nothing else can use up the countdown. A new process of the server
// carries out no request of an old one, so it does not announce those either.
func (b *telegram) followPower(ctx context.Context) error {
	b.powering.Lock()
	home, notes := b.home(), b.now().PowerNotes
	ids := []uuid.UUID{}
	for _, n := range notes {
		if !n.Over {
			ids = append(ids, n.ID)
		}
	}
	rows, err := b.s.pool.Query(ctx, `SELECT `+powerDoc+`, extract(epoch FROM r.execute_at - clock_timestamp())::float8 FROM power_requests r JOIN machines m ON m.id = r.machine_id
 WHERE r.id = ANY($1) OR r.server_process = $2 AND r.requested_at > clock_timestamp() - interval '10 minutes' ORDER BY r.requested_at, r.id`, ids, b.s.process)
	var l []tgPowerLook
	if err == nil {
		l, err = pgx.CollectRows(rows, pgx.RowToStructByPos[tgPowerLook])
	}
	b.powering.Unlock()
	if err != nil {
		return err
	}
	var failed error
	for _, x := range l {
		known := false
		for _, n := range notes {
			if n.ID == x.Request.ID {
				known = true
				if !n.Over {
					failed = errors.Join(failed, b.drawPower(ctx, home, x, n))
				}
			}
		}
		if !known {
			failed = errors.Join(failed, b.drawPower(ctx, home, x, tgPowerNote{ID: x.Request.ID, At: x.Request.RequestedAt}))
		}
	}
	return failed
}

// drawPower brings one message up to date, or sends it.
func (b *telegram) drawPower(ctx context.Context, home int64, x tgPowerLook, n tgPowerNote) error {
	r, was := &x.Request, n.Message
	text, keys := b.powerNote(x, n.Late)
	over := !r.open() && (r.Status != powerUnknown || time.Since(r.RequestedAt) > powerPatient)
	if text == n.Text && r.Status == n.Status && over == n.Over {
		return nil
	}
	if text != n.Text {
		c, cancel := context.WithTimeout(ctx, powerSending)
		defer cancel()
		at, err := b.put(c, n.Message, text, keys)
		if e := new(tgError); errors.As(err, &e) && e.Code == 400 { // this text will never go through
			b.s.log.Warn("telegram: a message about a power action was refused", "request", r.ID, "error", err)
		} else if err != nil {
			return err
		}
		n.Message = at
	}
	n.Text, n.Status, n.Over = text, r.Status, over
	return b.change(ctx, func(s *tgState) {
		if at := cmp.Or(s.Home, b.chat); at != home { // the new chat has to hear it
			return
		}
		i := slices.IndexFunc(s.PowerNotes, func(o tgPowerNote) bool { return o.ID == n.ID && o.Message == was })
		if i < 0 && was != 0 {
			return // the message shows something else now
		}
		if i >= 0 && s.PowerNotes[i].Late && !n.Late { // pressed in the meantime, so once more
			n.Late, n.Text, n.Over = true, "", false
		}
		s.setPower(was, n)
	})
}

func (b *telegram) powerNote(x tgPowerLook, late bool) (string, [][]tgButton) {
	r := &x.Request
	text := powerIcon(r.Action) + " " + strong(b.powerName(r.Action)) + " · " + strong(r.MachineName) + "\n" +
		b.say("%s yêu cầu qua %s", "Asked by %s through %s", lit(cut(first(r.RequestedBy, b.say("Không rõ ai", "somebody unknown")), 80)), b.powerVia(r.Via)) + "\n\n"
	waits := r.Status == powerRequested || r.Status == powerCountdown
	if waits && x.Left > 0 {
		// In steps, so that the message is right without a change every second.
		left := int(math.Ceil(x.Left/10) * 10)
		in := b.say("Máy sẽ tắt trong vòng %d giây nữa.", "It shuts down within %d seconds.", left)
		switch r.Action {
		case "sleep":
			in = b.say("Máy sẽ ngủ trong vòng %d giây nữa.", "It goes to sleep within %d seconds.", left)
		case "restart":
			in = b.say("Máy sẽ khởi động lại trong vòng %d giây nữa.", "It restarts within %d seconds.", left)
		}
		text += strong(in) + "\n"
	}
	text += b.powerStatus(r)
	if n := len(r.Tasks); n > 0 && r.open() {
		text += "\n" + b.say("Task đang chạy trên máy: %d", "Tasks that run there: %d", n)
	}
	if r.Status == powerDone {
		text += "\n\n" + b.powerAfter(r.Action)
	}
	if late {
		switch r.Status {
		case powerRunning, powerDone, powerUnknown:
			text += "\n\n⚠️ " + b.say("Đã quá muộn để huỷ.", "It is too late to cancel.")
		case powerFailed, powerExpired:
			text += "\n\n" + b.say("Lệnh này đã kết thúc, không còn gì để huỷ.", "This action is over; there is nothing left to cancel.")
		}
	}
	if waits {
		if r.Via != viaTelegram {
			text += "\n\n" + b.say("Không phải bạn yêu cầu? Bấm Huỷ ngay.", "Was it not you? Press Cancel now.")
		}
		return text, [][]tgButton{b.cancelKey(r.ID)}
	}
	if r.Status == powerRunning {
		return text, nil
	}
	return text, [][]tgButton{{{"💻 " + b.say("Xem máy", "The machine"), "j:" + r.MachineID.String()}}}
}

// --- the request of the assistant ---

// wanted shows what somebody asks to do. A power action holds only IDs, so the names come from
// here; what runs on the machine is looked up now.
func (b *telegram) wanted(ctx context.Context, x tgApproval) (string, error) {
	if x.plugs() {
		if _, what, err := b.plugWanted(ctx, x.Input); err != nil || what != "" {
			return what, err
		}
		return b.exactly(x.Action) + "\n\n⚠️ " + b.say("Không đọc được yêu cầu này, hoặc plugin hay nơi áp dụng không còn. Nên từ chối.", "This request cannot be read, or the plugin or the place is gone. Better refuse it."), nil
	}
	if x.changes() != "" {
		return b.changeWanted(ctx, x), nil
	}
	if !x.power() {
		return b.chosen(x.Tool, x.Input) + b.exactly(x.Action), nil
	}
	action, _ := x.Input["action"].(string)
	list, ok := x.Input["execution_ids"].([]any)
	line, p, err := b.powerLine(ctx, x.Input)
	if err != nil {
		return "", err
	}
	if p == nil || !ok || !slices.Contains(powerActions, action) {
		return line + "\n\n⚠️ " + b.say("Yêu cầu này thiếu thông tin hoặc máy không còn, nên không rõ task nào bị ảnh hưởng. Nên từ chối.", "This request is incomplete or the machine is gone, so it is not known which tasks it hits. Better refuse it.") + "\n\n" + b.powerAfter(action), nil
	}
	var names, more []string
	named := map[string]bool{}
	for _, v := range list {
		id, _ := v.(string)
		if named[id] {
			continue
		}
		named[id] = true
		if i := slices.IndexFunc(p.Tasks, func(t powerTask) bool { return t.ExecutionID.String() == id }); i >= 0 {
			names = append(names, p.Tasks[i].Title)
		} else {
			names = append(names, b.say("Không rõ: lượt chạy %s không còn hoạt động trên máy này", "Unknown: the run %s is not active on this machine", cut(id, 9)))
		}
	}
	for _, t := range p.Tasks {
		switch {
		case named[t.ExecutionID.String()]:
		case t.ExecutionID == x.Run: // the server counts the conversation itself as seen
			names = append(names, t.Title)
		default:
			more = append(more, t.Title)
		}
	}
	text := line + "\n\n" + b.powerHit(action, names, p.Sessions)
	if len(more) > 0 {
		text += "\n\n⚠️ " + b.say("Máy còn chạy task mà trợ lý không nêu, nên đồng ý cũng sẽ bị từ chối. Hãy nhờ trợ lý làm lại:", "More tasks run there than the assistant named, so a yes would be refused. Ask the assistant again:") + b.powerList(more, b.say("và %d task khác", "and %d more"))
	}
	return text + "\n\n" + b.powerAfter(action) + "\n\n" + b.say("Lệnh chạy sau %d giây kể từ khi được chấp nhận, trước lúc đó vẫn huỷ được.", "It happens %d seconds after it is accepted; until then you can cancel.", p.DelaySec), nil
}

// powerLine names the action and the machine of a request. The machine is nil if it is not known.
func (b *telegram) powerLine(ctx context.Context, input map[string]any) (string, *machinePower, error) {
	action, _ := input["action"].(string)
	machine, _ := input["machine_id"].(string)
	var p *machinePower
	name := b.say("máy không rõ", "unknown machine")
	if id, err := uuid.Parse(machine); err == nil {
		if p, err = b.s.powerOf(ctx, id); err == nil {
			name = p.MachineName
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return "", nil, err
		}
	}
	return powerIcon(action) + " " + strong(first(b.powerName(action), b.say("Lệnh không rõ", "Unknown action"))) + " · " + strong(name), p, nil
}

// power says whether this is the power tool of our own assistant.
func (x tgApproval) power() bool { return x.Mine && powerTool.MatchString(x.Tool) }

// decideOn gives the buttons for a request. Those of a power action carry the time, as an old yes
// must not count: Telegram may have kept it.
func (b *telegram) decideOn(id uuid.UUID, x tgApproval) [][]tgButton {
	keys := b.decide(id)
	if x.power() {
		keys[0][0].Data += ":" + strconv.FormatInt(time.Now().Unix(), 10)
	}
	return keys
}

func freshYes(stamp string) bool {
	sec, err := strconv.ParseInt(stamp, 10, 64)
	return err == nil && fresh(time.Unix(sec, 0))
}
