// Package claudecode observes and runs Claude Code. It uses the documented hooks, the
// structured output of "claude -p", the documented session listing and, as an
// experimental source, the local session logs.
package claudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"missioncontrol/providers/contracts"
)

const ID = "claude-code"

// Config is providers.claude-code in collector.json. A nil pointer means the default.
type Config struct {
	Enabled       *bool  `json:"enabled,omitempty"`        // default true
	ClaudePath    string `json:"claude_path,omitempty"`    // default: search
	ConfigDir     string `json:"config_dir,omitempty"`     // default ~/.claude
	WatchLogs     *bool  `json:"watch_logs,omitempty"`     // default true
	BackfillHours *int   `json:"backfill_hours,omitempty"` // default 24
	PollListing   *bool  `json:"poll_listing,omitempty"`   // default true
	// KeepAPIKeyEnv leaves API key variables in the environment of managed runs. By
	// default they are removed, so that the subscription login is used.
	KeepAPIKeyEnv bool `json:"keep_api_key_env,omitempty"`
}

func (c Config) enabled() bool { return c.Enabled == nil || *c.Enabled }

// Adapter is safe for concurrent use.
type Adapter struct {
	cfg       Config
	configDir string
	home      string
	sessions  *tracker

	mu      sync.Mutex
	version map[string]string // by path and modification time
	live    []string
	liveAt  time.Time

	// Timing, shorter in tests.
	filePoll, dirPoll, listPoll time.Duration
}

// New reads the configuration. It returns nil if the provider is switched off.
func New(raw json.RawMessage) (*Adapter, error) {
	var c Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("providers.%s: %w", ID, err)
		}
	}
	if !c.enabled() {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	a := &Adapter{cfg: c, home: home, sessions: newTracker(), version: map[string]string{},
		filePoll: 1500 * time.Millisecond, dirPoll: 10 * time.Second, listPoll: 20 * time.Second}
	a.configDir = filepath.Join(home, ".claude")
	if c.ConfigDir != "" {
		a.configDir = c.ConfigDir
		if rest, ok := strings.CutPrefix(c.ConfigDir, "~/"); ok {
			a.configDir = filepath.Join(home, rest)
		}
		if !filepath.IsAbs(a.configDir) {
			return nil, fmt.Errorf("providers.%s: config_dir must be absolute", ID)
		}
	}
	return a, nil
}

func (a *Adapter) backfill() time.Duration {
	if a.cfg.BackfillHours != nil {
		return time.Duration(max(0, *a.cfg.BackfillHours)) * time.Hour
	}
	return 24 * time.Hour
}

// guardInfo is honest about a system where the provider has no sandbox.
func guardInfo() contracts.CapabilityInfo {
	if !guards {
		return contracts.CapabilityInfo{Level: contracts.Unsupported, Note: "Claude Code has no sandbox for commands on this system. Agents are only told to use the plugins"}
	}
	return contracts.CapabilityInfo{Level: contracts.Partial, Note: "Commands open no direct connection to another computer and do not reach the hosts of the plugins. This computer, containers and tool servers of the person are not covered. Linux needs bubblewrap and socat"}
}

func on(b *bool) bool { return b == nil || *b }

func (a *Adapter) Descriptor() contracts.Descriptor {
	c := func(l contracts.Level, note string) contracts.CapabilityInfo {
		return contracts.CapabilityInfo{Level: l, Note: note}
	}
	return contracts.Descriptor{
		ID: ID, Name: "Claude Code",
		Capabilities: map[contracts.Capability]contracts.CapabilityInfo{
			contracts.SessionDiscovery:    c(contracts.Full, "Runs started with -p are not in the session listing"),
			contracts.TaskDiscovery:       c(contracts.Partial, "Not every session uses the provider's task list"),
			contracts.AgentLifecycle:      c(contracts.Full, ""),
			contracts.SubagentObservation: c(contracts.Full, "The parent of a sub-agent is known only after the call that started it is reported"),
			contracts.ToolObservation:     c(contracts.Full, "A denied call has no end event in the hooks"),
			contracts.CommandObservation:  c(contracts.Partial, "The exit code is known only when a command fails"),
			contracts.FileObservation:     c(contracts.Partial, "Files changed by shell commands are seen only in the Git diff of a managed run"),
			contracts.UsageReporting:      c(contracts.Experimental, "From the session log, whose format is internal to the provider"),
			contracts.CostReporting:       c(contracts.Partial, "An estimate of the client, for managed runs only; not a bill"),
			contracts.TaskExecution:       c(contracts.Full, ""),
			contracts.SessionCancel:       c(contracts.Partial, "Managed runs only"),
			contracts.SessionResume:       c(contracts.Partial, "Only when the session is not running"),
			contracts.SessionPause:        c(contracts.Unsupported, "The provider has no way to pause"),
			contracts.ApprovalObservation: c(contracts.Full, ""),
			contracts.ApprovalHandling:    c(contracts.Partial, "Managed runs only"),
			contracts.HistoryImport:       c(contracts.Experimental, "From the session log, whose format is internal to the provider"),
			contracts.LiveMessages:        c(contracts.Partial, "Managed runs only. The agent gets the message at its next step"),
			contracts.SubagentMessages:    c(contracts.Unsupported, "Only the main agent takes messages. It is asked to pass them on"),
			contracts.ImageInput:          c(contracts.Full, "PNG, JPEG, GIF and WebP up to 3.7 MB. A larger image is given as a file"),
			contracts.DocumentInput:       c(contracts.Full, "PDF. All files of one message together up to 20 MB; more are given as files"),
			contracts.FileInput:           c(contracts.Full, "A private copy on the machine. The assistant gets the text instead"),
			contracts.TranscriptAccess:    c(contracts.Partial, "From the hooks and the session log. Hidden reasoning is never shown"),
			contracts.ArtifactAccess:      c(contracts.Partial, "The final answer and the Git diff of managed runs, and what agents report"),
			contracts.ToolServers:         c(contracts.Partial, "The person's own servers in a normal run. The assistant has only those of Mission Control"),
			contracts.PlanUsageReporting:  c(contracts.Experimental, "From the /usage command of the provider. The format of its report may change"),
			contracts.Worktrees:           c(contracts.Full, ""),
			contracts.AgentDefinitions:    c(contracts.Full, ""),
			contracts.RunCallbacks:        c(contracts.Full, ""),
			contracts.LivePermissionMode:  c(contracts.Partial, "Managed runs only; sub-agents follow too. A request that waits is taken back, and the agent tries the action again under the new mode"),
			contracts.RunTools:            c(contracts.Full, "Tools that are not allowed beforehand follow the permission mode"),
			contracts.NetworkGuards:       guardInfo(),
		},
		ExecutionModes: []contracts.ExecutionMode{
			{ID: "manual", Name: "Ask", Description: "Each action that needs permission waits for your decision in Mission Control"},
			{ID: "acceptEdits", Name: "Accept edits", Description: "File edits in the working directory are accepted; other actions wait for your decision"},
			{ID: "plan", Name: "Plan only", Description: "The agent reads and plans, and does not change files"},
			{ID: "dontAsk", Name: "Do not ask", Description: "Actions that are not already allowed are refused"},
			{ID: "auto", Name: "Automatic", Description: "The provider's own checks decide which actions may run"},
		},
		Models: []contracts.Model{{ID: "opus", Name: "Opus", Tier: "strong"}, {ID: "sonnet", Name: "Sonnet", Tier: "balanced"},
			{ID: "haiku", Name: "Haiku", Tier: "fast"}, {ID: "fable", Name: "Fable"}},
		Efforts: []string{"low", "medium", "high", "xhigh", "max"},
	}
}

