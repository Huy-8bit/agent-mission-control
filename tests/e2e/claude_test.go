package e2e

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

// TestClaudeAssistant asks the real Claude Code of the person who runs it. It uses their
// plan, so it runs only on request: AMC_TEST_CLAUDE=1 go test -run Claude -v ./tests/e2e
func TestClaudeAssistant(t *testing.T) {
	if os.Getenv("AMC_TEST_CLAUDE") == "" {
		t.Skip("AMC_TEST_CLAUDE is not set")
	}
	s := start(t, "claude-code")
	begin := time.Now()
	id := s.call("POST", "/assistant/conversations", map[string]any{"text": "Tạo một task tên \"Say hi\" trong thư mục " + s.work + ", mô tả là \"Say hi\". Đừng chạy nó.\n[Open page: /tasks]"})["id"].(string)
	pending := func() []any {
		return s.call("GET", "/approvals?status=PENDING&task_id="+id, nil)["items"].([]any)
	}
	var ask map[string]any
	for ask == nil && time.Since(begin) < 90*time.Second {
		if l := pending(); len(l) > 0 {
			ask = l[0].(map[string]any)
		} else if x := execution(s.call("GET", "/tasks/"+id, nil)); x["ended_at"] != nil {
			t.Fatalf("no approval was asked: %v", x)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if ask == nil {
		t.Fatal("no approval was asked in time")
	}
	t.Logf("asked after %s: %v %v", time.Since(begin).Round(time.Second), ask["tool_name"], ask["input"])
	if n := len(s.call("GET", "/tasks", nil)["items"].([]any)); n != 0 {
		t.Fatalf("the task was created before the approval: %d", n)
	}
	if !strings.HasSuffix(ask["tool_name"].(string), "create_task") || ask["decidable"] != true {
		t.Fatalf("approval: %v", ask)
	}
	s.call("POST", "/approvals/"+ask["id"].(string)+"/decision", map[string]any{"decision": "approve"})
	answer := func(attempt float64) string {
		t.Helper()
		for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			if x := execution(s.call("GET", "/tasks/"+id, nil)); x["attempt"] == attempt && x["ended_at"] != nil {
				if x["status"] != "COMPLETED" {
					t.Fatalf("run: %v", x)
				}
				return x["result"].(string)
			}
		}
		t.Fatal("no answer in time")
		return ""
	}
	first := answer(1)
	t.Logf("answer after %s: %s", time.Since(begin).Round(time.Second), first)
	made := s.call("GET", "/tasks", nil)["items"].([]any)
	if len(made) != 1 || made[0].(map[string]any)["title"] != "Say hi" || made[0].(map[string]any)["attempt_count"] != 0.0 {
		t.Fatalf("tasks: %v", made)
	}
	if !strings.Contains(first, "/tasks/"+made[0].(map[string]any)["id"].(string)) {
		t.Errorf("no link to the task")
	}
	begin = time.Now()
	s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "Task tôi vừa nhờ bạn tạo tên gì và đang ở trạng thái nào?"})
	second := answer(2)
	t.Logf("second answer after %s: %s", time.Since(begin).Round(time.Second), second)
	if !strings.Contains(second, "Say hi") {
		t.Error("the conversation was not continued")
	}
	for _, x := range s.call("GET", "/tool-calls?task_id="+id, nil)["items"].([]any) {
		if n := x.(map[string]any)["name"].(string); !strings.HasPrefix(n, "mcp__mission-control__") {
			t.Errorf("the assistant has another tool: %s", n)
		}
	}
}

