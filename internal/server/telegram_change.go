package server

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// The preview of a change that the assistant proposes, for a phone: what it is about, what
// speaks against it, what uses the thing, and then before and after line by line.

const (
	changeText  = 260  // characters of one side of a line
	changeRoom  = 3000 // characters of the whole text; the rest is counted
	changeNames = 8    // of what uses the thing
)

// changes returns the tool with a preview that our own assistant wants to use, or "".
func (x tgApproval) changes() string {
	if !x.Mine {
		return ""
	}
	return changeToolOf(x.Tool)
}

// changeHead names what would happen, in one line.
func (b *telegram) changeHead(p *proposal) string {
	icon, verb := "⚡️", b.say("Thực hiện trên", "Act on")
	switch p.Kind {
	case changeCreate:
		icon, verb = "➕", b.say("Tạo", "Create")
	case changeUpdate:
		icon, verb = "✏️", b.say("Sửa", "Change")
	case changeDelete:
		icon, verb = "🗑", b.say("Xoá", "Delete")
	}
	line := icon + " " + strong(verb+" "+b.changeThing(p.Target.Type))
	if p.Target.Type != "settings" {
		line += " · " + strong(first(cut(oneLine(p.Target.Name), 80), b.say("không rõ tên", "name not known")))
	}
	return line
}

func (b *telegram) changeThing(kind string) string {
	if w, ok := changeThings[kind]; ok {
		return b.say(w[0], w[1])
	}
	return lit(kind)
}

// changeLine is changeHead for a request, or "" if it cannot be told.
func (b *telegram) changeLine(ctx context.Context, x tgApproval) string {
	p, err := b.s.preview(ctx, x.changes(), x.Run, x.Input)
	if err != nil {
		return ""
	}
	return b.changeHead(p)
}

// changeWanted is the whole question. A failure must not hide the request, so it says that.
func (b *telegram) changeWanted(ctx context.Context, x tgApproval) string {
	p, err := b.s.preview(ctx, x.changes(), x.Run, x.Input)
	if err != nil {
		b.s.log.Warn("telegram: no preview of a change", "tool", x.Tool, "error", err)
		return b.exactly(x.Action) + "\n\n⚠️ " + b.say("Không xem trước được thay đổi này, nên không rõ nó làm gì. Nên từ chối.", "This change cannot be previewed, so it is not known what it does. Better refuse it.")
	}
	if !x.Open { // before and after are over; what is true now is another matter
		return b.changeHead(p)
	}
	if x.Input == nil && p.refused == nil { // all that is known of what is asked for
		return b.changeCard(p) + "\n\n" + b.exactly(x.Action)
	}
	return b.changeCard(p)
}

func (b *telegram) changeCard(p *proposal) string {
	text := b.changeHead(p)
	if p.Problem != nil {
		text += "\n\n⛔️ " + strong(b.say("Đồng ý cũng sẽ bị từ chối:", "A yes would be refused:")) + " " + b.sentence(*p.Problem) + " " + b.say("Nên từ chối.", "Better refuse it.")
	}
	if len(p.UsedBy) > 0 {
		text += "\n\n⚠️ " + strong(b.say("Đang được dùng bởi:", "Used by:"))
		for i, u := range p.UsedBy {
			if i == changeNames {
				text += "\n• " + b.say("và %d nơi khác", "and %d more", len(p.UsedBy)-i)
				break
			}
			text += "\n• " + b.changeThing(u.Type) + " " + authored(u.Name, 60)
		}
	}
	for i, n := range p.Notes {
		if i == 0 {
			text += "\n"
		}
		text += "\nℹ️ " + b.sentence(n)
	}
	group := ""
	for i, r := range p.Rows {
		line := ""
		if g := deref(r.Group); g != group {
			group = g
			line = "\n\n" + strong(b.say("Bước", "Stage")+" "+cut(oneLine(g), 60))
		} else if i == 0 {
			line = "\n"
		}
		line += "\n" + b.changeRow(p.Kind, r)
		if utf8.RuneCountInString(text)+utf8.RuneCountInString(line) > changeRoom {
			return text + "\n\n⚠️ " + b.say("Còn %d dòng thay đổi không hiện ở đây. Xem đủ trong ứng dụng web trước khi cho phép.", "%d more lines of the change are not shown. See all of it in the web app before you allow it.", len(p.Rows)-i)
		}
		text += line
	}
	return text
}

