// Command amc-collector observes the coding agents of one machine and delivers their
// events to the Mission Control server.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/disk"
	"missioncontrol/providers/claudecode"
	"missioncontrol/providers/codex"
	"missioncontrol/providers/contracts"
	"missioncontrol/providers/mock"
)

const usage = `Usage: amc-collector <command> [flags]

  init --server URL --token TOKEN   write the configuration
  allow DIR...                      let Mission Control run tasks below these directories
  allow --off                       switch running tasks off again
  run                               observe and deliver until stopped
  status                            show the state of the running collector
  import --hours N                  read old sessions from the local logs
  plugin list                       show the plugins of this machine
  plugin secret NAME [FIELD]        store a password or another secret; it is read from stdin
  plugin approve [--allow A,B] NAME look at a plugin and allow it, in a terminal
  plugin remove NAME                delete a plugin with its settings and secrets

All commands accept --config PATH (or AMC_CONFIG).
The token can also come from AMC_TOKEN, or from stdin with --token -.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	args := os.Args[2:]
	switch os.Args[1] {
	case "init":
		err = initialize(args)
	case "allow":
		err = allow(args)
	case "run":
		err = run(ctx, args)
	case "status":
		err = status(ctx, args)
	case "import":
		err = importHistory(ctx, args)
	case "plugin":
		err = plugins(ctx, args)
	case "version", "--version":
		fmt.Println(collector.Version)
	case "help", "-h", "--help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "amc-collector: unknown command %q\n\n%s", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "amc-collector:", err)
		stop()
		os.Exit(1)
	}
}

func flags(name string) (*flag.FlagSet, *string) {
	f := flag.NewFlagSet("amc-collector "+name, flag.ContinueOnError)
	return f, f.String("config", "", "configuration file")
}

func initialize(args []string) error {
	f, config := flags("init")
	server := f.String("server", "", "URL of the server, such as http://127.0.0.1:7410")
	token := f.String("token", "", "collector token; \"-\" reads it from stdin")
	if err := f.Parse(args); err != nil {
		return err
	}
	switch *token {
	case "":
		*token = os.Getenv("AMC_TOKEN")
	case "-":
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
		if err != nil {
			return err
		}
		*token = strings.TrimSpace(string(b))
	}
	if *server == "" || *token == "" {
		return errors.New("--server and --token are required")
	}
	path, err := collector.ConfigPath(*config)
	if err != nil {
		return err
	}
	c := collector.DefaultConfig()
	c.Providers[claudecode.ID] = json.RawMessage(`{"enabled":true}`)
	c.Providers[codex.ID] = json.RawMessage(`{"enabled":true}`)
	c.Providers[mock.ID] = json.RawMessage(`{"enabled":false}`)
	b, err := os.ReadFile(path)
	switch {
	case err == nil: // keep the machine ID and the settings of an earlier setup
		if err := json.Unmarshal(b, &c); err != nil {
			return fmt.Errorf("%s exists and is not readable: %w", path, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	c.ServerURL, c.Token = *server, *token
	if err := collector.SaveConfig(path, c); err != nil {
		return err
	}
	if _, err := collector.LoadConfig(path); err != nil {
		return err
	}
	state, err := ipc.StateDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	fmt.Printf("Configuration: %s\nMachine ID:    %s\nState:         %s\n", path, c.MachineID, state)
	return nil
}

// open makes the daemon. Only "run" gives it a power system.
func open(config string, log *slog.Logger, power collector.PowerSystem) (*collector.Daemon, error) {
	path, err := collector.ConfigPath(config)
	if err != nil {
		return nil, err
	}
	c, err := collector.LoadConfig(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s does not exist; run \"amc-collector init\" first", path)
	}
	if err != nil {
		return nil, err
	}
	state, err := ipc.StateDir()
	if err != nil {
		return nil, err
	}
	var list []contracts.Adapter
	cc, err := claudecode.New(c.Providers[claudecode.ID])
	if err != nil {
		return nil, err
	}
	if cc != nil {
		list = append(list, cc)
	}
	cx, err := codex.New(c.Providers[codex.ID], state)
	if err != nil {
		return nil, err
	}
	if cx != nil {
		list = append(list, cx)
	}
	mk, err := mock.New(c.Providers[mock.ID])
	if err != nil {
		return nil, err
	}
	if mk != nil {
		list = append(list, mk)
	}
	builtin := []string{claudecode.ID, codex.ID, mock.ID}
	for id := range c.Providers {
		if !slices.Contains(builtin, id) {
			log.Warn("the configuration names an unknown provider", "provider", id)
		}
	}
	folder := c.PluginFolder
	if home := ipc.AppHome(); folder == "" && home != "" {
		folder = filepath.Join(home, "plugins")
	} else if folder == "" {
		folder = filepath.Join(filepath.Dir(path), "plugins")
	}
	opt := collector.Options{PluginFolder: folder, Config: c, StateDir: state, Adapters: list, Reserved: builtin, Log: log, ConfigPath: path, Power: power,
		Instructions: append(claudecode.InstructionFiles(), codex.InstructionFiles()...)}
	if noWindows != nil {
		noWindows(&opt)
	}
	d, err := collector.New(opt)
	if err != nil {
		return nil, err
	}
	if err := disk.UseTemp(filepath.Join(state, "tmp")); err != nil { // New holds the lock of the folder
		return nil, errors.Join(err, d.Close())
	}
	return d, nil
}

// noWindows is nil in every program that people get. Only the end-to-end tests build the
// collector with the tag amc_e2e, which replaces the windows of the system.
var noWindows func(*collector.Options)

func logger(level string) (*slog.Logger, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		return nil, err
	}
	return slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: l})), nil
}

func run(ctx context.Context, args []string) error {
	f, config := flags("run")
	level := f.String("log-level", "info", "debug, info, warn or error")
	if err := f.Parse(args); err != nil {
		return err
	}
	log, err := logger(*level)
	if err != nil {
		return err
	}
	d, err := open(*config, log, collector.SystemPower())
	if err != nil {
		return err
	}
	return d.Run(ctx)
}

// allow edits the local execution policy. Only a person on this machine can do that.
func allow(args []string) error {
	f, config := flags("allow")
	off := f.Bool("off", false, "switch running tasks off")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *off == (f.NArg() > 0) {
		return errors.New("name at least one directory, or use --off")
	}
	path, err := collector.ConfigPath(*config)
	if err != nil {
		return err
	}
	c, err := collector.LoadConfig(path)
	if err != nil {
		return err
	}
	c.Execution.Enabled = !*off
	for _, a := range f.Args() {
		if _, err := c.Execution.Allow(a); err != nil {
			return err
		}
	}
	if err := collector.SaveConfig(path, c); err != nil {
		return err
	}
	if *off {
		fmt.Println("Running tasks is off. Restart the collector.")
		return nil
	}
	fmt.Printf("Mission Control may run tasks below:\n  %s\nRestart the collector.\n", strings.Join(c.Execution.AllowedRoots, "\n  "))
	return nil
}

func status(ctx context.Context, args []string) error {
	f, _ := flags("status")
	if err := f.Parse(args); err != nil {
		return err
	}
	state, err := ipc.StateDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var h json.RawMessage
	if err := ipc.Call(ctx, state, http.MethodGet, "/v1/status", nil, &h); err != nil {
		return fmt.Errorf("the collector does not answer: %w", err)
	}
	e := json.NewEncoder(os.Stdout)
	e.SetIndent("", "  ")
	return e.Encode(h)
}

func importHistory(ctx context.Context, args []string) error {
	f, config := flags("import")
	hours := f.Int("hours", 0, "how far to look back")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *hours <= 0 {
		return errors.New("--hours must be positive")
	}
	state, err := ipc.StateDir()
	if err != nil {
		return err
	}
	probe, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if ipc.Call(probe, state, http.MethodGet, "/v1/status", nil, nil) == nil {
		if err := ipc.Call(ctx, state, http.MethodPost, "/v1/import", map[string]int{"hours": *hours}, nil); err != nil {
			return err
		}
		fmt.Println("Imported. The running collector delivers the events.")
		return nil
	}
	log, err := logger("warn")
	if err != nil {
		return err
	}
	d, err := open(*config, log, nil)
	if err != nil {
		return err
	}
	left, err := d.ImportOnce(ctx, time.Duration(*hours)*time.Hour)
	if err != nil {
		return err
	}
	if left > 0 {
		fmt.Printf("Imported. %d events wait on disk until the collector runs.\n", left)
		return nil
	}
	fmt.Println("Imported and delivered.")
	return nil
}

// plugins looks after the plugins without the web app, for a machine without a window.
func plugins(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("use: plugin list, plugin secret NAME [FIELD], plugin approve [--allow A,B] NAME, or plugin remove NAME")
	}
	f, _ := flags("plugin " + args[0])
	allow := f.String("allow", "", "with approve: read-only tools that run without a question, with commas; - for none")
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	state, err := ipc.StateDir()
	if err != nil {
		return err
	}
	one := func() error {
		if f.NArg() != 1 {
			return errors.New("name one plugin; see amc-collector plugin list")
		}
		if os.Getenv(ipc.EnvExecutionID) != "" {
			return errors.New("a task cannot do that; use your own terminal")
		}
		return nil
	}
	switch args[0] {
	case "list":
		list, err := collector.ListPlugins(state)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Println("No plugin is installed on this machine.")
		}
		for _, p := range list {
			fmt.Printf("%-24s %-12s %-12s %s  %s\n", p.Key, p.Version, p.Status, p.Digest[:12], p.Reason)
		}
		return nil
	case "secret":
		if n := f.NArg(); n != 1 && n != 2 {
			return errors.New("use: plugin secret NAME [FIELD]; the value comes from stdin")
		}
		if os.Getenv(ipc.EnvExecutionID) != "" {
			return errors.New("a task cannot do that; use your own terminal")
		}
		value, err := secretInput()
		if err != nil {
			return err
		}
		p, err := collector.SetPluginSecret(state, f.Arg(0), f.Arg(1), value)
		if err != nil {
			return err
		}
		fmt.Printf("Saved for %s. It is now %s. Press Look again on the plugin page to see it there.\n", p.Key, p.Status)
		return nil
	case "approve":
		if err := one(); err != nil {
			return err
		}
		tty, err := terminal()
		if err != nil {
			return err
		}
		defer tty.Close()
		var tools []string
		switch *allow {
		case "":
		case "-":
			tools = []string{}
		default:
			tools = strings.Split(*allow, ",")
		}
		language := "en"
		if strings.HasPrefix(os.Getenv("LANG"), "vi") {
			language = "vi"
		}
		return collector.ApprovePlugin(state, f.Arg(0), tools, language, tty, tty)
	case "remove":
		if err := one(); err != nil {
			return err
		}
		if err := collector.RemovePlugin(ctx, state, f.Arg(0)); err != nil {
			return err
		}
		fmt.Println("Removed. Press Check on the plugin page to see it there.")
		return nil
	}
	return fmt.Errorf("unknown command: plugin %s", args[0])
}

// secretInput reads a value from stdin. It is no argument, because the list of processes and
// the history of the shell show those. At a terminal it stays hidden.
func secretInput() (string, error) {
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		fmt.Fprint(os.Stderr, "Value (it stays hidden): ")
		stty := func(arg string) error {
			c := exec.Command("stty", arg)
			c.Stdin = os.Stdin
			return c.Run()
		}
		if err := stty("-echo"); err != nil {
			return "", errors.New("the value cannot be hidden here; send it through a pipe")
		}
		defer func() { _ = stty("echo"); fmt.Fprintln(os.Stderr) }()
		line, err := bufio.NewReader(io.LimitReader(os.Stdin, 1<<17)).ReadString('\n')
		if line = strings.TrimRight(line, "\r\n"); line == "" {
			return "", errors.Join(errors.New("no value was given"), err)
		}
		return line, nil
	}
	b, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<17))
	if err != nil {
		return "", errors.New("the value cannot be read")
	}
	v := strings.TrimRight(string(b), "\r\n")
	if v == "" || v == "null" { // null is what jq prints for a field that is not there
		return "", errors.New("no value was given")
	}
	return v, nil
}

// terminal opens the terminal of this program. A pipe or a file as input is refused, so
// that a script does not answer by accident.
func terminal() (*os.File, error) {
	refused := errors.New("an approval needs a person at a terminal")
	for _, f := range []*os.File{os.Stdin, os.Stdout} {
		if st, err := f.Stat(); err != nil || st.Mode()&os.ModeCharDevice == 0 {
			return nil, refused
		}
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return nil, refused
	}
	return tty, nil
}
