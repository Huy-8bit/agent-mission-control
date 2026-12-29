package server

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"missioncontrol/internal/plugin"
)

// The plugins: which there are and where they are on, and to switch one on or off. That needs a
// second press, which counts once, for a short time, and only for the plugin as it was shown. To
// import, configure or approve one is not possible here. What an author wrote is shown as code,
// so that nothing in it becomes a link, a command or a mark.

const plugRows = 8 // tools or places in a text; the others are counted

// tgPlug binds the yes of the confirmation to what it showed. One press uses it up.
type tgPlug struct {
	ID        string        `json:"id"`
	At        time.Time     `json:"at"`
	Plugin    uuid.UUID     `json:"plugin"`
	Workspace uuid.UUID     `json:"workspace,omitzero"` // Nil: everywhere
	On        bool          `json:"on"`
	All       bool          `json:"all,omitempty"`    // off in every place that has its own setting too
	Places    string        `json:"places,omitempty"` // with All: the places that the question was about
	Was       *bool         `json:"was,omitempty"`    // the setting of this place; nil: none
	Digest    string        `json:"digest"`
	Status    plugin.Status `json:"status"`
	Approved  *time.Time    `json:"approved,omitempty"`
}

// authored shows a text of a plugin's author.
func authored(s string, most int) string {
	if s = cut(strings.ReplaceAll(oneLine(s), "`", "'"), most); s == "" {
		return "?"
	}
	return "`" + s + "`"
}

// A button has room for 64 bytes, which two IDs in their usual form do not fit.
func tiny(id uuid.UUID) string { return base64.RawURLEncoding.EncodeToString(id[:]) }

func untiny(s string) (uuid.UUID, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return uuid.Nil, err
	}
	return uuid.FromBytes(b)
}

// plugOffAll asks to switch a plugin off everywhere and in every place with its own setting.
func plugOffAll(id uuid.UUID) string { return "T:2:" + tiny(id) }

// onPlaces is the same for the same places with an on of their own.
func onPlaces(l []PluginScope) string {
	var ids []string
	for _, x := range l {
		if id := cmp.Or(x.WorkspaceID, x.ProjectID); id != nil && x.Enabled {
			ids = append(ids, id.String())
		}
	}
	slices.Sort(ids)
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(ids, " "))))
}

func plugSwitch(id, workspace uuid.UUID, on bool) string {
	s := "T:0:"
	if on {
		s = "T:1:"
	}
	if s += tiny(id); workspace != uuid.Nil {
		s += ":" + tiny(workspace)
	}
	return s
}

// plugScreen carries out a button of this file.
func (b *telegram) plugScreen(ctx context.Context, at int64, verb, arg, tail string) error {
	id, err := uuid.Parse(arg)
	page, _ := strconv.Atoi(tail)
	switch {
	case verb == "Y":
		return b.plugDo(ctx, at, arg)
	case verb == "T":
		one, two, _ := strings.Cut(tail, ":")
		if id, err = untiny(one); err != nil {
			return nil
		}
		var workspace uuid.UUID
		if two != "" {
			if workspace, err = untiny(two); err != nil {
				return nil
			}
		}
		if arg == "2" {
			return b.plugAskAll(ctx, at, id)
		}
		return b.plugAsk(ctx, at, id, workspace, arg == "1")
	case verb == "B" && arg == "":
		return b.plugins(ctx, at, page)
	case err != nil:
		return nil
	case verb == "b":
		return b.plugPlaces(ctx, at, id, page)
	case tail == "no":
		if err := b.change(ctx, func(x *tgState) { x.Plug = nil }); err != nil {
			return err
		}
		return b.plugin(ctx, at, id, "👌 "+b.say("Không đổi gì cả.", "Nothing was changed."))
	}
	return b.plugin(ctx, at, id, "")
}

// --- words ---