// changeRow shows one field: in one line if it is short, else before and after below each other.
func (b *telegram) changeRow(kind string, r changeRow) string {
	name := "• " + b.changeField(r.Field)
	before, after := b.changeValue(r.Field, r.Before), b.changeValue(r.Field, r.After)
	switch {
	case r.Before == nil && r.After == nil:
		return name
	case r.Before == nil:
		added := ": "
		if kind == changeUpdate {
			added = " (" + b.say("mới", "new") + "): "
		}
		return name + added + b.changeSide(after, 0)
	case r.After == nil:
		if kind == changeUpdate {
			name += " (" + b.say("bỏ", "removed") + ")"
		}
		return name + ": " + b.changeSide(before, 0)
	}
	if utf8.RuneCountInString(before)+utf8.RuneCountInString(after) <= 60 {
		return name + ": " + authored(before, 60) + " → " + authored(after, 60)
	}
	from := differs(before, after)
	return name + "\n   " + b.say("Trước: ", "Before: ") + b.changeSide(before, from) + "\n   " + b.say("Sau: ", "After: ") + b.changeSide(after, from)
}

// differs returns where two texts part, with a few characters before it, so that a cut does not
// show two sides that look the same.
func differs(a, b string) int {
	x, y := []rune(a), []rune(b)
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	if max(len(x), len(y)) <= changeText {
		return 0
	}
	return max(0, n-30)
}

// changeSide shows a text from a place on, and says how much is missing.
func (b *telegram) changeSide(s string, from int) string {
	l := []rune(s)
	from = min(from, len(l))
	part, lead := l[from:], ""
	if from > 0 {
		lead = "…"
	}
	missing := from
	if n := len(part) - changeText; n > 0 {
		missing += n
		part = part[:changeText]
	}
	out := authored(lead+string(part), changeText+1)
	if missing > 0 {
		out += " " + b.say("(cắt bớt, còn %d ký tự)", "(cut, %d more characters)", missing)
	}
	return out
}

func (b *telegram) changeField(field string) string {
	if w, ok := changeFieldNames[field]; ok {
		return b.say(w[0], w[1])
	}
	return lit(field)
}

func (b *telegram) changeValue(field string, v any) string {
	switch v := v.(type) {
	case nil:
		return b.say("không có", "none")
	case bool:
		if v {
			return b.say("có", "yes")
		}
		return b.say("không", "no")
	case string:
		if v = oneLine(v); v == "" {
			if field == "model" || field == "effort" {
				return b.say("mặc định", "default")
			}
			return b.say("trống", "empty")
		}
		return v
	case []string:
		if len(v) == 0 {
			if field == "waits_for" {
				return b.say("không chờ ai", "nobody")
			}
			return b.say("trống", "empty")
		}
		return oneLine(strings.Join(v, ", "))
	case int:
		return itoa(v)
	}
	j, _ := json.Marshal(v)
	return oneLine(string(j))
}

// changeThings and changeFieldNames are Vietnamese and English.
var changeThings = map[string][2]string{
	"workflow": {"quy trình", "workflow"}, "role": {"vai trò agent", "agent role"}, "settings": {"cài đặt chung", "settings"}, "workspace": {"workspace", "workspace"}, "project": {"dự án", "project"},
	"repository": {"repository", "repository"}, "machine": {"máy", "machine"}, "task": {"task", "task"}, "session": {"phiên", "session"}, "file": {"tệp", "file"}, "message": {"tin nhắn", "message"},
	"inbox": {"mục trong hộp thư", "inbox entry"}, "knowledge": {"kiến thức", "knowledge"},
}

