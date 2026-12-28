// Package ipc is the local link between the "amc" command and the collector: a
// Unix socket, and an inbox directory for when the collector does not run.
package ipc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/event"
	"missioncontrol/providers/contracts"
)

const (
	// Environment variables shared by the collector, managed runs and hooks.
	EnvStateDir        = "AMC_STATE_DIR"
	EnvConfig          = "AMC_CONFIG"
	EnvSocket          = "AMC_SOCKET"
	EnvExecutionID     = "AMC_EXECUTION_ID"
	EnvTaskID          = "AMC_TASK_ID"
	EnvApprovals       = "AMC_APPROVALS"
	EnvApprovalTimeout = "AMC_APPROVAL_TIMEOUT_SEC"

	// MaxHookBody is the largest accepted hook input.
	MaxHookBody = 4 << 20
	// MaxMessage is the largest message on the socket: a hook body in base64 and its envelope.
	MaxMessage = 8 << 20

	maxInboxFiles = 20000
	maxSocketPath = 100
)

// Message is what the command sends to the collector.
type Message struct {
	Provider string               `json:"provider"`
	Hook     *contracts.HookInput `json:"hook,omitempty"`
	// WaitDecision asks for an approval decision. It is never set on an inbox file.
	WaitDecision bool          `json:"wait_decision,omitempty"`
	Custom       []CustomEvent `json:"custom,omitempty"`
}

// CustomEvent is an event of a custom agent. IDs are the agent's own; the collector
// derives the internal ones.
type CustomEvent struct {
	Type        event.Type      `json:"type"`
	Session     string          `json:"session"`
	Agent       string          `json:"agent,omitempty"`
	ParentAgent string          `json:"parent_agent,omitempty"`
	ToolCall    string          `json:"tool_call,omitempty"`
	Task        string          `json:"task,omitempty"`
	Key         string          `json:"key,omitempty"` // natural key: the same key is the same event
	Severity    event.Severity  `json:"severity,omitempty"`
	Summary     string          `json:"summary,omitempty"`
	Timestamp   time.Time       `json:"timestamp,omitzero"`
	Payload     json.RawMessage `json:"payload,omitempty"`
}

// Reply is the answer of the collector.
type Reply struct {
	// Output is what the hook process must print.
	Output []byte `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

// BaseDir is the directory of the configuration file.
func BaseDir() (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "agent-mission-control"), nil
}

// StateDir returns the state directory: the environment variable or the default.
func StateDir() (string, error) {
	if d := os.Getenv(EnvStateDir); d != "" {
		return filepath.Abs(d)
	}
	b, err := BaseDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(b, "state"), nil
}

func InboxDir(state string) string { return filepath.Join(state, "inbox") }

// ChooseSocketPath returns the path the collector should listen on. A Unix socket
// path has a limit of about 104 bytes, so a long state directory needs another place.
func ChooseSocketPath(state string) (path string, private bool) {
	p := filepath.Join(state, "collector.sock")
	if len(p) <= maxSocketPath {
		return p, false
	}
	sum := sha256.Sum256([]byte(state))
	return filepath.Join(os.TempDir(), "amc-"+hex.EncodeToString(sum[:6]), "collector.sock"), true
}

// PublishSocketPath tells clients where the socket is. Their TMPDIR may differ.
func PublishSocketPath(state, path string) error {
	return WriteFileAtomic(filepath.Join(state, "socket"), []byte(path), 0o600)
}

func socketPath(state string) string {
	// The variable belongs to the state directory next to it. A program in a managed run
	// that names another directory, such as a test of this project, means another collector.
	if p := os.Getenv(EnvSocket); p != "" && (os.Getenv(EnvStateDir) == "" || filepath.Clean(os.Getenv(EnvStateDir)) == filepath.Clean(state)) {
		return p
	}
	if b, err := os.ReadFile(filepath.Join(state, "socket")); err == nil && len(b) > 0 {
		return strings.TrimSpace(string(b))
	}
	p, _ := ChooseSocketPath(state)
	return p
}

// Client returns an HTTP client that talks to the collector of a state directory.
func Client(state string) *http.Client {
	sock := socketPath(state)
	return &http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sock)
		},
	}}
}

// Call sends one request to the collector and decodes the answer into out.
func Call(ctx context.Context, state, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://collector"+path, body)
	if err != nil {
		return err
	}
	resp, err := Client(state).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxMessage))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		var r Reply
		_ = json.Unmarshal(b, &r)
		if r.Error == "" {
			r.Error = resp.Status
		}
		return errors.New(r.Error)
	}
	if out == nil || len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, out)
}

// Stop is the body of a request to stop. Without Force a collector with runs refuses.
type Stop struct {
	Force bool `json:"force"`
}

// Picture asks the collector to offer a picture to the person in their chat.
type Picture struct {
	Path        string     `json:"path"`
	Caption     string     `json:"caption"`
	ExecutionID *uuid.UUID `json:"execution_id,omitempty"` // of the run that asks
}

// PluginRun asks for the start of a plugin in a run. The answer is a plugin.Launch.
type PluginRun struct {
	ExecutionID uuid.UUID `json:"execution_id"`
	PluginID    uuid.UUID `json:"plugin_id"`
	PID         int       `json:"pid"` // of the process that becomes the tool server
}

// KnowledgeCall is one call of a knowledge tool from a run. The answer is a KnowledgeReply.
type KnowledgeCall struct {
	ExecutionID uuid.UUID       `json:"execution_id"`
	Tool        string          `json:"tool"`
	Arguments   json.RawMessage `json:"arguments,omitempty"`
}

type KnowledgeReply struct {
	Result json.RawMessage `json:"result"`
}

// Send delivers a message over the socket.
func Send(ctx context.Context, state string, m Message) (Reply, error) {
	var r Reply
	err := Call(ctx, state, http.MethodPost, "/v1/message", m, &r)
	return r, err
}

// WriteInbox stores a message for a collector that does not answer. It does nothing
// if the collector was never set up here.
func WriteInbox(state string, m Message) error {
	if _, err := os.Stat(state); err != nil {
		return err
	}
	dir := InboxDir(state)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if d, err := os.Open(dir); err == nil {
		names, _ := d.Readdirnames(maxInboxFiles)
		d.Close()
		if len(names) >= maxInboxFiles {
			return errors.New("inbox is full")
		}
	}
	m.WaitDecision = false
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%020d-%s.json", time.Now().UnixNano(), uuid.NewString()[:8])
	return WriteFileAtomic(filepath.Join(dir, name), b, 0o600)
}

// WriteFileAtomic writes a file so that a reader sees the old or the new content.
func WriteFileAtomic(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
