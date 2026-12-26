package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"missioncontrol/internal/collector/ipc"
)

func init() {
	register("start", subcommand{summary: "Start everything and open the browser. The same as amc alone", run: runStart})
	register("stop", subcommand{summary: "Stop the collector and the server. The data stays", run: runStop})
	register("status", subcommand{summary: "What runs now, and the folders that tasks may run in", run: runStatus})
	register("logs", subcommand{summary: "The log of the collector", run: runLogs})
}

const defaultURL = "http://localhost:7410"

// home finds the project folder, which holds compose.yaml.
func home() (string, error) {
	if d := ipc.AppHome(); d != "" {
		return d, nil
	}
	return "", errors.New("the Mission Control folder was not found; set AMC_HOME to it")
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// collectorState is the part of the collector's status that is shown.
type collectorState struct {
	Health struct {
		QueuedEvents     int64    `json:"queued_events"`
		Running          int      `json:"running_executions"`
		ExecutionEnabled bool     `json:"execution_enabled"`
		AllowedRoots     []string `json:"allowed_roots"`
		LastError        string   `json:"last_error"`
	} `json:"health"`
}

func collectorStatus(state string) (*collectorState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var h collectorState
	if err := ipc.Call(ctx, state, http.MethodGet, "/v1/status", nil, &h); err != nil {
		return nil, err
	}
	return &h, nil
}

// serverURL reads only the address from the collector's configuration.
func serverURL() (url string, enrolled bool) {
	path := os.Getenv(ipc.EnvConfig)
	if path == "" {
		base, err := ipc.BaseDir()
		if err != nil {
			return defaultURL, false
		}
		path = filepath.Join(base, "collector.json")
	}
	var c struct {
		ServerURL string `json:"server_url"`
	}
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &c) != nil || c.ServerURL == "" {
		return defaultURL, false
	}
	return strings.TrimRight(c.ServerURL, "/"), true
}

