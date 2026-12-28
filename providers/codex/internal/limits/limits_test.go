package limits

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"missioncontrol/providers/contracts"
)

// The test binary is also the fake Codex program: the variable says how it behaves.
func TestMain(m *testing.M) {
	if mode := os.Getenv("AMC_FAKE_CODEX"); mode != "" {
		fake(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fake(mode string) {
	switch mode {
	case "child":
		time.Sleep(time.Minute)
		return
	case "exit":
		os.Exit(3)
	}
	if wd, err := os.ReadDir("."); err != nil || len(wd) != 0 || len(os.Args) != 2 || os.Args[1] != "app-server" {
		os.Exit(4)
	}
	in := bufio.NewScanner(os.Stdin)
	expect := func(method string) {
		var m struct{ Method string }
		if !in.Scan() || json.Unmarshal(in.Bytes(), &m) != nil || m.Method != method {
			os.Exit(5)
		}
	}
	expect("initialize")
	fmt.Println(`{"id":1,"result":{}}`)
	expect("initialized")
	expect("account/rateLimits/read")
	// What a server may send in between, also a request with the same ID.
	fmt.Println(`{"method":"some/notification","params":{}}`)
	fmt.Println(`{"id":2,"method":"some/request","params":{}}`)
	switch mode {
	case "hang":
		child := exec.Command(os.Args[0])
		child.Env, child.Stdout = append(os.Environ(), "AMC_FAKE_CODEX=child"), os.Stdout
		if child.Start() != nil || os.WriteFile(os.Getenv("AMC_FAKE_PID"), fmt.Appendf(nil, "%d", child.Process.Pid), 0o600) != nil {
			os.Exit(6)
		}
	case "missing":
		fmt.Println(`{"id":2,"error":{"code":-32600,"message":"Invalid request: unknown variant ` + "`account/rateLimits/read`" + `, expected one of ..."}}`)
	case "not_found":
		fmt.Println(`{"id":2,"error":{"code":-32601,"message":"Method not found"}}`)
	case "refused":
		fmt.Println(`{"id":2,"error":{"code":-32600,"message":"authentication required, secret detail"}}`)
	case "garbage":
		fmt.Println("not json\n\x00{")
		return
	case "huge":
		fmt.Println(strings.Repeat("x", maxLine+1))
	case "badresult":
		fmt.Println(`{"id":2,"result":"text"}`)
	default:
		b, err := os.ReadFile(mode)
		if err != nil {
			os.Exit(7)
		}
		fmt.Printf(`{"id":2,"result":%s}`+"\n", strings.TrimSpace(string(b)))
	}
	time.Sleep(time.Minute) // the reader ends the server
}

func read(t *testing.T, ctx context.Context, mode string, env ...string) (string, string) {
	t.Helper()
	l, reason := Read(ctx, os.Args[0], append(append(os.Environ(), "AMC_FAKE_CODEX="+mode), env...))
	if l == nil {
		return "", reason
	}
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), reason
}

func TestRead(t *testing.T) {
	data := func(name string) string {
		p, err := filepath.Abs(filepath.Join("testdata", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	const five, week = `"resets_at":"2030-01-01T05:40:00Z"`, `"resets_at":"2030-01-04T08:00:00Z"`
	for _, c := range []struct{ name, mode, limits, reason string }{
		{"normal", data("single"), `[{"kind":"session","used_percent":26,` + five + `},{"kind":"weekly","used_percent":0,"resets_at":null}]`, ""},
		{"several", data("several"), `[{"kind":"session","used_percent":26,` + five + `},{"kind":"weekly","used_percent":58,` + week + `},` +
			`{"kind":"other","scope":"Big (5 h)","used_percent":7,` + five + `},{"kind":"other","scope":"Big (7 d)","used_percent":8,` + week + `},` +
			`{"kind":"other","scope":"month","used_percent":null,"resets_at":null},{"kind":"other","scope":"month (30 d)","used_percent":3,"resets_at":null}]`, ""},
		{"no limits", data("nolimits"), "", contracts.PlanNoLimits},
		{"missing method", "missing", "", contracts.PlanOldVersion},
		{"method not found", "not_found", "", contracts.PlanOldVersion},
		{"other error", "refused", "", contracts.PlanFailed},
		{"garbage", "garbage", "", contracts.PlanFailed},
		{"line too long", "huge", "", contracts.PlanFailed},
		{"bad result", "badresult", "", contracts.PlanFailed},
		{"early exit", "exit", "", contracts.PlanFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			if l, reason := read(t, t.Context(), c.mode); l != c.limits || reason != c.reason {
				t.Errorf("%q %s", reason, l)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %v", d)
			}
		})
	}
}

func TestNotInstalled(t *testing.T) {
	for _, program := range []string{filepath.Join(t.TempDir(), "codex"), "amc-no-such-codex"} {
		if l, reason := Read(t.Context(), program, nil); l != nil || reason != contracts.PlanNotInstalled {
			t.Errorf("%s: %q %v", program, reason, l)
		}
	}
}

// The fake and its child never answer and hold the pipe: the deadline ends both.
func TestHang(t *testing.T) {
	for name, own := range map[string]bool{"own deadline": true, "caller": false} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			if own {
				defer func(d time.Duration) { timeout = d }(timeout)
				timeout = 3 * time.Second
			} else {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
				defer cancel()
			}
			pid := filepath.Join(t.TempDir(), "pid")
			start := time.Now()
			if _, reason := read(t, ctx, "hang", "AMC_FAKE_PID="+pid); reason != contracts.PlanFailed {
				t.Errorf("%q", reason)
			}
			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("took %v", d)
			}
			gone(t, pid)
		})
	}
}
