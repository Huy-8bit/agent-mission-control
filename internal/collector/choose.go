package collector

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// chooseTime is how long the folder chooser stays open.
const chooseTime = 3 * time.Minute

var errNotChosen = errors.New("no folder was chosen")

// Allow adds a directory to the ones that tasks may run in, and switches running on.
// It returns the directory with symbolic links resolved.
func (x *Execution) Allow(path string) (string, error) {
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return "", err
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	home, _ := os.UserHomeDir()
	if h, err := filepath.EvalSymlinks(home); err == nil {
		home = h
	}
	if dir == filepath.Dir(dir) || home != "" && within(home, dir) {
		return "", fmt.Errorf("%s is too wide; choose a folder inside your home folder", dir)
	}
	x.Enabled = true
	for _, root := range x.AllowedRoots {
		if r, err := filepath.EvalSymlinks(root); err == nil && within(dir, r) {
			return dir, nil
		}
	}
	x.AllowedRoots = append(slices.Clone(x.AllowedRoots), dir)
	return dir, nil
}

// The text is fixed here. The server only names the language, so it cannot make the
// question look like another one.
func choosePrompt(language string) string {
	if language == "vi" {
		return "Agent Mission Control: chọn thư mục mà agent AI được phép làm việc. Quyền này gồm cả các thư mục con và được nhớ cho lần sau."
	}
	return "Agent Mission Control: choose a folder that AI agents may work in. This includes the folders inside it and is remembered."
}

// chooseDirectory asks the person at this machine for a folder. The choice in the
// system's own window is the permission, so the server alone can never widen it.
func (d *Daemon) chooseDirectory(ctx context.Context, c command) {
	if !d.choosing.CompareAndSwap(false, true) {
		d.ack(ctx, c, errors.New("a folder chooser is already open on this machine"))
		return
	}
	defer d.choosing.Store(false)
	start, _ := os.UserHomeDir()
	if roots := d.runner.rules().AllowedRoots; len(roots) > 0 && fileIsDir(roots[len(roots)-1]) {
		start = roots[len(roots)-1]
	}
	choose := d.opt.ChooseFolder
	if choose == nil {
		choose = chooseFolder
	}
	wctx, cancel := context.WithTimeout(ctx, chooseTime)
	dir, err := choose(wctx, choosePrompt(c.Language), start)
	cancel()
	if errors.Is(err, errNotChosen) {
		d.answer(ctx, c, map[string]any{"accepted": false, "cancelled": true, "reason": err.Error()})
		return
	}
	if err == nil {
		dir, err = d.allow(dir)
	}
	if err != nil {
		d.log.Warn("no folder was allowed", "reason", err)
		d.ack(ctx, c, err)
		return
	}
	d.log.Info("tasks may run in this folder", "directory", dir)
	d.heartbeat(ctx) // the server must know the folder before the browser uses it
	d.answer(ctx, c, map[string]any{"accepted": true, "directory": dir})
}

// allow stores the folder in the configuration file and uses it at once.
func (d *Daemon) allow(path string) (string, error) {
	x := d.runner.rules()
	if d.opt.ConfigPath == "" {
		dir, err := x.Allow(path)
		if err == nil {
			d.runner.setRules(x)
		}
		return dir, err
	}
	c, err := LoadConfig(d.opt.ConfigPath) // it may have changed since the start
	if err != nil {
		return "", err
	}
	dir, err := c.Execution.Allow(path)
	if err != nil {
		return "", err
	}
	if err := SaveConfig(d.opt.ConfigPath, c); err != nil {
		return "", err
	}
	x.Enabled, x.AllowedRoots = true, c.Execution.AllowedRoots
	d.runner.setRules(x)
	return dir, nil
}

func fileIsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

const appleScript = `on run argv
	tell me to activate
	set chosen to choose folder with prompt (item 1 of argv) default location (POSIX file (item 2 of argv))
	return POSIX path of chosen
end run`

// chooseFolder opens the folder window of the system.
func chooseFolder(ctx context.Context, prompt, start string) (string, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", appleScript, prompt, start)
	case "windows":
		return "", errors.New("this system has no folder chooser here; use: amc-collector allow <directory>")
	default:
		p, err := exec.LookPath("zenity")
		if err != nil {
			return "", errors.New("the folder chooser needs zenity; or use: amc-collector allow <directory>")
		}
		cmd = exec.CommandContext(ctx, p, "--file-selection", "--directory", "--title", prompt, "--filename", start+"/")
	}
	var out, msg bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &msg
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", errNotChosen
	}
	if err != nil {
		var exit *exec.ExitError
		text := strings.TrimSpace(msg.String())
		if errors.As(err, &exit) && exit.ExitCode() == 1 && (runtime.GOOS != "darwin" || strings.Contains(text, "-128")) {
			return "", errNotChosen
		}
		return "", fmt.Errorf("the folder chooser did not open: %w: %s", err, text[:min(len(text), 200)])
	}
	dir := strings.TrimRight(out.String(), "\r\n")
	if dir == "" {
		return "", errNotChosen
	}
	return filepath.Clean(dir), nil
}

// answer sends the result of a command, with more than yes or no.
func (d *Daemon) answer(ctx context.Context, c command, in map[string]any) bool {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	retry := backoff{min: 200 * time.Millisecond, max: 5 * time.Second}
	for {
		err := d.api.call(ctx, 10*time.Second, http.MethodPost, "/commands/"+c.ID.String()+"/ack", in, nil)
		if err == nil {
			return true
		}
		if code := statusCode(err); code/100 == 4 && code != http.StatusTooManyRequests || !sleep(ctx, retry.next()) {
			d.log.Warn("a command could not be acknowledged", "command", c.ID, "error", err)
			return false
		}
	}
}
