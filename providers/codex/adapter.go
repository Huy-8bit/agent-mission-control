// Package codex observes and runs OpenAI Codex. Managed runs use the structured output of
// "codex exec"; other sessions come from the local session logs, an experimental source.
package codex

import (
	"context"
	"encoding/json"
	"errors"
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

	"missioncontrol/providers/codex/internal/limits"
	"missioncontrol/providers/codex/internal/rollout"
	"missioncontrol/providers/contracts"
)

const ID = rollout.ID

// loginFor is how long an answer of "codex login status" is used again.
const loginFor = 2 * time.Minute

// Config is providers.codex in collector.json. A nil pointer means the default.
type Config struct {
	Enabled       *bool  `json:"enabled,omitempty"`        // default true
	CodexPath     string `json:"codex_path,omitempty"`     // default: search
	ConfigDir     string `json:"config_dir,omitempty"`     // default $CODEX_HOME or ~/.codex
	WatchLogs     *bool  `json:"watch_logs,omitempty"`     // default true
	BackfillHours *int   `json:"backfill_hours,omitempty"` // default 24
	// KeepAPIKeyEnv leaves API key variables in the environment of managed runs. By
	// default they are removed, so that the login of Codex itself is used.
	KeepAPIKeyEnv bool `json:"keep_api_key_env,omitempty"`
}

// Adapter is safe for concurrent use.
type Adapter struct {
	cfg       Config
	configDir string
	home      string
	threads   *threads
	logs      rollout.Source
	managed   []policyFile

	mu      sync.Mutex
	version map[string]string // by path and modification time
	options map[string]bool   // the same; whether "codex exec" has options for the effort and the reviewer
	login   *bool
	loginOf string // the program that was asked
	loginAt time.Time
}

// New reads the configuration. stateDir is a private directory of the collector; without
// one, the adapter knows its sessions only until it ends. New returns nil if the provider
// is switched off.
func New(raw json.RawMessage, stateDir string) (*Adapter, error) {
	var c Config
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, fmt.Errorf("providers.%s: %w", ID, err)
		}
	}
	if c.Enabled != nil && !*c.Enabled {
		return nil, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	a := &Adapter{cfg: c, home: home, version: map[string]string{}, managed: policyFiles()}
	a.configDir = first(a.expand(c.ConfigDir), os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
	if !filepath.IsAbs(a.configDir) {
		return nil, fmt.Errorf("providers.%s: config_dir must be absolute", ID)
	}
	path := ""
	if stateDir != "" {
		path = filepath.Join(stateDir, "codex-threads.json")
	}
	if a.threads, err = openThreads(path); err != nil {
		return nil, fmt.Errorf("providers.%s: %w", ID, err)
	}
	backfill := 24 * time.Hour
	if c.BackfillHours != nil {
		backfill = time.Duration(max(0, *c.BackfillHours)) * time.Hour
	}
	a.logs = rollout.Source{Dir: a.configDir, Backfill: backfill, Resolve: a.threads.resolve}
	return a, nil
}

func (a *Adapter) expand(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(a.home, rest)
	}
	return p
}

