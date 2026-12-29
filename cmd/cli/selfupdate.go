package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
)

func init() {
	register("self-update", subcommand{summary: "Install the source as it is now: back up, build, try on a copy, replace", run: runSelfUpdate})
}

const (
	tryName     = "amc-update-try" // the container, volume and database of the trial
	tryDatabase = "amc_update_try"
	keepBackups = 3
)

// updater installs the source. Until the step "replace" the running app is not touched.
type updater struct {
	dir, state, url string
	u               ipc.Update
	image, before   string // the name of the image, and the ID of the one that runs now
	runs            string // the version that runs now, empty when that is not known
}

func runSelfUpdate(args []string) int {
	fs := flag.NewFlagSet("self-update", flag.ContinueOnError)
	id := fs.String("id", "", "the ID of the request")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if os.Getenv(ipc.EnvExecutionID) != "" {
		return fail(errors.New("a task cannot install a new version; the person does it with the button in the app"))
	}
	dir, err := home()
	if err != nil {
		return fail(err)
	}
	state, err := ipc.StateDir()
	if err != nil {
		return fail(err)
	}
	x := &updater{dir: dir, state: state, u: ipc.Update{ID: uuid.New(), State: ipc.UpdateRunning, StartedAt: time.Now().UTC()}}
	x.url, _ = serverURL()
	if *id != "" {
		if x.u.ID, err = uuid.Parse(*id); err != nil {
			return fail(err)
		}
	} else if u := ipc.ReadUpdate(state); u != nil && u.State == ipc.UpdateRunning {
		return fail(errors.New("an update is running already"))
	}
	alive := make(chan struct{})
	defer close(alive)
	step := make(chan string)
	go func() { // the only writer while the work goes on
		for {
			select {
			case <-alive:
				return
			case s := <-step:
				x.u.Step = s
				_ = ipc.WriteUpdate(state, x.u)
				step <- ""
			case <-time.After(20 * time.Second):
				_ = ipc.WriteUpdate(state, x.u)
			}
		}
	}()
	err = x.install(func(s string) {
		fmt.Println(time.Now().Format("15:04:05"), s)
		step <- s
		<-step
	})
	alive <- struct{}{}
	now := time.Now().UTC()
	x.u.State, x.u.EndedAt, x.u.Runs = ipc.UpdateDone, &now, x.runs
	if err != nil {
		x.u.State, x.u.Error = ipc.UpdateFailed, tail(err.Error(), 1500)
	}
	if werr := ipc.WriteUpdate(state, x.u); werr != nil && err == nil {
		err = werr
	}
	if err != nil {
		return fail(err)
	}
	fmt.Println("Mission Control runs the new version:", x.url)
	return 0
}

