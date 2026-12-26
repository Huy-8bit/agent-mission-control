// Command amc-collector observes the coding agents of one machine and delivers their
// events to the Mission Control server.
package main

import (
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
	"os/signal"
	"strings"
	"syscall"
	"time"

	"missioncontrol/internal/collector"
	"missioncontrol/internal/collector/ipc"
	"missioncontrol/providers/claudecode"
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

func open(config string, log *slog.Logger) (*collector.Daemon, error) {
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
	mk, err := mock.New(c.Providers[mock.ID])
	if err != nil {
		return nil, err
	}
	if mk != nil {
		list = append(list, mk)
	}
	for id := range c.Providers {
		if id != claudecode.ID && id != mock.ID {
			log.Warn("the configuration names an unknown provider", "provider", id)
		}
	}
	return collector.New(collector.Options{Config: c, StateDir: state, Adapters: list, Reserved: []string{claudecode.ID, mock.ID}, Log: log, ConfigPath: path})
}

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
	d, err := open(*config, log)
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
	d, err := open(*config, log)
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
