package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/plugin"
)

func init() {
	register("plugin-run", subcommand{summary: "For the collector: become the tool server of a plugin in a run", run: runPlugin, hidden: true})
}

// runPlugin asks the collector how to start the plugin, and becomes that program. The
// arguments name everything, because a provider may not hand its environment on. Secrets
// come over the private socket and are only in the environment of the plugin.
func runPlugin(args []string) int {
	fs := flag.NewFlagSet("plugin-run", flag.ContinueOnError)
	state := fs.String("state", "", "state directory of the collector")
	execution := fs.String("execution", "", "ID of the run")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	run, err := uuid.Parse(*execution)
	if err != nil || *state == "" || fs.NArg() != 1 {
		return fail(errors.New("plugin-run is called by the collector"))
	}
	id, err := uuid.Parse(fs.Arg(0))
	if err != nil {
		return fail(errors.New("the ID of the plugin is not valid"))
	}
	if runtime.GOOS == "windows" {
		return fail(errors.New("plugins are not supported on Windows"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var l plugin.Launch
	if err := ipc.Call(ctx, *state, http.MethodPost, "/v1/plugin", ipc.PluginRun{ExecutionID: run, PluginID: id, PID: os.Getpid()}, &l); err != nil {
		return fail(err)
	}
	if err := os.Chdir(l.Dir); err != nil {
		return fail(errors.New("the folder of the plugin is not there"))
	}
	err = syscall.Exec(l.Command, append([]string{l.Command}, l.Args...), l.Env.List())
	return fail(fmt.Errorf("the program of the plugin does not start: %w", err)) // names no value
}
