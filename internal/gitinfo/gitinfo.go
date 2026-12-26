// Package gitinfo reads repository facts with read-only Git commands. The
// configuration of a repository is untrusted, so everything in it that can start a
// program is switched off.
package gitinfo

import (
	"bytes"
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"missioncontrol/internal/event"
)

const (
	cacheTime  = 30 * time.Second
	timeout    = 3 * time.Second
	maxEntries = 2000
)

type entry struct {
	repo    *event.Repository
	at      time.Time
	pending bool
	done    chan struct{}
}

// Cache answers repeated questions about the same directory. The zero value is ready.
type Cache struct {
	mu sync.Mutex
	m  map[string]*entry
}

// Get returns what is known about dir, or nil if it is not a directory. An answer
// older than 30 seconds is still returned and refreshed in the background, so that a
// hook never waits for Git twice.
func (c *Cache) Get(ctx context.Context, dir string) *event.Repository {
	if dir == "" || !filepath.IsAbs(dir) {
		return nil
	}
	dir = filepath.Clean(dir)
	c.mu.Lock()
	if c.m == nil || len(c.m) > maxEntries {
		c.m = map[string]*entry{}
	}
	e := c.m[dir]
	if e == nil {
		e = &entry{done: make(chan struct{}), pending: true}
		c.m[dir] = e
		c.mu.Unlock()
		c.fill(e, dir)
		close(e.done)
	} else {
		if !e.at.IsZero() && time.Since(e.at) > cacheTime && !e.pending {
			e.pending = true
			go c.fill(e, dir)
		}
		c.mu.Unlock()
	}
	select {
	case <-e.done:
	case <-ctx.Done():
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e.repo == nil {
		return nil
	}
	r := *e.repo
	return &r
}

func (c *Cache) fill(e *entry, dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r := Read(ctx, dir)
	c.mu.Lock()
	defer c.mu.Unlock()
	if r != nil || e.repo == nil {
		e.repo = r // keep the last answer if the directory is gone
	}
	e.at, e.pending = time.Now(), false
}

// Read returns the facts about dir without a cache.
func Read(ctx context.Context, dir string) *event.Repository {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil
	}
	plain := &event.Repository{Kind: "directory", Root: dir, Name: filepath.Base(dir)}
	out, err := Run(ctx, dir, 64<<10, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err != nil || len(lines) != 3 {
		return plain
	}
	r := &event.Repository{Kind: "git", Root: filepath.FromSlash(lines[0])}
	r.Name = filepath.Base(r.Root)
	gitDir, common := filepath.Clean(lines[1]), filepath.Clean(lines[2])
	if gitDir != common {
		r.IsWorktree = true
		if filepath.Base(common) == ".git" {
			r.MainWorktree = filepath.Dir(common)
			r.Name = filepath.Base(r.MainWorktree)
		}
	}
	if b, err := Run(ctx, dir, 4<<10, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		r.Branch = strings.TrimSpace(string(b))
	}
	r.Commit = Head(ctx, dir)
	if b, err := Run(ctx, dir, 16<<10, "config", "--get", "remote.origin.url"); err == nil {
		r.Remote = CleanRemote(strings.TrimSpace(string(b)))
	}
	return r
}

// Head returns the current commit, or "" if there is none.
func Head(ctx context.Context, dir string) string {
	b, err := Run(ctx, dir, 4<<10, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

var scpForm = regexp.MustCompile(`^(?:[^@/\s]+@)?([^:/\s]+):(.+)$`)

// CleanRemote removes user names, passwords and query strings from a remote URL.
func CleanRemote(s string) string {
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		u.User, u.RawQuery, u.Fragment = nil, "", ""
		return u.String()
	}
	if m := scpForm.FindStringSubmatch(s); m != nil && len(m[1]) > 1 {
		return m[1] + ":" + m[2]
	}
	return s
}

// Run starts one read-only Git command and returns at most limit bytes of its output.
func Run(ctx context.Context, dir string, limit int, args ...string) ([]byte, error) {
	base := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "diff.external=",
		"-c", "core.pager=cat", "-c", "protocol.allow=never", "-c", "submodule.recurse=false", "--no-pager"}
	cmd := exec.CommandContext(ctx, "git", append(base, args...)...)
	cmd.Dir = dir
	cmd.Env = cleanEnv()
	cmd.WaitDelay = time.Second
	w := &limited{n: limit}
	cmd.Stdout = w
	err := cmd.Run()
	return w.b.Bytes(), err
}

func cleanEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "LC_ALL=C")
}

// limited keeps the first n bytes and ignores the rest, so that Git never blocks.
type limited struct {
	b bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.b.Len(); room > 0 {
		l.b.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

var filterKey = regexp.MustCompile(`^(filter\.[^\n]+)\.(?:clean|smudge|process|required)$`)

// NoFilters returns options that switch off the content filters of a repository. Git
// would otherwise start them for "status" and "diff".
func NoFilters(ctx context.Context, dir string) []string {
	out, _ := Run(ctx, dir, 64<<10, "config", "--name-only", "-z", "--get-regexp", `^filter\.`)
	seen := map[string]bool{}
	var args []string
	for _, k := range strings.Split(string(out), "\x00") {
		m := filterKey.FindStringSubmatch(k)
		if m == nil || seen[m[1]] || strings.Contains(m[1], "=") {
			continue
		}
		seen[m[1]] = true
		args = append(args, "-c", m[1]+".clean=", "-c", m[1]+".smudge=", "-c", m[1]+".process=", "-c", m[1]+".required=false")
	}
	return args
}