func (b *telegram) plugStatus(s plugin.Status) (icon, text string) {
	switch s {
	case plugin.Approved:
		return "✅", b.say("đã duyệt", "approved")
	case plugin.Pending:
		return "🟡", b.say("chờ bạn duyệt", "waits for your approval")
	case plugin.NeedsConfig:
		return "🟡", b.say("thiếu cấu hình", "needs settings")
	case plugin.Changed:
		return "🔴", b.say("tệp trên máy đã đổi", "its files changed on the machine")
	}
	return "❔", b.say("chưa rõ", "unknown")
}

// plugIn names the place of a setting; empty is everywhere.
func (b *telegram) plugIn(x PluginScope, names map[uuid.UUID]string) string {
	name := ""
	switch {
	case x.WorkspaceID != nil:
		name = names[*x.WorkspaceID]
	case x.ProjectID != nil:
		name = b.say("dự án ", "project ") + names[*x.ProjectID]
	default:
		return ""
	}
	return first(lit(cut(oneLine(name), 40)), "?")
}

func (b *telegram) somePlaces(l []string) string {
	if n := len(l) - plugRows; n > 0 {
		return strings.Join(l[:plugRows], ", ") + " " + b.say("và %d nơi khác", "and %d more", n)
	}
	return strings.Join(l, ", ")
}

// plugLeft tells where a plugin stays on although it is switched off everywhere, or in a
// workspace. Empty: nowhere.
func (b *telegram) plugLeft(ctx context.Context, p *Plugin, names map[uuid.UUID]string, workspace uuid.UUID) (string, error) {
	left, err := b.s.stillOn(ctx, p.Scopes, workspace)
	if err != nil || len(left) == 0 {
		return "", err
	}
	var l []string
	for _, x := range left {
		l = append(l, b.plugIn(x, names))
	}
	return "⚠️ " + b.say("Vẫn bật ở %d nơi có cài đặt riêng: %s.", "It stays on in %d places with a setting of their own: %s.", len(l), b.somePlaces(l)), nil
}

func (b *telegram) offAll() string {
	return "⏹ " + b.say("Tắt ở tất cả các nơi", "Switch off in all places")
}

// plugWhere says where a plugin is on.
func (b *telegram) plugWhere(p *Plugin, names map[uuid.UUID]string) string {
	all, on, off := false, []string{}, []string{}
	for _, x := range p.Scopes {
		name := b.plugIn(x, names)
		if name == "" {
			all = x.Enabled
		} else if x.Enabled {
			on = append(on, name)
		} else {
			off = append(off, name)
		}
	}
	some := b.somePlaces
	out := b.say("tắt", "off")
	if all {
		out = b.say("bật ở mọi nơi", "on everywhere")
	}
	if len(on) > 0 {
		if all {
			out += "; " + b.say("bật riêng ở: ", "on by itself in: ") + some(on)
		} else {
			out = b.say("chỉ bật ở: ", "on only in: ") + some(on)
		}
	}
	if len(off) > 0 {
		out += "; " + b.say("tắt ở: ", "off in: ") + some(off)
	}
	return out
}

func (b *telegram) plugName(p *Plugin) string {
	return strong(cut(p.Key, 40)) + " " + authored(p.Version, 30)
}

// plugMay says what a plugin brings and may do, in the words of its author.
func (b *telegram) plugMay(p *Plugin) string {
	var t strings.Builder
	t.WriteString(b.say("Công cụ:", "Tools:"))
	for i, x := range p.Manifest.Tools {
		if i == plugRows {
			t.WriteString("\n" + b.say("và %d công cụ khác", "and %d more", len(p.Manifest.Tools)-i))
			break
		}
		t.WriteString("\n• " + authored(x.Name, 64))
		if !x.ReadOnly {
			t.WriteString(" ✏️ " + b.say("có thể ghi", "can write"))
		}
	}
	hosts := b.say("tác giả không nêu", "the author does not say")
	if p.Manifest.Hosts != nil {
		hosts = b.say("không", "none")
		var l []string
		for i, h := range p.Manifest.Hosts {
			if i == plugRows {
				l = append(l, b.say("và %d nơi khác", "and %d more", len(p.Manifest.Hosts)-i))
				break
			}
			l = append(l, authored(h, 60))
		}
		if len(l) > 0 {
			hosts = strings.Join(l, ", ")
		}
	}
	files := map[string]string{plugin.FilesNone: b.say("không", "none"), plugin.FilesRead: b.say("đọc", "read"), plugin.FilesWrite: b.say("đọc và ghi", "read and write")}[p.Manifest.Permissions.Files]
	run := b.say("không", "no")
	if p.Manifest.Permissions.Commands {
		run = b.say("có", "yes")
	}
	t.WriteString("\n" + b.say("Mạng: ", "Network: ") + hosts + "\n" + b.say("Tệp: ", "Files: ") + first(files, "?") + " · " + b.say("Chạy lệnh: ", "Commands: ") + run)
	return t.String()
}

