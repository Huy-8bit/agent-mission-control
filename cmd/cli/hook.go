package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/providers/contracts"
)

// hookBudget is the most time an observed agent can lose in one hook call.
const hookBudget = time.Second

func init() {
	register("hook", subcommand{summary: "Entry point of provider hooks (reads JSON from stdin)", run: func(args []string) int {
		hook(args, os.Stdin, os.Stdout)
		return 0 // whatever happened: a hook must never disturb the agent
	}})
}

// hook passes one hook call on. It prints nothing but an approval decision.
func hook(args []string, stdin io.Reader, stdout io.Writer) {
	defer func() { _ = recover() }()
	if len(args) == 0 {
		return
	}
	// In a managed run the user's own observation hooks run too. The run has its own
	// hooks, marked with --managed, so the others stay silent.
	managed := os.Getenv(ipc.EnvExecutionID) != ""
	if managed != slices.Contains(args[1:], "--managed") {
		return
	}
	deadline := processStart.Add(hookBudget)
	body := readBody(stdin, deadline)
	if body == nil {
		return
	}
	state, err := ipc.StateDir()
	if err != nil {
		return
	}
	in := contracts.HookInput{ReceivedAt: processStart.UTC(), Body: body}
	if id, err := uuid.Parse(os.Getenv(ipc.EnvExecutionID)); err == nil {
		in.ExecutionID = &id
	}
	if id, err := uuid.Parse(os.Getenv(ipc.EnvTaskID)); err == nil {
		in.TaskID = &id
	}
	m := ipc.Message{Provider: args[0], Hook: &in, WaitDecision: managed && os.Getenv(ipc.EnvApprovals) == "1" && wantsDecision(body)}
	if m.WaitDecision {
		sec, err := strconv.Atoi(os.Getenv(ipc.EnvApprovalTimeout))
		if err != nil || sec <= 0 {
			sec = 300
		}
		// The collector ends the wait; the extra time is for its last check.
		deadline = processStart.Add(time.Duration(sec)*time.Second + 10*time.Second)
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	reply, err := ipc.Send(ctx, state, m)
	if err == nil {
		_, _ = stdout.Write(reply.Output)
		return
	}
	var op *net.OpError
	if m.WaitDecision && !(errors.As(err, &op) && op.Op == "dial") {
		return // the collector has the request
	}
	_ = ipc.WriteInbox(state, m)
}

// readBody returns the input, or nil if it is not usable or does not come in time.
func readBody(r io.Reader, deadline time.Time) []byte {
	got := make(chan []byte, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r, ipc.MaxHookBody+1))
		if len(b) > ipc.MaxHookBody {
			_, _ = io.Copy(io.Discard, r) // the writer must not get a broken pipe
			b = nil
		}
		if err != nil || !json.Valid(b) {
			b = nil
		}
		got <- b
	}()
	select {
	case b := <-got:
		return b
	case <-time.After(time.Until(deadline)):
		return nil
	}
}

func wantsDecision(body []byte) bool {
	var h struct {
		Event string `json:"hook_event_name"`
	}
	return json.Unmarshal(body, &h) == nil && h.Event == "PermissionRequest"
}
