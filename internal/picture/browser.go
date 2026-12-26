//go:build !windows

package picture

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

const (
	width     = 430 // of a phone
	height    = 932
	maxHeight = 4000
	loadTime  = 12 * time.Second
)

func findBrowser() (string, error) {
	names := []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge"}
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		var apps []string
		for _, a := range []string{"Google Chrome", "Chromium", "Microsoft Edge", "Brave Browser"} {
			for _, dir := range []string{"", home} {
				apps = append(apps, dir+"/Applications/"+a+".app/Contents/MacOS/"+a)
			}
		}
		names = append(apps, names...)
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chrome, Chromium or Edge was found on this machine")
}

// Page takes a picture of one page of the web app at base, as a phone shows it, with
// everything that one would scroll to. The browser has an empty profile of its own.
func Page(ctx context.Context, base, page, language string) ([]byte, error) {
	if !IsPage(page) {
		return nil, fmt.Errorf("there is no picture of the page %q", page)
	}
	if language != "en" {
		language = "vi"
	}
	program, err := findBrowser()
	if err != nil {
		return nil, err
	}
	profile, err := os.MkdirTemp("", "amc-browser-")
	if err != nil {
		return nil, err
	}
	defer func() { // the browser may still write for a moment
		for range 20 {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	b, err := openBrowser(ctx, program, profile)
	if err != nil {
		return nil, err
	}
	defer b.close()

	var target struct {
		ID string `json:"targetId"`
	}
	if err := b.call("Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		return nil, err
	}
	var attached struct {
		Session string `json:"sessionId"`
	}
	if err := b.call("Target.attachToTarget", map[string]any{"targetId": target.ID, "flatten": true}, &attached); err != nil {
		return nil, err
	}
	b.session = attached.Session
	resize := func(h int) error {
		return b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": h, "deviceScaleFactor": 2, "mobile": true}, nil)
	}
	if err := errors.Join(b.call("Page.enable", nil, nil), resize(height),
		b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `try { localStorage.setItem("amc.lang", "` + language + `"); localStorage.setItem("amc.theme", "light") } catch {}`}, nil)); err != nil {
		return nil, err
	}
	var nav struct {
		Error string `json:"errorText"`
	}
	if err := b.call("Page.navigate", map[string]any{"url": strings.TrimRight(base, "/") + "/" + page}, &nav); err != nil {
		return nil, err
	}
	if nav.Error != "" {
		return nil, fmt.Errorf("the page did not open: %s", nav.Error)
	}

	// Ready means: a title, nothing that still loads, and the same height twice.
	const look = `(() => {
  if (location.pathname === "/login") return -1;
  const main = document.querySelector("main");
  if (!main || !main.querySelector("h1") || main.querySelector('.bg-line[class*="animate-pulse"], [aria-busy=true]')) return 0;
  let h = innerHeight;
  for (const e of main.querySelectorAll("*")) if (e.scrollHeight > e.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(e).overflowY)) h = Math.max(h, innerHeight + e.scrollHeight - e.clientHeight);
  return h;
})()`
	measure := func() (int, error) {
		var r struct {
			Result struct {
				Value int `json:"value"`
			} `json:"result"`
		}
		err := b.call("Runtime.evaluate", map[string]any{"expression": look, "returnByValue": true}, &r)
		return r.Result.Value, err
	}
	settle := func() (int, error) {
		last := 0
		for end := time.Now().Add(loadTime); time.Now().Before(end); {
			h, err := measure()
			if err != nil {
				return 0, err
			}
			if h < 0 {
				return 0, errors.New("the web app asks for a login, so it cannot be photographed")
			}
			if h > 0 && h == last {
				return h, nil
			}
			last = h
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
		return 0, errors.New("the page did not finish loading")
	}
	h, err := settle()
	if err != nil {
		return nil, err
	}
	if h > height {
		if err := resize(min(h, maxHeight)); err != nil {
			return nil, err
		}
		if _, err := settle(); err != nil {
			return nil, err
		}
	}
	var shot struct {
		Data []byte `json:"data"`
	}
	if err := b.call("Page.captureScreenshot", map[string]any{"format": "png"}, &shot); err != nil {
		return nil, err
	}
	return shot.Data, nil
}

// browser speaks the DevTools protocol over two pipes, so no port is opened.
type browser struct {
	ctx     context.Context
	cmd     *exec.Cmd
	in      *os.File
	out     *os.File
	r       *bufio.Reader
	next    int
	session string
	stop    func() bool
}

func openBrowser(ctx context.Context, program, profile string) (*browser, error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		_, _ = inR.Close(), inW.Close()
		return nil, err
	}
	cmd := exec.Command(program, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+profile, "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--disable-sync", "--disable-background-networking", "--disable-component-update", "--use-mock-keychain", "--password-store=basic", "--hide-scrollbars", "--mute-audio", "about:blank")
	cmd.ExtraFiles = []*os.File{inR, outW} // 3 and 4 in the browser
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The browser needs nothing of ours, least of all a token.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "AMC_") || strings.HasPrefix(kv, "TELEGRAM_") })
	err = cmd.Start()
	_, _ = inR.Close(), outW.Close()
	if err != nil {
		_, _ = inW.Close(), outR.Close()
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	b := &browser{ctx: ctx, cmd: cmd, in: inW, out: outR, r: bufio.NewReader(outR)}
	b.stop = context.AfterFunc(ctx, b.kill) // ends a read that waits
	return b, nil
}

func (b *browser) kill() { _ = syscall.Kill(-b.cmd.Process.Pid, syscall.SIGKILL) }

func (b *browser) close() {
	if b.stop() {
		b.kill()
	}
	_ = b.cmd.Wait()
	_, _ = b.in.Close(), b.out.Close()
}

func (b *browser) call(method string, params, out any) error {
	b.next++
	in := map[string]any{"id": b.next, "method": method}
	if params != nil {
		in["params"] = params
	}
	if b.session != "" {
		in["sessionId"] = b.session
	}
	m, err := json.Marshal(in)
	if err != nil {
		return err
	}
	fail := func(err error) error {
		if b.ctx.Err() != nil {
			return errors.New("the browser took too long")
		}
		return fmt.Errorf("the browser stopped: %w", err)
	}
	if _, err := b.in.Write(append(m, 0)); err != nil {
		return fail(err)
	}
	for {
		line, err := b.r.ReadBytes(0)
		if err != nil {
			return fail(err)
		}
		var a struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(bytes.TrimSuffix(line, []byte{0}), &a); err != nil {
			return fail(err)
		}
		if a.ID != b.next {
			continue // an event
		}
		if a.Error != nil {
			return fmt.Errorf("the browser refused %s: %s", method, a.Error.Message)
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(a.Result, out)
	}
}