var changeFieldNames = map[string][2]string{
	"name": {"Tên", "Name"}, "key": {"Khoá", "Key"}, "description": {"Mô tả", "Description"}, "instructions": {"Hướng dẫn", "Instructions"}, "role": {"Vai trò", "Role"}, "model": {"Model", "Model"}, "effort": {"Mức suy nghĩ", "Effort"},
	"gate": {"Chờ người duyệt", "A person approves"}, "verdict": {"Phải đạt PASS", "Needs PASS"}, "waits_for": {"Chờ bước", "Waits for"}, "position": {"Vị trí", "Position"},
	"read_only": {"Không sửa file", "Does not edit files"}, "subagent": {"Dùng làm agent phụ", "Offered as a sub-agent"}, "tools": {"Tool", "Tools"}, "skills": {"Skill", "Skills"},
	"retention_days": {"Giữ sự kiện, ngày (0: mãi mãi)", "Keep events, days (0: for ever)"}, "raw_retention_days": {"Giữ dữ liệu gốc, ngày", "Keep raw data, days"}, "max_concurrent_executions": {"Số task chạy cùng lúc", "Tasks at the same time"},
	"approval_timeout_sec": {"Thời gian chờ duyệt, giây", "Time to approve, seconds"}, "stale_after_min": {"Coi là mất tín hiệu sau, phút", "Counts as stale after, minutes"}, "attachment_days": {"Giữ tệp không dùng, ngày (0: mãi mãi)", "Keep unused files, days (0: for ever)"},
	"title": {"Tên task", "Title"}, "acceptance_criteria": {"Tiêu chí hoàn thành", "Acceptance criteria"}, "workspace": {"Workspace", "Workspace"}, "workflow": {"Quy trình", "Workflow"}, "project": {"Dự án", "Project"},
	"folder": {"Thư mục", "Folder"}, "provider": {"Công cụ AI", "AI tool"}, "permission_mode": {"Quyền", "Permissions"}, "team": {"Cách chia việc", "Team"}, "files": {"Tệp", "Files"},
	"priority": {"Độ ưu tiên", "Priority"}, "tags": {"Nhãn", "Tags"}, "message": {"Tin nhắn", "Message"}, "status": {"Trạng thái", "Status"}, "reason": {"Lý do", "Reason"}, "machine": {"Máy", "Machine"},
	"notify.approval": {"Báo khi agent xin phép", "Notify: an agent asks"}, "notify.task_failed": {"Báo khi task thất bại", "Notify: a task failed"}, "notify.task_waiting": {"Báo khi task chờ bạn", "Notify: a task waits"}, "notify.machine_offline": {"Báo khi máy mất kết nối", "Notify: a machine is offline"},
}

