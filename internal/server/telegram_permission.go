package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

// Another permission mode for a task that exists, also while its agent works. The server
// decides what a change does; the bot shows that and never says more than it knows.

const changeFor = time.Minute // the server gives up on an unconfirmed change before this

// tgPerm binds the buttons of the permission screen to what it showed. One press uses it up.
type tgPerm struct {
	ID     string    `json:"id"` // in the buttons, so that those of an older screen do nothing
	Task   uuid.UUID `json:"task"`
	Mode   string    `json:"mode,omitempty"`
	Effect string    `json:"effect"`
	Next   string    `json:"next,omitempty"` // the mode of the next run, where the run that works has another
}

func modeAt(modes []contracts.ExecutionMode, id string) int {
	return slices.IndexFunc(modes, func(m contracts.ExecutionMode) bool { return m.ID == id })
}

// permissions shows the present mode, the others, and when a change would count.
func (b *telegram) permissions(ctx context.Context, at int64, id uuid.UUID, note string) error {
	x, err := b.read(ctx, id)
	if err != nil {
		return err
	}
	p, err := b.s.permissionOf(ctx, id)
	if err != nil {
		return err
	}
	if p == nil || len(p.Modes) < 2 {
		return b.card(ctx, at, id, "⚠️ "+b.say("Không đổi được quyền của task này.", "The permissions of this task cannot be changed."))
	}
	back := b.back(b.say("Về task", "The task"), "t:"+id.String())
	now := b.say("chưa rõ", "unknown")
	if m := deref(p.Mode); m != "" {
		now = b.modeName(ctx, m)
	}
	text := "🛡 " + strong(b.say("Quyền của task", "Permissions of the task")) + "\n" + strong(x.Title) + "\n\n" + b.say("Đang dùng: %s", "Now: %s", strong(now)) + "\n"
	if n := deref(p.NextMode); n != "" {
		text += b.say("Lượt chạy sau sẽ dùng: %s", "The next run uses: %s", strong(b.modeName(ctx, n))) + "\n"
	}
	for _, m := range p.Modes {
		text += "\n• " + strong(b.mode(first(m.Name, m.ID))) + ": " + lit(b.mode(m.Description))
	}
	if note != "" {
		note = "\n\n" + note
	}
	if c := p.Pending; c != nil {
		text += "\n\n⏳ " + b.say("Đã gửi đổi sang %s, công cụ AI chưa xác nhận. Chưa chọn thêm được.", "A change to %s was sent and is not confirmed yet. No other one can be chosen now.", strong(b.modeName(ctx, c.ToMode)))
		_, err = b.put(ctx, at, text+note, [][]tgButton{b.look(c.ID), back})
		return err
	}
	if p.Effect == "now" {
		text += "\n\n⚡ " + b.say("Đổi là có hiệu lực ngay, agent đang chạy được báo.", "A change counts now: the agent that runs is told.")
	} else {
		text += "\n\n⏭ " + lit(b.later(p.Reason))
	}
	d := &tgPerm{ID: uuid.NewString()[:8], Task: id, Mode: deref(p.Mode), Effect: p.Effect, Next: deref(p.NextMode)}
	var keys [][]tgButton
	for i, m := range p.Modes {
		// The present one changes nothing, unless the next run has another. A long ID does not fit into a button.
		if m.ID == d.Mode && d.Next == "" || len(m.ID) > 48 {
			continue
		}
		name := b.mode(first(m.Name, m.ID))
		if i == 0 {
			name = "🛡 " + name
		}
		keys = append(keys, []tgButton{{name, "o:" + d.ID + ":" + m.ID}})
	}
	if err := b.change(ctx, func(x *tgState) { x.Perm = d }); err != nil {
		return err
	}
	_, err = b.put(ctx, at, text+note, append(keys, back))
	return err
}