func (x *updater) install(step func(string)) error {
	x.runs = ipc.RunsOld
	step("check")
	for _, c := range []string{"docker", "go"} {
		if _, err := exec.LookPath(c); err != nil {
			return fmt.Errorf("%s was not found", c)
		}
	}
	if err := startDocker(); err != nil {
		return err
	}
	if err := x.idle(0); err != nil {
		return err
	}
	config, err := x.out("docker", "compose", "config", "--format", "json", "server")
	if err != nil {
		return err
	}
	if x.image, err = serverImage([]byte(config)); err != nil {
		return err
	}
	container, err := x.out("docker", "compose", "ps", "-q", "server")
	if err != nil {
		return err
	}
	if container == "" {
		return errors.New("the server does not run")
	}
	if x.before, err = x.out("docker", "inspect", "--format", "{{.Image}}", container); err != nil {
		return err
	}

	step("backup")
	dump, err := x.backup()
	if err != nil {
		return fmt.Errorf("the backup failed, so nothing was changed: %w", err)
	}

	step("build")
	next := filepath.Join(x.dir, "bin", "next")
	if err := os.MkdirAll(next, 0o755); err != nil {
		return err
	}
	for name, pkg := range x.tools() {
		if err := x.do("go", "build", "-trimpath", "-o", filepath.Join(next, name), pkg); err != nil {
			return fmt.Errorf("the new version could not be built: %w", err)
		}
	}
	err = x.do("docker", "compose", "build", "server")
	if err == nil {
		step("try")
		err = x.try(dump)
	} else {
		err = fmt.Errorf("the new version could not be built: %w", err)
	}
	if err == nil {
		err = x.idle(5 * time.Minute)
	}
	if err != nil {
		return errors.Join(err, x.keepOld())
	}

	step("replace")
	x.runs = ""
	if err := x.do("docker", "compose", "up", "-d", "--no-build", "--wait", "server"); err != nil || !waitFor(30*time.Second, func() bool { return healthy(x.url) }) {
		back := x.keepOld()
		if back == nil {
			back = x.do("docker", "compose", "up", "-d", "--no-build", "--wait", "server")
		}
		if back != nil {
			return fmt.Errorf("the new version did not start, and the old one did not come back either: %w. The data as it was before is in %s", back, dump)
		}
		x.runs = ipc.RunsOld
		if err == nil {
			err = errors.New("it did not answer in time")
		}
		return fmt.Errorf("the new version did not start, so the old one runs again. %w", err)
	}

	x.runs = ipc.RunsNew
	step("collector")
	return x.replaceTools(next)
}

// serverImage reads the name of the image of the server. "docker compose config --images server"
// is no use here: it also names the image of the database, in any order, and keepOld would then
// give the name of PostgreSQL to the server.
func serverImage(config []byte) (string, error) {
	var c struct {
		Services map[string]struct {
			Image string `json:"image"`
		} `json:"services"`
	}
	if err := json.Unmarshal(config, &c); err != nil {
		return "", fmt.Errorf("docker compose config: %w", err)
	}
	if c.Services["server"].Image == "" {
		return "", errors.New("the image of the server has no name in compose.yaml")
	}
	return c.Services["server"].Image, nil
}

func (x *updater) tools() map[string]string {
	amc := "amc"
	if strings.HasSuffix(collectorName(), ".exe") {
		amc += ".exe"
	}
	return map[string]string{collectorName(): "./cmd/collector", amc: "./cmd/cli"}
}

// idle waits until no task runs.
func (x *updater) idle(limit time.Duration) error {
	n := 0
	if waitFor(limit, func() bool {
		h, err := collectorStatus(x.state)
		if err != nil {
			n = 0
			return true // no collector, so no tasks
		}
		n = h.Health.Running
		return n == 0
	}) {
		return nil
	}
	return fmt.Errorf("%d tasks run now", n)
}

// keepOld gives the name of the image back to the version that ran before.
func (x *updater) keepOld() error { return x.do("docker", "tag", x.before, x.image) }