func healthy(url string) bool {
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(url + "/healthz")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func waitFor(limit time.Duration, ok func() bool) bool {
	for end := time.Now().Add(limit); ; time.Sleep(300 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// inHome runs a command in the project folder. Its output is shown only if it fails, or
// always with show.
func inHome(dir string, show bool, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var out bytes.Buffer
	if show {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	} else {
		cmd.Stdout, cmd.Stderr = &out, &out
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return nil
}

func dockerRuns() bool { return exec.Command("docker", "info").Run() == nil }

func startDocker() error {
	if _, err := exec.LookPath("docker"); err != nil {
		return errors.New("Docker is not installed")
	}
	if dockerRuns() {
		return nil
	}
	if runtime.GOOS != "darwin" {
		return errors.New("Docker does not run; start it and try again")
	}
	fmt.Println("Starting Docker ...")
	if err := exec.Command("open", "-ga", "Docker").Run(); err != nil {
		return errors.New("Docker does not run and could not be started; open Docker Desktop and try again")
	}
	if !waitFor(2*time.Minute, dockerRuns) {
		return errors.New("Docker did not start within two minutes; look at Docker Desktop and try again")
	}
	return nil
}

func logPath(state string) string { return filepath.Join(state, "collector.log") }

// startCollector starts it in the background, so that the terminal can be closed.
func startCollector(dir, state string) error {
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	path := logPath(state)
	if st, err := os.Stat(path); err == nil && st.Size() > 10<<20 {
		_ = os.Rename(path, path+".1")
	}
	log, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cmd := exec.Command(filepath.Join(dir, "bin", collectorName()), "run")
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, log, log
	ipc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	var dead bool
	ok := waitFor(20*time.Second, func() bool {
		select {
		case <-ended:
			dead = true
		default:
		}
		_, err := collectorStatus(state)
		return err == nil || dead
	})
	if dead || !ok {
		return fmt.Errorf("the collector did not start; see %s", path)
	}
	return nil
}

func collectorName() string {
	if runtime.GOOS == "windows" {
		return "amc-collector.exe"
	}
	return "amc-collector"
}

func stopCollector(state string, force bool) error {
	if os.Getenv(ipc.EnvExecutionID) != "" {
		return errors.New("a task cannot stop the collector that runs it; use your own terminal")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ipc.Call(ctx, state, http.MethodPost, "/v1/stop", ipc.Stop{Force: force}, nil); err != nil {
		return fmt.Errorf("the collector could not be stopped here; press Ctrl-C in its terminal: %w", err)
	}
	if !waitFor(40*time.Second, func() bool { _, err := collectorStatus(state); return err != nil }) {
		return errors.New("the collector still runs")
	}
	time.Sleep(500 * time.Millisecond) // it writes its last state after closing the socket
	return nil
}

func runStart(args []string) int {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	noOpen := fs.Bool("no-open", false, "do not open the browser")
	build := fs.Bool("build", false, "build the programs again first, after a change of the source")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, err := home()
	if err != nil {
		return fail(err)
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	if err := startDocker(); err != nil {
		return fail(err)
	}
	url, enrolled := serverURL()
	switch {
	case !enrolled || !isFile(filepath.Join(dir, "bin", collectorName())):
		fmt.Println("First start: setting up. This takes a few minutes.")
		if err := inHome(dir, true, "./scripts/setup.sh"); err != nil {
			return fail(errors.New("the setup failed; see above"))
		}
		url, _ = serverURL()
	case *build:
		if h, err := collectorStatus(state); err == nil {
			if h.Health.Running > 0 {
				return fail(fmt.Errorf("%d tasks run now; wait for them or stop them first", h.Health.Running))
			}
			if err := stopCollector(state, false); err != nil {
				return fail(err)
			}
		}
		fmt.Println("Building ...")
		if err := inHome(dir, false, "docker", "compose", "up", "-d", "--build", "--wait"); err != nil {
			return fail(err)
		}
		if err := inHome(dir, false, "make", "-s", "tools"); err != nil {
			return fail(err)
		}
	default:
		if !healthy(url) {
			fmt.Println("Starting the server ...")
			if err := inHome(dir, false, "docker", "compose", "up", "-d", "--wait"); err != nil {
				return fail(err)
			}
		}
	}
	if !waitFor(30*time.Second, func() bool { return healthy(url) }) {
		return fail(fmt.Errorf("the server does not answer at %s", url))
	}
	if _, err := collectorStatus(state); err != nil {
		fmt.Println("Starting the collector ...")
		if err := startCollector(dir, state); err != nil {
			return fail(err)
		}
	}
	fmt.Printf("Mission Control runs: %s\nYou can close this terminal. Stop with: amc stop\n", url)
	if !*noOpen {
		openBrowser(url)
	}
	return 0
}

func runStop(args []string) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	force := fs.Bool("force", false, "also stop tasks that run now")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir, err := home()
	if err != nil {
		return fail(err)
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	if h, err := collectorStatus(state); err == nil {
		if h.Health.Running > 0 && !*force {
			return fail(fmt.Errorf("%d tasks run now and would be interrupted; use amc stop --force", h.Health.Running))
		}
		if err := stopCollector(state, *force); err != nil {
			return fail(err)
		}
		fmt.Println("The collector is stopped.")
	}
	if !dockerRuns() {
		fmt.Println("Docker does not run, so the server is off too.")
		return 0
	}
	if err := inHome(dir, false, "docker", "compose", "stop"); err != nil {
		return fail(err)
	}
	fmt.Println("The server is stopped. The data stays. Start again with: amc")
	return 0
}

func runStatus(args []string) int {
	if len(args) > 0 {
		return fail(errors.New("status takes no arguments"))
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	url, _ := serverURL()
	code := 0
	if healthy(url) {
		fmt.Printf("Server     running  %s\n", url)
	} else {
		fmt.Printf("Server     off      %s\n", url)
		code = 1
	}
	h, err := collectorStatus(state)
	if err != nil {
		fmt.Println("Collector  off")
		return 1
	}
	fmt.Printf("Collector  running  %d tasks now, %d events waiting\n", h.Health.Running, h.Health.QueuedEvents)
	if h.Health.LastError != "" {
		fmt.Printf("           %s\n", h.Health.LastError)
	}
	if !h.Health.ExecutionEnabled || len(h.Health.AllowedRoots) == 0 {
		fmt.Println("Folders    none; choose one in the browser when you create a task")
		return code
	}
	fmt.Printf("Folders    %s\n", strings.Join(h.Health.AllowedRoots, "\n           "))
	return code
}

func runLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	size := fs.Int64("bytes", 8<<10, "how much of the end to show")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	f, err := os.Open(logPath(state))
	if err != nil {
		return fail(errors.New("there is no log yet; the collector was not started with amc"))
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > *size {
		if _, err := f.Seek(-*size, io.SeekEnd); err != nil {
			return fail(err)
		}
	}
	if _, err := io.Copy(os.Stdout, f); err != nil {
		return fail(err)
	}
	return 0
}

func openBrowser(url string) {
	name, args := "xdg-open", []string{url}
	switch runtime.GOOS {
	case "darwin":
		name = "open"
	case "windows":
		name, args = "rundll32", []string{"url.dll,FileProtocolHandler", url}
	}
	_ = exec.Command(name, args...).Start()
}