// permit carries out a button of the permission screen. All is looked at again, as the
// button may be old. Any mode but the most careful one needs a second yes.
func (b *telegram) permit(ctx context.Context, at int64, verb, ticket, mode string) error {
	d := b.now().Perm
	if d == nil || d.ID != ticket {
		_, err := b.put(ctx, at, b.say("Nút này không còn dùng nữa. Mở lại task để đổi quyền.", "This button is not in use any more. Open the task again to change the permissions."),
			[][]tgButton{{{"📋 " + b.say("Công việc", "Tasks"), "l:" + listOpen}}})
		return err
	}
	p, err := b.s.permissionOf(ctx, d.Task)
	if err != nil {
		return err
	}
	var i int
	switch {
	case p == nil || p.Pending != nil: // the screen says which
		return b.permissions(ctx, at, d.Task, "")
	case deref(p.Mode) != d.Mode || p.Effect != d.Effect || deref(p.NextMode) != d.Next:
		return b.permissions(ctx, at, d.Task, "⚠️ "+b.say("Task đã thay đổi từ lúc bạn xem. Chưa đổi gì, hãy chọn lại.", "The task changed since you looked. Nothing was changed; choose again."))
	}
	if i = modeAt(p.Modes, mode); i < 0 || mode == d.Mode && d.Next == "" {
		return b.permissions(ctx, at, d.Task, "⚠️ "+b.say("Chế độ này không còn chọn được.", "This mode cannot be chosen any more."))
	}
	if i > 0 && verb != "a" {
		t, err := b.asks(ctx, d.Task)
		if err != nil {
			return err
		}
		t.Modes = p.Modes
		when := b.say("Có hiệu lực ngay.", "It counts now.")
		if d.Effect != "now" {
			when = b.say("Có hiệu lực từ lượt chạy sau.", "It counts from the next run.")
		}
		_, err = b.put(ctx, at, b.warning(t, p.Modes[i])+"\n\n"+when, [][]tgButton{
			{{"⚠️ " + b.say("Đồng ý dùng", "Yes, use it"), "a:" + d.ID + ":" + mode}},
			b.back(b.say("Không đổi", "Do not change"), "v:"+d.Task.String())})
		return err
	}
	// First the mark, then the work: a second press must not change it again.
	if err := b.change(ctx, func(x *tgState) { x.Perm = nil }); err != nil {
		return err
	}
	c, err := b.s.changePermission(ctx, d.Task, mode, who(ctx).Name, "telegram", nil)
	if e := new(apiError); errors.As(err, &e) {
		return b.permissions(ctx, at, d.Task, "⚠️ "+b.reason(e.Message))
	} else if err != nil {
		return err
	}
	return b.changed(ctx, at, c)
}

// asks tells whether the provider whose modes are shown can ask during a run. Unknown counts
// as yes, which gives the general warning.
func (b *telegram) asks(ctx context.Context, task uuid.UUID) (*execTarget, error) {
	m, err := readModes(ctx, b.s.pool, task)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && m.d == nil {
		return &execTarget{Approvals: true}, nil
	}
	if err != nil {
		return nil, err
	}
	return &execTarget{Approvals: can(*m.d, contracts.ApprovalHandling)}, nil
}

// later says why a change only counts from the next run. A reason that is not known here
// is shown as it is.
func (b *telegram) later(reason string) string {
	line := b.say("Đổi sẽ có hiệu lực từ lượt chạy sau.", "A change counts from the next run.")
	if name, ok := strings.CutSuffix(reason, " cannot change the permission mode while it works, so a change counts from the next run."); ok && b.vi {
		return name + " không đổi được quyền khi đang chạy, nên đổi sẽ có hiệu lực từ lượt chạy sau."
	}
	switch t := b.reason(reason); {
	case reason == "":
		return line
	case t != reason || !b.vi:
		return t
	}
	return line + " " + reason
}

