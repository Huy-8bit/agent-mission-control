package e2e

// Knowledge of any size with the real programs: out of one folder, into a zip, and from there
// into another folder. AMC_TEST_LARGE=1 runs it with 3 GB and 50,000 files.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"missioncontrol/internal/disk"
)

// residentMB is the memory of a program as the system counts it.
func residentMB(pid int) int {
	b, _ := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid)).Output()
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n >> 10
}

func (x *installation) until(what string, most time.Duration, f func() (obj, bool)) obj {
	x.t.Helper()
	for end := time.Now().Add(most); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if o, ok := f(); ok {
			return o
		}
	}
	x.t.Fatalf("timeout: %s", what)
	return nil
}

// ready waits for an upload or an export.
func (x *installation) ready(what string, code int, o obj) obj {
	x.t.Helper()
	if code != 201 && code != 202 {
		x.t.Fatalf("%s: %d %v", what, code, o)
	}
	at := "/knowledge/" + what + "/" + o["id"].(string)
	return x.until(what, 20*time.Minute, func() (obj, bool) {
		o := x.call("GET", at, nil)
		if o["state"] == "FAILED" {
			x.t.Fatalf("%s: %v", what, o["error"])
		}
		return o, o["state"] == "READY"
	})
}

func fileSum(t *testing.T, at string) string {
	t.Helper()
	f, err := os.Open(at)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestKnowledgeOfAnySize(t *testing.T) {
	size, files, most := int64(40<<20), 1500, 500
	if os.Getenv("AMC_TEST_LARGE") == "1" {
		size, files = 3<<30, 50_000
		if err := (disk.Space{Dir: os.TempDir()}).Need(6 * size); err != nil {
			t.Skip(err)
		}
	}
	x := install(t, binaries(t), "large")
	from, to := filepath.Join(x.work, "docs"), filepath.Join(x.work, "copy")
	small := map[string]string{"with secret.md": "Mật khẩu: Hoa@2024\n", ".env": "A=1\n"}
	for i := range files {
		small[fmt.Sprintf("many/%d/%d.md", i/1000, i)] = fmt.Sprintf("# Document %d\n", i)
	}
	writeTree(t, from, small)
	f, err := os.Create(filepath.Join(from, "large.txt"))
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriterSize(f, 1<<20)
	for n, i := int64(0), 0; n < size && err == nil; i++ {
		var k int
		k, err = fmt.Fprintf(w, "line %d of a long log that nobody reads to its end\n", i)
		n += int64(k)
	}
	if err = errors.Join(err, w.Flush(), f.Close()); err != nil {
		t.Fatal(err)
	}
	sum := fileSum(t, filepath.Join(from, "large.txt"))

	high := map[string]int{}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(200 * time.Millisecond):
				high["server"] = max(high["server"], residentMB(x.server.Process.Pid))
				high["collector"] = max(high["collector"], residentMB(x.observer.Process.Pid))
			}
		}
	}()
	begin := time.Now()
	step := func(what string) {
		t.Logf("%s: %v", what, time.Since(begin).Round(10*time.Millisecond))
		begin = time.Now()
	}

	ws := x.call("POST", "/workspaces", obj{"name": "Large"})["id"].(string)
	x.call("PUT", "/projects/00000000-0000-4000-8000-00000000f0aa", obj{"workspace_id": ws, "machine_id": x.machine, "root": x.work, "name": "Large", "knowledge": []any{obj{"path": "docs", "about": "All"}}})
	project := "00000000-0000-4000-8000-00000000f0aa"
	body, _ := json.Marshal(obj{"workspace_id": ws})
	code, b := x.send("POST", "/knowledge/exports", "application/json", body)
	var o obj
	_ = json.Unmarshal(b, &o)
	e := x.ready("exports", code, o)
	step("exported")
	if e["files"] != float64(files+1) || e["excluded_total"] != 2.0 || len(e["unscanned"].([]any)) != 0 {
		t.Errorf("export: %v files, %v left out: %v", e["files"], e["excluded_total"], e["excluded"])
	}
	zip := filepath.Join(x.dir, "k.zip")
	req, _ := http.NewRequest("GET", x.url+"/api/v1/knowledge/exports/"+e["id"].(string)+"/content", nil)
	req.Header.Set("Authorization", "Bearer "+x.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if f, err = os.Create(zip); err == nil {
		_, err = io.Copy(f, res.Body)
		err = errors.Join(err, f.Close(), res.Body.Close())
	}
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("download: %d %v", res.StatusCode, err)
	}
	step("downloaded")

	r, pw := io.Pipe()
	form := multipart.NewWriter(pw)
	go func() {
		p, err := form.CreateFormFile("file", "k.zip")
		var f *os.File
		if err == nil {
			f, err = os.Open(zip)
		}
		if err == nil {
			_, err = io.Copy(p, f)
			f.Close()
		}
		pw.CloseWithError(errors.Join(err, form.Close()))
	}()
	req, _ = http.NewRequest("POST", x.url+"/api/v1/knowledge/imports", r)
	req.Header.Set("Authorization", "Bearer "+x.token)
	req.Header.Set("Content-Type", form.FormDataContentType())
	if res, err = http.DefaultClient.Do(req); err != nil {
		t.Fatal(err)
	}
	o = obj{}
	err = json.NewDecoder(res.Body).Decode(&o)
	res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	up := x.ready("imports", res.StatusCode, o)
	step("uploaded and checked")
	if up["files_total"] != float64(files+1) || up["excluded_total"] != 0.0 || up["kind"] != "bundle" {
		t.Errorf("upload: %v %v", up["files_total"], up["excluded_total"])
	}
	at := "/knowledge/imports/" + up["id"].(string)
	in := obj{"target": obj{"kind": "project", "id": project}, "machine_id": x.machine, "folder": to, "on_conflict": "skip"}
	p := x.call("POST", at+"/preview", in)
	step("preview")
	in["digest"] = p["digest"]
	change := x.call("POST", at+"/apply", in)["change"].(obj)
	change = x.until("the change", 30*time.Minute, func() (obj, bool) {
		c := pick(list(x.call("GET", "/knowledge/changes", nil)["items"]), "id", change["id"])
		return c, c["status"] != "APPLYING"
	})
	step("written")
	if change["status"] != "APPLIED" || change["created"] != float64(files+1) || fileSum(t, filepath.Join(to, "docs", "large.txt")) != sum {
		t.Fatalf("change: %v", change)
	}
	last := filepath.Join(to, "docs", "many", strconv.Itoa((files-1)/1000), strconv.Itoa(files-1)+".md")
	if b, err := os.ReadFile(last); err != nil || !bytes.Equal(b, fmt.Appendf(nil, "# Document %d\n", files-1)) {
		t.Errorf("the last file: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(to, "docs", "with secret.md")); err == nil {
		t.Error("the secret came along")
	}
	begin = time.Now()
	x.send("POST", "/knowledge/changes/"+change["id"].(string)+"/undo", "application/json", nil)
	x.until("the undo", 30*time.Minute, func() (obj, bool) {
		c := pick(list(x.call("GET", "/knowledge/changes", nil)["items"]), "id", change["id"])
		return c, c["status"] == "UNDONE"
	})
	step("undone")
	if _, err := os.Stat(to); err == nil {
		t.Error("the new folder is still there")
	}
	close(stop)
	<-done
	t.Logf("memory: server at most %d MB, collector at most %d MB", high["server"], high["collector"])
	if high["server"] > most || high["collector"] > most {
		t.Errorf("that is more than %d MB", most)
	}
}