// --- screens ---

func (b *telegram) plugins(ctx context.Context, at int64, page int) error {
	l, err := b.s.ListPlugins(ctx)
	if err != nil {
		return err
	}
	names, err := b.s.placeNames(ctx, l...)
	if err != nil {
		return err
	}
	of := max(1, (len(l)+tgRows-1)/tgRows)
	page = min(max(page, 0), of-1)
	text := "🧩 " + strong(b.say("Plugin", "Plugins")) + "\n"
	var keys [][]tgButton
	for i := page * tgRows; i < min(len(l), (page+1)*tgRows); i++ {
		p := &l[i]
		icon, state := b.plugStatus(p.Status)
		text += "\n" + icon + " " + b.plugName(p) + "\n      " + state + " · " + b.plugWhere(p, names) + " · 💻 " + lit(cut(oneLine(p.MachineName), 40))
		keys = append(keys, []tgButton{{icon + " " + cut(p.Key, 40), "B:" + p.ID.String()}})
	}
	if len(l) == 0 {
		text += "\n" + b.say("Chưa có plugin nào.", "No plugin yet.")
	}
	text += "\n\n" + b.plugElse()
	_, err = b.put(ctx, at, text, grid(append(keys, pager(page, of, func(n int) string { return fmt.Sprintf("B::%d", n) }),
		[]tgButton{{"🔄 " + b.say("Làm mới", "Refresh"), fmt.Sprintf("B::%d", page)}, {"🏠", "m:"}})...))
	return err
}

func (b *telegram) plugElse() string {
	return b.say("Ở đây chỉ xem và bật/tắt được. Thêm, cập nhật, cấu hình, duyệt hay xoá: mở trang Plugin & Skill hoặc Config trong ứng dụng web.", "Here you can only look and switch. To add, update, configure, approve or delete: open the page Plugins & skills or Config in the web app.")
}

// plugOf returns a plugin, or nil after it told the person that it is gone.
func (b *telegram) plugOf(ctx context.Context, at int64, id uuid.UUID) (*Plugin, map[uuid.UUID]string, error) {
	p, err := b.s.GetPlugin(ctx, id)
	if status(err) == 404 {
		_, err = b.put(ctx, at, "⚠️ "+b.say("Plugin này không còn nữa. Không đổi gì cả.", "This plugin is not there any more. Nothing was changed."), [][]tgButton{{{"🧩 " + b.say("Plugin", "Plugins"), "B:"}, {"🏠", "m:"}}})
		return nil, nil, err
	}
	if err != nil {
		return nil, nil, err
	}
	names, err := b.s.placeNames(ctx, *p)
	return p, names, err
}

// plugAt returns the setting of a place itself and what counts there.
func plugAt(p *Plugin, workspace uuid.UUID) (own *bool, on bool) {
	for i, x := range p.Scopes {
		if x.ProjectID == nil && (x.WorkspaceID == nil && workspace == uuid.Nil || x.WorkspaceID != nil && *x.WorkspaceID == workspace) {
			own = &p.Scopes[i].Enabled
		}
	}
	return own, switchedOn(p.Scopes, workspace, nil)
}

