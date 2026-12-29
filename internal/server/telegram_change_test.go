package server

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
)

func TestTelegramChange(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.machine("desk", true)
	flow := uuid.NewString()
	e.call(e.admin, "PUT", "/factory/workflows/"+flow, args{"name": "Kho <b>*hàng*", "description": "", "stages": threeStages()}, 200)
	ws := e.call(e.admin, "POST", "/workspaces", args{"name": "W"}, 201)["id"].(string)
	exec(t, e, `INSERT INTO projects (id, workspace_id, name, workflow_id) VALUES (gen_random_uuid(), '`+ws+`', 'Shop', '`+flow+`')`)
	f := private(t, e)
	f.write(tgOwner, tgOwner, "Sửa quy trình", nil)
	spec := m.soon()
	m.begin(spec)
	x := &talk{e: e, m: m, spec: spec, run: uuid.MustParse(spec["execution_id"].(string))}
	v := x.call("get_workflow", args{"workflow_id": flow}, 200)["version"]
	in := args{"workflow_id": flow, "version": v, "changes": []any{args{"op": "update", "key": "a", "gate": false, "instructions": strings.Repeat("Rất dài. ", 200)}, args{"op": "remove", "key": "b"}}}

	id := x.ask("update_workflow", in, "")
	q := f.waitIn(tgOwner, "Tôi cần bạn đồng ý")
	words(t, q, "<b>Sửa quy trình</b> · <b>Kho &lt;b&gt;∗hàng∗</b>", "Đang được dùng bởi", "Shop", "Bước Plan", "Chờ người duyệt: <code>có</code> → <code>không</code>", "Trước: <code>Plan it</code>", "cắt bớt", "Bước Build", "(bỏ)", "Chờ bước: <code>Build</code> → <code>Plan</code>", "Áp dụng cho task mới")
	if strings.Contains(q["text"].(string), "raw") {
		t.Errorf("the request: %s", q["text"])
	}
	words(t, f.tap(q, "Cho phép", "Đã cho phép"), "Sửa quy trình")
	x.call("update_workflow", in, 200)

	// Opened again after the answer: the question is over.
	b := e.runningBot()
	a, err := b.readApproval(t.Context(), id)
	if s, werr := b.wanted(t.Context(), a); err != nil || werr != nil || strings.Contains(s, "→") || !strings.Contains(s, "Sửa quy trình") {
		t.Errorf("an old request: %q %v %v", s, err, werr)
	}

	// The version is old now.
	x.ask("delete_workflow", args{"workflow_id": flow, "version": v}, "")
	q = f.waitIn(tgOwner, "Tôi cần bạn đồng ý")
	words(t, q, "Xoá quy trình", "Đồng ý cũng sẽ bị từ chối", "đã thay đổi sau khi trợ lý đọc", "Shop", "Nên từ chối")
	before := e.setup()
	f.tap(q, "Từ chối", "Đã từ chối")
	x.call("delete_workflow", args{"workflow_id": flow, "version": v}, 409)
	if e.setup() != before {
		t.Error("changed after a no")
	}
	x.ask("create_role", args{"key": "k", "wrong": 1}, "")
	words(t, f.waitIn(tgOwner, "Tôi cần bạn đồng ý"), "Tạo vai trò agent", "Yêu cầu có mục lạ", "Nên từ chối")

	// No preview at all.
	a = tgApproval{Tool: "mcp__mission-control__update_role", Action: "update_role: raw", Open: true, Mine: true, Run: uuid.New(), Input: args{}}
	if s, err := b.wanted(t.Context(), a); err != nil || !strings.Contains(s, "raw") || !strings.Contains(s, "Không xem trước được") {
		t.Errorf("no preview: %q %v", s, err)
	}
	a.Mine = false // an agent of a task has a tool with that name
	if s, err := b.wanted(t.Context(), a); err != nil || strings.Contains(s, "xem trước") {
		t.Errorf("of a task: %q %v", s, err)
	}
}

func TestTelegramChangeWords(t *testing.T) {
	g := "Build"
	p := &proposal{Kind: changeUpdate, Target: changeTarget{Type: "workflow", Name: "Ship"}, UsedBy: []changeUser{{Type: "project", Name: "Shop"}}, Notes: []string{forNewTasks}, Rows: []changeRow{
		{Field: "description", Before: strings.Repeat("a", 500) + "old", After: strings.Repeat("a", 500) + "new"}, {Field: "waits_for", Group: &g, Before: []string{"Plan"}, After: []string{}}, {Field: "model", Group: &g, Before: "", After: "@fast"}}}
	en := (&telegram{}).changeCard(p)
	for _, want := range []string{"**Change workflow** · **Ship**", "Used by:", "project `Shop`", "It counts for new tasks", "old`", "new`", "Waits for: `Plan` → `nobody`", "Model: `default` → `@fast`", "**Stage Build**", "cut, "} {
		if !strings.Contains(en, want) {
			t.Errorf("no %q in %s", want, en)
		}
	}
	vi := (&telegram{vi: true}).changeCard(p)
	for _, want := range []string{"**Sửa quy trình** · **Ship**", "Đang được dùng bởi:", "không chờ ai", "mặc định", "**Bước Build**"} {
		if !strings.Contains(vi, want) {
			t.Errorf("no %q in %s", want, vi)
		}
	}
	why := staleChange
	p.Problem = &why
	for range 100 {
		p.Rows = append(p.Rows, changeRow{Field: "instructions", Group: &g, Before: strings.Repeat("x", 300), After: strings.Repeat("y", 300)})
	}
	for _, b := range []*telegram{{}, {vi: true}} {
		s := b.changeCard(p)
		if n := utf8.RuneCountInString(s); n > tgMost-200 || !strings.Contains(s, b.say("dòng thay đổi không hiện", "more lines of the change")) {
			t.Errorf("%d characters: %s", n, s[len(s)-200:])
		}
	}

	b := &telegram{vi: true}
	for _, x := range changeSentences { // each one finds itself, with its names
		s, n := x[0], strings.Count(x[0], "%s")
		for i := range n {
			s = strings.Replace(s, "%s", string(rune('P'+i))+"7", 1)
		}
		got := b.sentence(s)
		if got == s || strings.Contains(got, "%!") || n > 0 && !strings.Contains(got, "P7") && x[0] != updateNeeds {
			t.Errorf("%q: %q", s, got)
		}
	}
}