func (x *updater) backup() (string, error) {
	dir := filepath.Join(x.dir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "update-"+time.Now().Format("20060102-150405")+".dump")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer f.Close()
	cmd, errOut := x.cmd("docker", "compose", "exec", "-T", "db", "pg_dump", "-U", "amc", "-Fc", "amc")
	cmd.Stdout = f
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w\n%s", err, errOut)
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// Only files of this command are cleaned up, never a backup that a person made.
	old, _ := filepath.Glob(filepath.Join(dir, "update-*.dump"))
	slices.Sort(old)
	for len(old) > keepBackups {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	return path, nil
}

// try starts the new version on a copy of the data, without a port, files or Telegram.
func (x *updater) try(dump string) (err error) {
	clean := func() {
		_ = x.do("docker", "rm", "-f", tryName)
		_ = x.do("docker", "volume", "rm", "-f", tryName)
		_ = x.do("docker", "compose", "exec", "-T", "db", "dropdb", "-U", "amc", "--if-exists", "--force", tryDatabase)
	}
	clean()
	defer clean()
	if err := x.do("docker", "compose", "exec", "-T", "db", "createdb", "-U", "amc", tryDatabase); err != nil {
		return err
	}
	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd, errOut := x.cmd("docker", "compose", "exec", "-T", "db", "pg_restore", "-U", "amc", "--no-owner", "--exit-on-error", "-d", tryDatabase)
	cmd.Stdin = f
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the copy of the data could not be made: %w\n%s", err, errOut)
	}
	cmd, errOut = x.cmd("docker", "compose", "run", "-d", "--no-deps", "--name", tryName, "-e", "TELEGRAM_BOT_TOKEN=", "-v", tryName+":/data", "server")
	cmd.Env = append(os.Environ(), "AMC_DB_NAME="+tryDatabase)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the trial did not start: %w\n%s", err, errOut)
	}
	state := ""
	if waitFor(3*time.Minute, func() bool {
		state, _ = x.out("docker", "inspect", "--format", "{{.State.Status}} {{.State.Health.Status}}", tryName)
		return state == "running healthy" || strings.HasPrefix(state, "exited")
	}) && state == "running healthy" {
		return nil
	}
	logs, _ := x.cmdAll("docker", "logs", "--tail", "15", tryName)
	return fmt.Errorf("the new version did not work on a copy of the data, so the running one was left alone (%s)\n%s", state, logs)
}

func (x *updater) replaceTools(next string) error {
	_, err := collectorStatus(x.state)
	ran := err == nil
	if ran {
		if err := x.idle(5 * time.Minute); err != nil {
			return fmt.Errorf("the app is new, but the collector is still the old one: %w", err)
		}
		if err := stopCollector(x.state, false); err != nil {
			return fmt.Errorf("the app is new, but the collector is still the old one: %w", err)
		}
	}
	bin := filepath.Join(x.dir, "bin")
	swap := func(from, to func(name string) string) error {
		for name := range x.tools() {
			if err := os.Rename(from(name), to(name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		return nil
	}
	now := func(n string) string { return filepath.Join(bin, n) }
	old := func(n string) string { return filepath.Join(bin, n+".old") }
	err = swap(now, old)
	if err == nil {
		err = swap(func(n string) string { return filepath.Join(next, n) }, now)
	}
	if err == nil && ran {
		err = startCollector(x.dir, x.state)
	}
	if err == nil {
		return nil
	}
	back := swap(old, now)
	if back == nil && ran {
		back = startCollector(x.dir, x.state)
	}
	if back != nil {
		return fmt.Errorf("the app is new, but the collector does not run. Type amc in a terminal: %w", back)
	}
	return fmt.Errorf("the app is new, but the new collector did not start, so the old one runs again: %w", err)
}

func (x *updater) cmd(name string, args ...string) (*exec.Cmd, *strings.Builder) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	c := exec.CommandContext(ctx, name, args...)
	context.AfterFunc(ctx, cancel)
	c.Dir = x.dir
	out := &strings.Builder{}
	c.Stderr = out
	return c, out
}

func (x *updater) cmdAll(name string, args ...string) (string, error) {
	c, out := x.cmd(name, args...)
	c.Stdout = out
	err := c.Run()
	return strings.TrimSpace(out.String()), err
}

func (x *updater) do(name string, args ...string) error {
	out, err := x.cmdAll(name, args...)
	if err != nil {
		return fmt.Errorf("%s: %w\n%s", name, err, tail(out, 1200))
	}
	return nil
}

func (x *updater) out(name string, args ...string) (string, error) {
	c, errOut := x.cmd(name, args...)
	var b strings.Builder
	c.Stdout = &b
	if err := c.Run(); err != nil {
		return "", fmt.Errorf("%s: %w\n%s", name, err, errOut)
	}
	return strings.TrimSpace(b.String()), nil
}

// tail keeps the end, where the reason of a failure is.
func tail(s string, most int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= most {
		return string(r)
	}
	return "… " + string(r[len(r)-most:])
}