func (b *telegram) plugin(ctx context.Context, at int64, id uuid.UUID, note string) error {
	p, names, err := b.plugOf(ctx, at, id)
	if err != nil || p == nil {
		return err
	}
	icon, state := b.plugStatus(p.Status)
	text := "🧩 " + b.plugName(p) + "\n" + icon + " " + state + " · 💻 " + lit(cut(oneLine(p.MachineName), 40)) + "\n" + b.say("Đang: ", "Now: ") + b.plugWhere(p, names) + "\n\n" +
		authored(p.Manifest.Description, 300) + "\n\n" + b.plugMay(p)
	if len(p.Secrets) > 0 { // names only
		var set, missing []string
		for _, x := range p.Secrets {
			if x.Set {
				set = append(set, authored(x.Name, 40))
			} else {
				missing = append(missing, authored(x.Name, 40))
			}
		}
		if len(set) > 0 {
			text += "\n" + b.say("Secret đã đặt: ", "Secrets that are set: ") + strings.Join(set[:min(len(set), plugRows)], ", ")
		}
		if len(missing) > 0 {
			text += "\n" + b.say("Secret còn thiếu: ", "Secrets that are missing: ") + strings.Join(missing[:min(len(missing), plugRows)], ", ")
		}
	}
	if p.Status != plugin.Approved {
		text += "\n\n" + b.say("Plugin chưa được duyệt nên không chạy và không bật được.", "It is not approved, so it does not run and cannot be switched on.")
	}
	var keys [][]tgButton
	if _, on := plugAt(p, uuid.Nil); on {
		keys = append(keys, []tgButton{{"⏸ " + b.say("Tắt ở mọi nơi", "Switch off everywhere"), plugSwitch(id, uuid.Nil, false)}})
	} else if p.Status == plugin.Approved {
		keys = append(keys, []tgButton{{"▶️ " + b.say("Bật ở mọi nơi", "Switch on everywhere"), plugSwitch(id, uuid.Nil, true)}})
	}
	if left, err := b.s.stillOn(ctx, p.Scopes, uuid.Nil); err != nil {
		return err
	} else if len(left) > 0 {
		keys = append(keys, []tgButton{{b.offAll(), plugOffAll(id)}})
	}
	text += "\n\n" + b.plugElse()
	if note != "" {
		text += "\n\n" + note
	}
	_, err = b.put(ctx, at, text, grid(append(keys, []tgButton{{"📂 " + b.say("Theo workspace", "By workspace"), "b:" + id.String()}},
		[]tgButton{{"⬅️ " + b.say("Plugin", "Plugins"), "B:"}, {"🔄 " + b.say("Làm mới", "Refresh"), "B:" + id.String()}, {"🏠", "m:"}})...))
	return err
}

// plugPlaces shows the workspaces, each with a button for the opposite of what counts there.
func (b *telegram) plugPlaces(ctx context.Context, at int64, id uuid.UUID, page int) error {
	p, _, err := b.plugOf(ctx, at, id)
	if err != nil || p == nil {
		return err
	}
	rows, err := b.s.pool.Query(ctx, `SELECT id, name FROM workspaces WHERE archived_at IS NULL ORDER BY lower(name), id`)
	if err != nil {
		return err
	}
	type place struct {
		ID   uuid.UUID
		Name string
	}
	l, err := pgx.CollectRows(rows, pgx.RowToStructByPos[place])
	if err != nil {
		return err
	}
	of := max(1, (len(l)+tgRows-1)/tgRows)
	page = min(max(page, 0), of-1)
	text := "🧩 " + b.plugName(p) + "\n" + b.say("Cài đặt của workspace được ưu tiên hơn cài đặt chung, của dự án được ưu tiên hơn workspace.", "A setting of a workspace goes before the one for everywhere, and that of a project before its workspace.") + "\n"
	var keys [][]tgButton
	for _, w := range l[page*tgRows : min(len(l), (page+1)*tgRows)] {
		own, on := plugAt(p, w.ID)
		state, to := b.say("tắt", "off"), "▶️ "+b.say("Bật: ", "On: ")
		if on {
			state, to = b.say("bật", "on"), "⏸ "+b.say("Tắt: ", "Off: ")
		}
		if own == nil {
			state += " " + b.say("(theo cài đặt chung)", "(as everywhere)")
		}
		text += "\n• " + strong(cut(oneLine(w.Name), 60)) + ": " + state
		if on || p.Status == plugin.Approved {
			keys = append(keys, []tgButton{{to + cut(oneLine(w.Name), 40), plugSwitch(id, w.ID, !on)}})
		}
	}
	if p.Status != plugin.Approved {
		text += "\n\n" + b.say("Plugin chưa được duyệt nên không chạy và không bật được.", "It is not approved, so it does not run and cannot be switched on.")
	}
	_, err = b.put(ctx, at, text, grid(append(keys, pager(page, of, func(n int) string { return fmt.Sprintf("b:%s:%d", id, n) }), b.back(b.say("Về plugin", "The plugin"), "B:"+id.String()))...))
	return err
}