// TestClaudeFilesAndMessages gives a real agent a picture and a PDF, and writes to it while it works.
func TestClaudeFilesAndMessages(t *testing.T) {
	if os.Getenv("AMC_TEST_CLAUDE") == "" {
		t.Skip("AMC_TEST_CLAUDE is not set")
	}
	s := start(t, "claude-code")
	blue := image.NewRGBA(image.Rect(0, 0, 64, 64))
	draw.Draw(blue, blue.Bounds(), image.NewUniform(color.RGBA{0, 0, 255, 255}), image.Point{}, draw.Src)
	var picture bytes.Buffer
	if err := png.Encode(&picture, blue); err != nil {
		t.Fatal(err)
	}
	files := []string{s.upload("square.png", picture.String()), s.upload("note.pdf", onePagePDF("The code word is PELICAN"))}
	begin := time.Now()
	id := s.call("POST", "/tasks", map[string]any{"title": "Look at two files", "run": true, "attachment_ids": files,
		"description": "Two files are attached: a picture of one colour and a PDF with a code word. First run the shell command `sleep 12` once, in the foreground, and wait for it. Then answer in one line with the colour and the code word. Do nothing else.",
		"exec_config": map[string]any{"provider": "claude-code", "machine_id": s.target()["machine_id"], "cwd": s.work, "permission_mode": "manual", "effort": "low"}})["id"].(string)
	var x map[string]any
	sent, approved := "", map[string]bool{}
	for end := time.Now().Add(150 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not finished in time: %v", x)
		}
		for _, a := range s.call("GET", "/approvals?status=PENDING&task_id="+id, nil)["items"].([]any) {
			if a := a.(map[string]any); !approved[a["id"].(string)] {
				approved[a["id"].(string)] = true
				s.call("POST", "/approvals/"+a["id"].(string)+"/decision", map[string]any{"decision": "approve"})
			}
		}
		x = s.call("GET", "/tasks/"+id, nil)
		if sent == "" && len(s.call("GET", "/tool-calls?task_id="+id, nil)["items"].([]any)) > 0 {
			way := s.call("GET", "/channel?task_id="+id, nil)
			if way["mechanism"] != "direct" || way["starts_run"] != false {
				t.Errorf("channel: %v", way)
			}
			m := s.call("POST", "/tasks/"+id+"/messages", map[string]any{"text": "Also add the word MARMOT to your answer.", "mechanism": "direct"})
			sent = m["id"].(string)
			t.Logf("written after %s: %v", time.Since(begin).Round(time.Second), m["status"])
		}
		if execution(x)["ended_at"] != nil {
			break
		}
	}
	e := execution(x)
	result, _ := e["result"].(string)
	t.Logf("ended after %s: %s", time.Since(begin).Round(time.Second), result)
	for _, want := range []string{"blue", "pelican", "marmot"} {
		if !strings.Contains(strings.ToLower(result), want) {
			t.Errorf("the answer has no %s", want)
		}
	}
	if e["attempt"] != 1.0 || e["status"] != "COMPLETED" || x["status"] == "COMPLETED" {
		t.Errorf("run %v %v, task %v", e["attempt"], e["status"], x["status"])
	}
	if m := x["messages"].([]any); len(m) != 1 || m[0].(map[string]any)["status"] != "ACKNOWLEDGED" {
		t.Errorf("messages: %v", m)
	}
	d := e["deliveries"].([]any)
	if len(d) != 2 {
		t.Fatalf("deliveries: %v", d)
	}
	for _, f := range d {
		f := f.(map[string]any)
		t.Logf("file: %v %v", f["status"], f["mechanism"])
		if f["status"] != "DELIVERED" {
			t.Errorf("file: %v", f)
		}
	}
}

func onePagePDF(text string) string {
	page := "BT /F1 24 Tf 40 120 Td (" + text + ") Tj ET"
	objects := []string{"<</Type/Catalog/Pages 2 0 R>>", "<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 500 200]/Contents 4 0 R/Resources<</Font<</F1 5 0 R>>>>>>",
		fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(page), page), "<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>"}
	out, at := "%PDF-1.4\n", []int{}
	for i, o := range objects {
		at = append(at, len(out))
		out += fmt.Sprintf("%d 0 obj%s endobj\n", i+1, o)
	}
	xref := len(out)
	out += fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, n := range at {
		out += fmt.Sprintf("%010d 00000 n \n", n)
	}
	return out + fmt.Sprintf("trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
}
