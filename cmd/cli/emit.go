package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/providers/claudecode"
	"missioncontrol/providers/codex"
	"missioncontrol/providers/mock"
)

func init() {
	register("emit", subcommand{summary: "Report events of a custom agent", run: func(args []string) int {
		if err := emit(args, os.Stdin); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return fail(err)
		}
		return 0
	}})
}

func emit(args []string, stdin io.Reader) error {
	fs := flag.NewFlagSet("amc emit", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: amc emit --provider ID --type TYPE --session ID [flags]\n       amc emit --provider ID < events.jsonl\n\nJSON lines have the fields type, session, agent, parent_agent, tool_call, task, key, severity, summary, timestamp, payload.\n\n")
		fs.PrintDefaults()
	}
	var c ipc.CustomEvent
	var typ, payload, severity string
	provider := fs.String("provider", "", "your own provider ID, such as my-agent")
	fs.StringVar(&typ, "type", "", "event type, such as tool.completed")
	fs.StringVar(&c.Session, "session", "", "session ID of your agent")
	fs.StringVar(&c.Agent, "agent", "", "agent ID; empty for the main agent")
	fs.StringVar(&c.ParentAgent, "parent-agent", "", "ID of the parent agent; empty for the main agent")
	fs.StringVar(&c.ToolCall, "tool-call", "", "ID of the tool call")
	fs.StringVar(&c.Task, "task", "", "ID of the task")
	fs.StringVar(&c.Key, "key", "", "natural key; the same key is stored once")
	fs.StringVar(&c.Summary, "summary", "", "one line for people")
	fs.StringVar(&severity, "severity", "", "info, warn or error")
	fs.StringVar(&payload, "payload", "", "payload as a JSON object")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *provider == "" {
		return errors.New("--provider is required")
	}
	if *provider == claudecode.ID || *provider == codex.ID || *provider == mock.ID {
		return fmt.Errorf("%q is a built-in provider; choose your own ID", *provider)
	}
	var list []ipc.CustomEvent
	if typ != "" {
		c.Type, c.Severity, c.Timestamp = event.Type(typ), event.Severity(severity), time.Now().UTC()
		if payload != "" {
			if !json.Valid([]byte(payload)) {
				return errors.New("--payload is not valid JSON")
			}
			c.Payload = json.RawMessage(payload)
		}
		return deliver(*provider, append(list, c))
	}
	r := bufio.NewScanner(stdin)
	r.Buffer(nil, 1<<20)
	size := 0
	for n := 1; r.Scan(); n++ {
		if len(r.Bytes()) == 0 {
			continue
		}
		var c ipc.CustomEvent
		if err := json.Unmarshal(r.Bytes(), &c); err != nil {
			return fmt.Errorf("line %d: %w", n, err)
		}
		if c.Timestamp.IsZero() {
			c.Timestamp = time.Now().UTC()
		}
		list = append(list, c)
		if size += len(r.Bytes()); len(list) >= 200 || size > 2<<20 {
			if err := deliver(*provider, list); err != nil {
				return err
			}
			list, size = nil, 0
		}
	}
	if err := r.Err(); err != nil {
		return err
	}
	if len(list) == 0 {
		return nil
	}
	return deliver(*provider, list)
}

func deliver(provider string, list []ipc.CustomEvent) error {
	state, err := ipc.StateDir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	m := ipc.Message{Provider: provider, Custom: list}
	_, err = ipc.Send(ctx, state, m)
	var op *net.OpError
	if errors.As(err, &op) { // no collector now; it takes the inbox when it starts
		if ierr := ipc.WriteInbox(state, m); ierr != nil {
			return errors.Join(err, ierr)
		}
		return nil
	}
	return err
}