// changeSentences are the notes and problems of proposals. %s stands for a name, in the same order.
var changeSentences = [][2]string{
	{staleChange, "Nó đã thay đổi sau khi trợ lý đọc. Hãy nhờ trợ lý đọc lại rồi hỏi lại nếu bạn vẫn muốn."},
	{nothingToDo, "Yêu cầu này không đổi gì cả."},
	{unknownInput, "Không rõ trợ lý xin làm gì, vì collector trên máy này chỉ lưu thông tin tóm tắt. Hãy tự đổi trong ứng dụng web."},
	{secretInput, "Trong yêu cầu có chữ giống mật khẩu hoặc token, hoặc một phần đã bị che. Trợ lý không được xử lý thông tin bí mật. Hãy bỏ phần đó hoặc tự đổi trong ứng dụng web."},
	{shortened, "Nội dung quá dài nên không hiện đủ được. Hãy chia nhỏ hoặc đổi trong ứng dụng web."},
	{forNewTasks, "Áp dụng cho task mới. Task đã có giữ các bước cũ."},
	{keepStages, "Task đã có giữ các bước cũ."},
	{forNewRuns, "Áp dụng cho các lượt chạy bắt đầu từ bây giờ. Lượt đang chạy hoặc đang chờ giữ nguyên."},
	{losesDefault, "Các dự án đang dùng sẽ không còn quy trình mặc định."},
	{stagesLoseRole, "Task còn bước dùng vai trò này sẽ không bắt đầu được bước đó nữa."},
	{mayEditFiles, "Agent có vai trò này sẽ sửa được file."},
	{onlyFirstUsers, "Còn nhiều nơi khác đang dùng mà không liệt kê hết ở đây."},
	{waitsAreStored, "Với một số bước, chỉ cách ghi việc chờ thay đổi, còn hiện tại chờ bước nào vẫn như cũ."},
	{deletesEvents, "Sự kiện, bước, thay đổi file và thông báo cũ hơn sẽ bị xoá hẳn."},
	{deletesRaw, "Dữ liệu gốc của công cụ AI cũ hơn sẽ bị xoá hẳn."},
	{deletesFiles, "Tệp cũ hơn mà không nơi nào dùng sẽ bị xoá hẳn."},
	{ownTalk, "Đây là cuộc trò chuyện với trợ lý, không phải task."},
	{startsAtOnce, "Agent sẽ bắt đầu làm ngay."},
	{startsLater, "Task chỉ được tạo, chưa có agent nào chạy."},
	{startsOver, "Task làm lại từ đầu trong một cuộc trò chuyện mới."},
	{startsStages, "Các bước chưa xong sẽ chạy lần lượt."},
	{freerMode, "Với chế độ quyền này, agent hỏi bạn ít hơn so với chế độ cẩn thận nhất."},
	{stagesKeep, "Các bước của task vẫn thuộc dự án cũ."},
	{tellsAgent, "Agent đang chạy sẽ được báo về yêu cầu mới."},
	{agentStops, "Agent sẽ dừng sau vài giây. Phần đã làm được giữ nguyên."},
	{runLeaves, "Lượt chạy đang chờ sẽ ra khỏi hàng đợi. Chưa có gì bắt đầu."},
	{approvesResult, "Việc này đồng nghĩa duyệt kết quả."},
	{unseenInput, "Collector trên máy này chỉ lưu thông tin tóm tắt, nên không hiện được chính xác trợ lý xin làm gì."},
	{noSuchTask, "Task này không tồn tại."},
	{noSuchWorkflow, "Quy trình này không còn nữa."},
	{noSuchRole, "Vai trò này không còn nữa."},
	{roleKeyTaken, "Khoá này đã có vai trò khác dùng."},
	{workflowNameTaken, "Tên này đã có quy trình khác dùng."},
	{roleStays, "Vai trò này có sẵn trong app hoặc đang được một quy trình dùng, nên không xoá được."},
	{workflowStays, "Quy trình này có sẵn trong app nên không xoá được."},
	{noStage, "Không có bước nào có khoá %s."},
	{stageExists, "Đã có bước với khoá %s."},
	{stageGone, "Bước %s đã bị bỏ trong cùng yêu cầu."},
	{addNeeds, "Bước mới %s cần có tên và vai trò."},
	{updateNeeds, "Không rõ cần đổi gì ở bước %s."},
	{removeOnly, "Yêu cầu bỏ bước %s có thông tin thừa."},
	{moveNeeds, "Yêu cầu chuyển bước %s thiếu vị trí hoặc có thông tin thừa."},
	{onePlace, "Bước %s chỉ được có một vị trí."},
	{ownPlace, "Bước %s không thể đứng cạnh chính nó."},
	{waitsForGone, "Bước %s đang chờ %s, là bước sẽ bị bỏ. Cần nói rõ khi đó nó chờ bước nào."},
	{waitsForLater, "Bước %s đang chờ %s, là bước sẽ không còn đứng trước nó. Cần nói rõ khi đó nó chờ bước nào."},
	{waitsUnknown, "Bước %s không chờ được %s vì không có bước đó."},
	{waitsUnclear, "Thay đổi này còn làm bước %s đổi từ chờ %s sang chờ %s. Cần nói rõ nó chờ bước nào."},
	{"It is about: %s", "Liên quan tới: %s"},
	{"This field is required", "Thiếu thông tin bắt buộc."},
	{"This text is too long", "Nội dung quá dài."},
	{"This model name is not valid", "Tên model không hợp lệ."},
	{"This effort is not valid", "Mức suy nghĩ không hợp lệ."},
	{"A workflow needs 1 to 20 stages", "Quy trình cần từ 1 đến 20 bước."},
	{"Stage %s needs a key of its own", "Bước %s cần một khoá riêng."},
	{"Stage %s can wait only for stages before it", "Bước %s chỉ chờ được các bước đứng trước nó."},
	{"Stage %s needs a role that exists", "Bước %s cần một vai trò đang có."},
	{"Must be %s to %s", "Giá trị phải từ %s đến %s."},
	{"There is no argument %s here.", "Yêu cầu có mục lạ: %s."},
	{"The argument %s is missing.", "Yêu cầu thiếu mục %s."},
	{"The argument %s must be %s.", "Mục %s sai kiểu, phải là %s."},
}

var changePhrases = func() (out []*regexp.Regexp) {
	for _, x := range changeSentences {
		out = append(out, regexp.MustCompile(`(?s)^`+strings.ReplaceAll(regexp.QuoteMeta(x[0]), "%s", "(.+?)")+`$`))
	}
	return out
}()

// sentence puts a note or a problem into the language of the chat. Names in it are data.
func (b *telegram) sentence(s string) string {
	if !b.vi {
		return lit(cut(oneLine(s), 500))
	}
	for i, p := range changePhrases {
		if m := p.FindStringSubmatch(s); m != nil {
			var a []any
			for _, v := range m[1:] {
				a = append(a, v)
			}
			return lit(cut(oneLine(fmt.Sprintf(changeSentences[i][1], a...)), 500))
		}
	}
	return lit(cut(oneLine(b.reason(s)), 500))
}
