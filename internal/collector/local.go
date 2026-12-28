package collector

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/ipc"
	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

var customProvider = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// errPermanent marks a message that will never be accepted.
var errPermanent = errors.New("message refused")

// listen opens the socket for this user only.
func (d *Daemon) listen() (net.Listener, string, error) {
	path, private := ipc.ChooseSocketPath(d.state)
	if private {
		dir := filepath.Dir(path)
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, "", err
		}
		if !ownDir(dir) {
			return nil, "", fmt.Errorf("%s is not a private directory of this user", dir)
		}
	}
	os.Remove(path) // left by a crash; the lock says that nobody uses it
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, "", err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close()
		return nil, "", err
	}
	return l, path, ipc.PublishSocketPath(d.state, path)
}

func (d *Daemon) handler() http.Handler {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /v1/message", func(w http.ResponseWriter, r *http.Request) {
		var m ipc.Message
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, ipc.MaxMessage)).Decode(&m); err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "unreadable message: " + err.Error()})
			return
		}
		out, err := d.accept(r.Context(), m)
		switch {
		case errors.Is(err, errPermanent):
			reply(w, http.StatusBadRequest, ipc.Reply{Error: err.Error()})
		case err != nil:
			reply(w, http.StatusInternalServerError, ipc.Reply{Error: err.Error()})
		default:
			reply(w, http.StatusOK, ipc.Reply{Output: out})
		}
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, d.Status(r.Context()))
	})
	mux.HandleFunc("POST /v1/import", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Hours int `json:"hours"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil || in.Hours <= 0 {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "hours must be positive"})
			return
		}
		if err := d.importHistory(r.Context(), time.Duration(in.Hours)*time.Hour); err != nil {
			reply(w, http.StatusInternalServerError, ipc.Reply{Error: err.Error()})
			return
		}
		reply(w, http.StatusOK, ipc.Reply{})
	})
	mux.HandleFunc("POST /v1/picture", func(w http.ResponseWriter, r *http.Request) {
		var in ipc.Picture
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "unreadable request"})
			return
		}
		if err := d.sendPicture(r.Context(), in); err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: err.Error()})
			return
		}
		reply(w, http.StatusOK, ipc.Reply{})
	})
	mux.HandleFunc("POST /v1/knowledge", func(w http.ResponseWriter, r *http.Request) {
		var in ipc.KnowledgeCall
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "unreadable request"})
			return
		}
		out, err := d.knowledgeTool(r.Context(), in)
		if err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: err.Error()})
			return
		}
		reply(w, http.StatusOK, map[string]any{"result": out})
	})
	mux.HandleFunc("POST /v1/plugin", func(w http.ResponseWriter, r *http.Request) {
		var in ipc.PluginRun
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "unreadable request"})
			return
		}
		l, err := d.launchPlugin(in)
		if err != nil {
			reply(w, http.StatusForbidden, ipc.Reply{Error: err.Error()})
			return
		}
		reply(w, http.StatusOK, l)
	})
	mux.HandleFunc("POST /v1/stop", func(w http.ResponseWriter, r *http.Request) {
		var in ipc.Stop
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
			reply(w, http.StatusBadRequest, ipc.Reply{Error: "unreadable request"})
			return
		}
		if n := d.runner.running(); n > 0 && !in.Force {
			reply(w, http.StatusConflict, ipc.Reply{Error: fmt.Sprintf("%d tasks run now and would be interrupted", n)})
			return
		}
		reply(w, http.StatusAccepted, ipc.Reply{})
		d.stop()
	})
	return mux
}

// accept handles one message from the socket or the inbox.
func (d *Daemon) accept(ctx context.Context, m ipc.Message) ([]byte, error) {
	if len(m.Custom) > 0 {
		return nil, d.acceptCustom(ctx, m)
	}
	if m.Hook == nil {
		return nil, fmt.Errorf("%w: empty", errPermanent)
	}
	a := d.adapters[m.Provider]
	n, ok := a.(contracts.HookNormalizer)
	if !ok {
		return nil, fmt.Errorf("%w: provider %q is not enabled or has no hooks", errPermanent, m.Provider)
	}
	in := *m.Hook
	if now := time.Now(); in.ReceivedAt.IsZero() || in.ReceivedAt.After(now.Add(time.Minute)) {
		in.ReceivedAt = now
	}
	in.ReceivedAt = in.ReceivedAt.UTC()

	var x *run
	var req *event.Event
	ap, _ := a.(contracts.Approver)
	if m.WaitDecision && ap != nil && in.ExecutionID != nil {
		if x = d.runner.get(*in.ExecutionID); x != nil && x.spec.Provider == m.Provider {
			var err error
			if req, err = ap.ApprovalFromHook(ctx, d.env, in); err != nil {
				return nil, fmt.Errorf("%w: %v", errPermanent, err)
			}
			if req != nil && (req.SessionID == nil || *req.SessionID != x.session) {
				req = nil // another session that inherited the environment
			}
		}
	}
	if req != nil && x.spec.Isolated { // nobody is asked: there is nothing to allow
		x.requestStop(stopTool)
		return ap.EncodeDecision(event.ApprovalRejected, "This run has no tools"), nil
	}
	events, err := n.NormalizeHook(ctx, d.env, in)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errPermanent, err)
	}
	kept := events[:0]
	for _, e := range events {
		if req != nil && e.EventID == req.EventID {
			continue // decide sends it, with its deadline
		}
		if e.ExecutionID == nil {
			e.ExecutionID = in.ExecutionID
		}
		if e.TaskID == nil {
			e.TaskID = in.TaskID
		}
		kept = append(kept, e)
	}
	// The hook may stop waiting; its event must be stored all the same.
	if err := d.pipe.emit(context.WithoutCancel(ctx), kept...); err != nil {
		return nil, err
	}
	if req == nil {
		return nil, nil
	}
	return d.decide(ctx, x, ap, *req, in.ReceivedAt), nil
}

// acceptCustom turns events of a custom agent into normalized ones.
func (d *Daemon) acceptCustom(ctx context.Context, m ipc.Message) error {
	if !customProvider.MatchString(m.Provider) {
		return fmt.Errorf("%w: the provider ID must match %s", errPermanent, customProvider)
	}
	if d.adapters[m.Provider] != nil || d.reserved[m.Provider] {
		return fmt.Errorf("%w: %q is a built-in provider", errPermanent, m.Provider)
	}
	var out []event.Event
	for i, c := range m.Custom {
		e, err := d.custom(m.Provider, c)
		if err != nil {
			return fmt.Errorf("%w: event %d: %v", errPermanent, i+1, err)
		}
		out = append(out, e)
	}
	return d.pipe.emit(ctx, out...)
}

func (d *Daemon) custom(provider string, c ipc.CustomEvent) (event.Event, error) {
	if c.Type == event.ExecutionUpdated || c.Type == event.PermissionChanged {
		return event.Event{}, fmt.Errorf("%s is reserved for managed runs", c.Type)
	}
	if c.Session == "" {
		return event.Event{}, errors.New("session is required")
	}
	if c.Timestamp.IsZero() {
		c.Timestamp = time.Now()
	}
	if len(c.Payload) == 0 {
		c.Payload = json.RawMessage("{}")
	}
	var fields map[string]any
	if err := json.Unmarshal(c.Payload, &fields); err != nil {
		return event.Event{}, errors.New("the payload must be a JSON object")
	}
	s := event.SessionID(provider, d.cfg.MachineID, c.Session)
	if c.Key == "" {
		b, _ := json.Marshal(c)
		c.Key = string(b)
	}
	e := event.Event{
		EventID: event.ID(s, "custom:"+string(c.Type)+":"+c.Key), SchemaVersion: event.SchemaVersion, Type: c.Type,
		Timestamp: c.Timestamp.UTC(), Provider: provider, MachineID: d.cfg.MachineID, SessionID: &s,
		AgentID:  event.Ptr(event.AgentID(s, c.Agent)),
		External: event.External{Session: c.Session, Agent: c.Agent, ToolCall: c.ToolCall, Task: c.Task},
		Source:   event.SourceCustom, Basis: event.Reported, Severity: c.Severity, Summary: c.Summary, Payload: c.Payload,
	}
	if e.Severity == "" {
		e.Severity = event.Info
	}
	if c.Agent != "" && c.ParentAgent != c.Agent {
		e.ParentAgentID = event.Ptr(event.AgentID(s, c.ParentAgent))
	}
	if c.Task != "" {
		e.TaskID = event.Ptr(event.ProviderTaskID(s, c.Task))
	}
	if c.Type == event.ApprovalRequested || c.Type == event.ApprovalResolved {
		// Nobody holds a hook open for a custom agent.
		if c.Type == event.ApprovalRequested {
			fields["decidable"] = false
			delete(fields, "expires_at")
		}
		if _, ok := fields["approval_id"]; !ok {
			fields["approval_id"] = event.ID(s, "custom:approval:"+c.ToolCall)
		}
		e.SetPayload(fields)
	}
	return e, e.Validate(time.Now())
}

// drainInbox takes the messages that were written while the collector was away.
func (d *Daemon) drainInbox(ctx context.Context) {
	dir := ipc.InboxDir(d.state)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".tmp-") {
			if st, err := e.Info(); err == nil && time.Since(st.ModTime()) > time.Hour {
				os.Remove(filepath.Join(dir, name))
			}
			continue
		}
		if e.Type().IsRegular() && strings.HasSuffix(name, ".json") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		path := filepath.Join(dir, name)
		var m ipc.Message
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err == nil {
			m.WaitDecision = false
			_, err = d.accept(ctx, m)
			if err != nil && !errors.Is(err, errPermanent) {
				d.log.Error("cannot store a message of the inbox; it stays there", "error", err)
				return
			}
		}
		if err != nil {
			d.log.Warn("a message of the inbox was discarded", "file", name, "error", err)
		}
		os.Remove(path)
	}
}

func validID(id uuid.UUID) bool { return id != uuid.Nil }