// plugPlace names a place, or returns "" if the workspace is gone.
func (b *telegram) plugPlace(ctx context.Context, workspace uuid.UUID) (string, error) {
	if workspace == uuid.Nil {
		return b.say("ở mọi nơi", "everywhere"), nil
	}
	var name string
	err := b.s.pool.QueryRow(ctx, `SELECT name FROM workspaces WHERE id = $1`, workspace).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return b.say("trong workspace ", "in the workspace ") + strong(cut(oneLine(name), 60)), err
}

// plugAsk is the question before a change. Its yes is good for exactly what it shows.
func (b *telegram) plugAsk(ctx context.Context, at int64, id, workspace uuid.UUID, on bool) error {
	p, names, err := b.plugOf(ctx, at, id)
	if err != nil || p == nil {
		return err
	}
	place, err := b.plugPlace(ctx, workspace)
	if err != nil {
		return err
	}
	own, now := plugAt(p, workspace)
	switch {
	case place == "":
		return b.plugin(ctx, at, id, "⚠️ "+b.say("Workspace này không còn nữa.", "This workspace is not there any more."))
	case on && p.Status != plugin.Approved:
		return b.plugin(ctx, at, id, "⚠️ "+b.say("Chưa bật được: plugin này cần được duyệt trước.", "Not possible: this plugin has to be approved first."))
	case on == now:
		return b.plugin(ctx, at, id, b.say("Plugin đã ở trạng thái đó rồi.", "It is like that already."))
	}
	ask, yes := b.say("Tắt %s %s?", "Switch %s off %s?", b.plugName(p), place), "⏸ "+b.say("Có, tắt", "Yes, switch it off")
	if on {
		ask, yes = b.say("Bật %s %s?", "Switch %s on %s?", b.plugName(p), place), "▶️ "+b.say("Có, bật", "Yes, switch it on")
	}
	text := "🧩 " + ask + "\n💻 " + lit(cut(oneLine(p.MachineName), 40))
	if on {
		text += "\n\n" + b.plugMay(p) + "\n\n⚠️ " + b.say("Đây là khai báo của tác giả, không phải rào chặn. Plugin là chương trình chạy trên máy đó với quyền của bạn.", "This is what the author says, not a barrier. A plugin is a program that runs on that machine with your rights.")
	}
	left := ""
	if !on {
		if left, err = b.plugLeft(ctx, p, names, workspace); err != nil {
			return err
		}
		if left != "" {
			text += "\n\n" + left
		}
	}
	text += "\n\n" + b.plugNext()
	if workspace != uuid.Nil {
		text += " " + b.say("Từ đó workspace này có cài đặt riêng, không theo cài đặt chung nữa.", "From then on this workspace has a setting of its own and does not follow the one for everywhere.")
	}
	d := &tgPlug{ID: uuid.NewString()[:8], At: time.Now().UTC().Round(0), Plugin: id, Workspace: workspace, On: on, Was: own, Digest: p.Digest, Status: p.Status, Approved: p.ApprovedAt}
	var more [][]tgButton
	if left != "" && workspace == uuid.Nil {
		more = [][]tgButton{{{b.offAll(), plugOffAll(id)}}} // with a question of its own
	}
	return b.plugConfirm(ctx, at, text, yes, d, more...)
}

func (b *telegram) plugNext() string {
	return b.say("Có hiệu lực từ lượt chạy sau; lượt đang chạy giữ nguyên.", "It counts from the next run; a run that works keeps what it has.")
}