// Status looks for the binary each time, because an update moves it.
func (a *Adapter) Status(ctx context.Context) contracts.Status {
	path, err := a.find()
	if err != nil {
		return contracts.Status{Detail: err.Error()}
	}
	return contracts.Status{Installed: true, Version: a.versionOf(ctx, path), Detail: path}
}

func (a *Adapter) versionOf(ctx context.Context, path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := path + "@" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
	a.mu.Lock()
	v, ok := a.version[key]
	a.mu.Unlock()
	if ok {
		return v
	}
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = a.environ()
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	v, _, _ = strings.Cut(strings.TrimSpace(string(out)), " ")
	if len(v) > 40 {
		v = ""
	}
	a.mu.Lock()
	a.version = map[string]string{key: v}
	a.mu.Unlock()
	return v
}

func isProgram(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0)
}

// find returns the claude binary. A configured path is the only candidate.
func (a *Adapter) find() (string, error) {
	if p := a.cfg.ClaudePath; p != "" {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			p = filepath.Join(a.home, rest)
		}
		if !filepath.IsAbs(p) || !isProgram(p) {
			return "", fmt.Errorf("claude_path %q is not a program", a.cfg.ClaudePath)
		}
		return p, nil
	}
	if p, err := exec.LookPath("claude"); err == nil {
		return filepath.Abs(p)
	}
	for _, p := range []string{filepath.Join(a.home, ".local", "bin", "claude"), "/opt/homebrew/bin/claude", "/usr/local/bin/claude"} {
		if isProgram(p) {
			return p, nil
		}
	}
	if runtime.GOOS == "darwin" {
		all, _ := filepath.Glob(filepath.Join(a.home, "Library", "Application Support", "Claude", "claude-code", "*", "*", "claude.app", "Contents", "MacOS", "claude"))
		if p := newest(all); p != "" {
			return p, nil
		}
	}
	return "", fmt.Errorf("the claude program was not found; set claude_path in the collector configuration")
}

var versionPart = regexp.MustCompile(`^\d+(?:\.\d+)+`)

// newest picks the path with the highest version number among its directories.
func newest(paths []string) (best string) {
	var top []int
	for _, p := range paths {
		if !isProgram(p) {
			continue
		}
		var v []int
		for _, part := range strings.Split(filepath.ToSlash(p), "/") {
			if m := versionPart.FindString(part); m != "" {
				v = nil
				for _, n := range strings.Split(m, ".") {
					i, _ := strconv.Atoi(n)
					v = append(v, i)
				}
			}
		}
		if best == "" || slices.Compare(v, top) > 0 {
			best, top = p, v
		}
	}
	return best
}

// environ is the environment for the provider's own processes. Variables of a session
// that started the collector must not leak into other sessions.
func (a *Adapter) environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if up == "CLAUDE_CONFIG_DIR" {
			if a.cfg.ConfigDir == "" {
				env = append(env, kv)
			}
			continue
		}
		if a.cfg.KeepAPIKeyEnv && (up == "ANTHROPIC_API_KEY" || up == "ANTHROPIC_AUTH_TOKEN" || up == "ANTHROPIC_BASE_URL") {
			env = append(env, kv)
			continue
		}
		if strings.HasPrefix(up, "CLAUDE") || strings.HasPrefix(up, "ANTHROPIC") {
			continue
		}
		env = append(env, kv)
	}
	if a.cfg.ConfigDir != "" {
		env = append(env, "CLAUDE_CONFIG_DIR="+a.configDir)
	}
	return env
}