func first(v ...string) string {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// Status looks for the program each time, because an update moves it.
func (a *Adapter) Status(ctx context.Context) contracts.Status {
	path, err := a.find()
	if err != nil {
		return contracts.Status{Detail: err.Error()}
	}
	return contracts.Status{Installed: true, Version: a.versionOf(ctx, path), LoggedIn: a.loggedIn(ctx, path), Detail: path}
}

func (a *Adapter) ask(ctx context.Context, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = a.environ()
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput() // the login status goes to stderr
	return strings.TrimSpace(string(out)), err
}

var versionLine = regexp.MustCompile(`(?m)^codex(?:-cli)? (\S{1,40})$`)

// programKey changes when an update replaces the program.
func programKey(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return path + "@" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

// hasOptions asks the program itself, because a wrong option ends a run.
func (a *Adapter) hasOptions(ctx context.Context, path string) bool {
	key := programKey(path)
	a.mu.Lock()
	v, ok := a.options[key]
	a.mu.Unlock()
	if ok {
		return v
	}
	out, err := a.ask(ctx, path, "exec", "--help")
	if err != nil {
		return false
	}
	v = strings.Contains(out, "--effort <") && strings.Contains(out, "--approvals-reviewer <")
	a.mu.Lock()
	a.options = map[string]bool{key: v}
	a.mu.Unlock()
	return v
}

func (a *Adapter) versionOf(ctx context.Context, path string) string {
	key := programKey(path)
	if key == "" {
		return ""
	}
	a.mu.Lock()
	v, ok := a.version[key]
	a.mu.Unlock()
	if ok {
		return v
	}
	out, err := a.ask(ctx, path, "--version")
	m := versionLine.FindStringSubmatch(out)
	if err != nil || m == nil {
		return ""
	}
	a.mu.Lock()
	a.version = map[string]string{key: m[1]}
	a.mu.Unlock()
	return m[1]
}

// loggedIn asks Codex itself. nil means not known. The credentials are never read here.
func (a *Adapter) loggedIn(ctx context.Context, path string) *bool {
	a.mu.Lock()
	v, fresh := a.login, a.loginOf == path && time.Since(a.loginAt) < loginFor
	a.mu.Unlock()
	if fresh {
		return v
	}
	out, _ := a.ask(ctx, path, "login", "status")
	v = nil
	for _, l := range strings.Split(out, "\n") {
		if in := strings.HasPrefix(l, "Logged in"); in || strings.HasPrefix(l, "Not logged in") {
			v = &in
		}
	}
	if v != nil && !*v && a.cfg.KeepAPIKeyEnv {
		v = nil // a key in the environment may serve instead
	}
	if ctx.Err() != nil {
		return v
	}
	a.mu.Lock()
	a.login, a.loginOf, a.loginAt = v, path, time.Now()
	a.mu.Unlock()
	return v
}

func isProgram(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0)
}

// find returns the codex program. A configured path is the only candidate.
func (a *Adapter) find() (string, error) {
	if a.cfg.CodexPath != "" {
		p := a.expand(a.cfg.CodexPath)
		if !filepath.IsAbs(p) || !isProgram(p) {
			return "", fmt.Errorf("codex_path %q is not a program", a.cfg.CodexPath)
		}
		return p, nil
	}
	if p, err := exec.LookPath("codex"); err == nil {
		return filepath.Abs(p)
	}
	name := "codex"
	if runtime.GOOS == "windows" {
		name = "codex.exe"
	}
	for _, p := range []string{filepath.Join(a.home, ".local", "bin", name), "/opt/homebrew/bin/codex", "/usr/local/bin/codex",
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"} {
		if isProgram(p) {
			return p, nil
		}
	}
	all, _ := filepath.Glob(filepath.Join(a.home, ".vscode", "extensions", "openai.chatgpt-*", "bin", "*", name))
	if p := newest(all); p != "" {
		return p, nil
	}
	return "", errors.New("the codex program was not found; set codex_path in the collector configuration")
}

var extensionVersion = regexp.MustCompile(`openai\.chatgpt-(\d+(?:\.\d+)*)`)

// newest picks the program of the extension with the highest version.
func newest(paths []string) (best string) {
	var top []int
	for _, p := range paths {
		if !isProgram(p) {
			continue
		}
		var v []int
		if m := extensionVersion.FindStringSubmatch(p); m != nil {
			for _, n := range strings.Split(m[1], ".") {
				i, _ := strconv.Atoi(n)
				v = append(v, i)
			}
		}
		if best == "" || slices.Compare(v, top) > 0 {
			best, top = p, v
		}
	}
	return best
}

// keptEnv are variables that belong to the installation, not to one session.
var keptEnv = []string{"CODEX_SQLITE_HOME", "CODEX_CA_CERTIFICATE"}

// keyEnv are the variables with which a person uses an API key instead of the login.
var keyEnv = []string{"OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL", "OPENAI_ORGANIZATION", "OPENAI_PROJECT"}

// environ is the environment for the provider's own processes. Variables of a session
// that started the collector must not leak into other sessions.
func (a *Adapter) environ() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		up := strings.ToUpper(name)
		if (strings.HasPrefix(up, "CODEX_") || strings.HasPrefix(up, "OPENAI_")) && !slices.Contains(keptEnv, up) &&
			!(a.cfg.KeepAPIKeyEnv && slices.Contains(keyEnv, up)) {
			continue
		}
		env = append(env, kv)
	}
	if a.configDir != filepath.Join(a.home, ".codex") {
		env = append(env, "CODEX_HOME="+a.configDir)
	}
	return env
}

// Watch reports sessions from the session logs until ctx ends.
func (a *Adapter) Watch(ctx context.Context, env contracts.Env, state contracts.StateStore, emit contracts.Emit) error {
	if a.cfg.WatchLogs != nil && !*a.cfg.WatchLogs {
		<-ctx.Done()
		return nil
	}
	return a.logs.Watch(ctx, env, state, emit)
}

// Import reads old session logs once.
func (a *Adapter) Import(ctx context.Context, env contracts.Env, since time.Time, emit contracts.Emit) error {
	return a.logs.Import(ctx, env, since, emit)
}

// PlanUsage asks Codex itself. The login stays inside that program.
func (a *Adapter) PlanUsage(ctx context.Context) ([]contracts.PlanLimit, string) {
	path, err := a.find()
	if err != nil {
		return nil, contracts.PlanNotInstalled
	}
	return limits.Read(ctx, path, a.environ())
}