// plugConfirm shows a question. d is what its yes is good for.
func (b *telegram) plugConfirm(ctx context.Context, at int64, text, yes string, d *tgPlug, more ...[]tgButton) error {
	if err := b.change(ctx, func(x *tgState) { x.Plug = d }); err != nil {
		return err
	}
	text += " " + b.say("Nút đồng ý có hiệu lực trong %d giây.", "The yes button works for %d seconds.", int(powerYes.Seconds()))
	_, err := b.put(ctx, at, text, append([][]tgButton{{{yes, "Y:" + d.ID}, {b.say("Không", "No"), "B:" + d.Plugin.String() + ":no"}}}, more...))
	return err
}

// plugAskAll is the question before a plugin goes off in all places.
func (b *telegram) plugAskAll(ctx context.Context, at int64, id uuid.UUID) error {
	p, names, err := b.plugOf(ctx, at, id)
	if err != nil || p == nil {
		return err
	}
	left, err := b.s.stillOn(ctx, p.Scopes, uuid.Nil)
	if err != nil {
		return err
	}
	own, now := plugAt(p, uuid.Nil)
	if len(left) == 0 && !now {
		return b.plugin(ctx, at, id, b.say("Plugin đã tắt ở tất cả các nơi rồi.", "It is off in all places already."))
	}
	text := "🧩 " + b.say("Tắt %s ở tất cả các nơi?", "Switch %s off in all places?", b.plugName(p)) + "\n💻 " + lit(cut(oneLine(p.MachineName), 40)) + "\n" + b.say("Đang: ", "Now: ") + b.plugWhere(p, names) +
		"\n\n" + b.say("Cài đặt chung và cài đặt riêng của mọi workspace, dự án đang bật đều chuyển sang tắt. Muốn dùng lại ở nơi có cài đặt riêng, phải bật ở chính nơi đó.",
		"The setting for everywhere and that of every workspace and project where it is on become off. To use it again in a place with its own setting, switch it on there.") + "\n\n" + b.plugNext()
	return b.plugConfirm(ctx, at, text, "⏹ "+b.say("Có, tắt ở tất cả", "Yes, off in all places"), &tgPlug{ID: uuid.NewString()[:8], At: time.Now().UTC().Round(0), Plugin: id, All: true, Places: onPlaces(p.Scopes),
		Was: own, Digest: p.Digest, Status: p.Status, Approved: p.ApprovedAt})
}

const plugChanged = "The plugin changed after the question."