// outcome says what has become of a change.
func (b *telegram) outcome(ctx context.Context, c *permissionChange) string {
	mode := strong(b.modeName(ctx, c.ToMode))
	switch c.Status {
	case event.PermissionApplied:
		s := "✅ " + b.say("Đã đổi quyền sang %s.", "The permissions are now %s.", mode)
		if c.Withdrawn > 0 {
			s += " " + b.say("Đã thu lại %d yêu cầu xin phép đang chờ; agent sẽ hỏi lại nếu cần.", "Requests for permission that were taken back: %d. The agent asks again if needed.", c.Withdrawn)
		}
		if p, err := b.s.permissionOf(ctx, c.TaskID); err == nil && p != nil && p.Pending != nil { // a task in stages can have several runs
			s = "⏳ " + b.say("Một phần đã đổi sang %s, phần khác đang chạy chưa xác nhận.", "One run has %s now; another one that works has not confirmed it yet.", mode)
		}
		return s
	case event.PermissionPending:
		return "⏳ " + b.say("Đã gửi đổi quyền sang %s, công cụ AI chưa xác nhận.", "The change to %s was sent and is not confirmed yet.", mode)
	case event.PermissionNextRun:
		return "⏭ " + b.say("Quyền %s sẽ dùng từ lượt chạy sau.", "%s counts from the next run.", mode)
	case event.PermissionFailed:
		return "⚠️ " + b.say("Đổi quyền sang %s bị lỗi:", "The change to %s failed:", mode) + " " + lit(cut(b.reason(first(deref(c.Error), b.say("không rõ lý do", "no reason given"))), 600))
	}
	return "❔ " + b.say("Chưa rõ kết quả đổi quyền sang %s.", "It is not known what became of the change to %s.", mode)
}

func (b *telegram) look(change uuid.UUID) []tgButton {
	return []tgButton{{"🔄 " + b.say("Xem kết quả đổi quyền", "Check the change"), "z:" + change.String()}}
}

// changed shows the task with what became of a change. One that waits is looked at again.
func (b *telegram) changed(ctx context.Context, at int64, c *permissionChange) error {
	text, keys, err := b.cardOf(ctx, c.TaskID, b.outcome(ctx, c))
	if err != nil {
		return err
	}
	if c.Status == event.PermissionPending {
		keys = append([][]tgButton{b.look(c.ID)}, keys...)
	}
	if at, err = b.put(ctx, at, text, keys); err != nil {
		return err
	}
	if c.Status == event.PermissionPending {
		b.watch = &tgWatch{message: at, task: c.TaskID, change: c.ID, until: time.Now().Add(changeFor), next: time.Now().Add(watchPause)}
	}
	return nil
}

func (b *telegram) readChange(ctx context.Context, id uuid.UUID) (*permissionChange, error) {
	c := &permissionChange{ID: id}
	err := b.s.pool.QueryRow(ctx, `SELECT task_id, to_mode, status, error, withdrawn FROM permission_changes WHERE id = $1`, id).Scan(&c.TaskID, &c.ToMode, &c.Status, &c.Error, &c.Withdrawn)
	return c, err
}

// warning is what a second yes for a freer mode says.
func (b *telegram) warning(t *execTarget, m contracts.ExecutionMode) string {
	risk := b.say("Đây không phải chế độ cẩn thận nhất: agent có thể tự làm một số việc mà không hỏi bạn. Chỉ áp dụng cho task này.", "This is not the most careful mode: the agent may do some things without asking you. It is only for this task.")
	if !t.Approvals {
		risk = b.say("Đây không phải chế độ cẩn thận nhất. Với công cụ này bạn sẽ không bao giờ được hỏi: sandbox hoặc quy tắc riêng của công cụ quyết định việc gì được chạy. Chỉ áp dụng cho task này.", "This is not the most careful mode. With this tool you are never asked: the sandbox or the tool's own rules decide what runs. It is only for this task.") + "\n\n" + b.unasked(t)
	}
	return strings.Join([]string{"⚠️ " + b.say("Đổi quyền sang %s?", "Change the permissions to %s?", strong(b.mode(first(m.Name, m.ID)))), lit(b.mode(m.Description)), risk}, "\n\n")
}