// plugDo takes the yes.
func (b *telegram) plugDo(ctx context.Context, at int64, ticket string) error {
	d := b.now().Plug
	if d != nil && d.ID == ticket {
		// First the mark, then the work: a second press must not do it again.
		if err := b.change(ctx, func(x *tgState) { x.Plug = nil }); err != nil {
			return err
		}
	}
	if d == nil || d.ID != ticket || !fresh(d.At) {
		_, err := b.put(ctx, at, "⌛️ "+b.say("Nút này đã quá hạn hoặc đã dùng rồi, nên lần bấm này không đổi gì cả. Nếu vẫn muốn, hãy mở lại plugin và xác nhận lần nữa.", "This button is out of date or was used already, so this press changed nothing. If you still want it, open the plugin again and confirm once more."),
			[][]tgButton{{{"🧩 " + b.say("Plugin", "Plugins"), "B:"}}})
		return err
	}
	c := PluginSwitch{Enabled: &d.On, AllPlaces: d.All}
	if d.Workspace != uuid.Nil {
		c.WorkspaceID = &d.Workspace
	}
	p, err := b.s.switchPlugin(ctx, d.Plugin, c, viaTelegram, func(tx pgx.Tx, now pluginNow) (string, error) {
		var own *bool
		if err := tx.QueryRow(ctx, `SELECT (SELECT enabled FROM plugin_scopes WHERE plugin_id = $1 AND workspace_id IS NOT DISTINCT FROM $2 AND project_id IS NULL)`, d.Plugin, c.WorkspaceID).Scan(&own); err != nil {
			return "", err
		}
		if now.Digest != d.Digest || now.Status != d.Status || !sameTime(now.ApprovedAt, d.Approved) || (own == nil) != (d.Was == nil) || own != nil && *own != *d.Was {
			return "", conflict(plugChanged)
		}
		if d.All {
			rows, err := tx.Query(ctx, `SELECT workspace_id, project_id, enabled FROM plugin_scopes WHERE plugin_id = $1`, d.Plugin)
			if err != nil {
				return "", err
			}
			var x PluginScope
			var l []PluginScope
			if _, err := pgx.ForEachRow(rows, []any{&x.WorkspaceID, &x.ProjectID, &x.Enabled}, func() error { l = append(l, x); return nil }); err != nil {
				return "", err
			}
			if onPlaces(l) != d.Places {
				return "", conflict(plugChanged)
			}
		}
		return who(ctx).Name, nil
	})
	note := "✅ " + b.say("Đã tắt.", "It is off.")
	if d.On {
		note = "✅ " + b.say("Đã bật.", "It is on.")
	}
	if e := new(apiError); errors.As(err, &e) {
		note = "⚠️ " + b.say("Chưa đổi gì.", "Nothing was changed.") + " " + b.reason(e.Message)
	} else if err != nil {
		return err
	} else if d.All {
		note = "✅ " + b.say("Đã tắt ở tất cả các nơi.", "It is off in all places.")
	} else if !d.On {
		names, err := b.s.placeNames(ctx, *p)
		if err != nil {
			return err
		}
		left, err := b.plugLeft(ctx, p, names, d.Workspace)
		if err != nil {
			return err
		}
		if left != "" {
			note = "✅ " + b.say("Đã tắt cài đặt này.", "This setting is off.") + "\n" + left
		}
	}
	return b.plugin(ctx, at, d.Plugin, note)
}

// --- the request of the assistant ---

// plugs says whether this is the plugin tool of our own assistant.
func (x tgApproval) plugs() bool { return x.Mine && pluginTool.MatchString(x.Tool) }

// plugWanted names what the assistant asks for, which holds only IDs. what is the whole
// question, line only the change. Both are empty if the request cannot be read.
func (b *telegram) plugWanted(ctx context.Context, input map[string]any) (line, what string, err error) {
	c, ok := readPluginCall(input)
	if !ok {
		return "", "", nil
	}
	p, err := b.s.GetPlugin(ctx, c.Plugin)
	if status(err) == 404 {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	place, err := b.plugPlace(ctx, c.Workspace)
	if c.Project != uuid.Nil {
		var name string
		err = b.s.pool.QueryRow(ctx, `SELECT name FROM projects WHERE id = $1`, c.Project).Scan(&name)
		if place = b.say("trong dự án ", "in the project ") + strong(cut(oneLine(name), 60)); errors.Is(err, pgx.ErrNoRows) {
			place, err = "", nil
		}
	}
	if err != nil || place == "" {
		return "", "", err
	}
	line = "🧩 " + b.say("Tắt %s %s", "Switch %s off %s", b.plugName(p), place)
	if c.Enabled {
		line = "🧩 " + b.say("Bật %s %s", "Switch %s on %s", b.plugName(p), place)
	}
	icon, state := b.plugStatus(p.Status)
	what = line + "\n💻 " + lit(cut(oneLine(p.MachineName), 40)) + " · " + icon + " " + state
	if c.Enabled {
		what += "\n\n" + b.plugMay(p)
		if p.Status != plugin.Approved {
			what += "\n\n⚠️ " + b.say("Plugin chưa được duyệt nên đồng ý cũng sẽ bị từ chối.", "It is not approved, so a yes would be refused.")
		}
	} else if c.Project == uuid.Nil {
		names, err := b.s.placeNames(ctx, *p)
		if err != nil {
			return "", "", err
		}
		left, err := b.plugLeft(ctx, p, names, c.Workspace)
		if err != nil {
			return "", "", err
		}
		if left != "" {
			what += "\n\n" + left
		}
	}
	return line, what, nil
}
