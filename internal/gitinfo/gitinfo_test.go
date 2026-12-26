package gitinfo

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(cleanEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "shop")
	_ = os.MkdirAll(filepath.Join(repo, "sub"), 0o700)
	git(t, repo, "init", "-q", "-b", "main")
	git(t, repo, "remote", "add", "origin", "https://bob:hunter2@example.com/shop.git?x=1")
	if r := Read(ctx, repo); r == nil || r.Kind != "git" || r.Branch != "main" || r.Commit != "" {
		t.Errorf("empty repository: %+v", r)
	}
	_ = os.WriteFile(filepath.Join(repo, "a"), []byte("a"), 0o600)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "one")
	r := Read(ctx, filepath.Join(repo, "sub"))
	if r.Root != repo || r.Name != "shop" || r.Remote != "https://example.com/shop.git" || len(r.Commit) != 40 || r.IsWorktree {
		t.Errorf("%+v", r)
	}
	wt := filepath.Join(base, "wt")
	git(t, repo, "worktree", "add", "-q", "-b", "topic", wt)
	if r = Read(ctx, wt); !r.IsWorktree || r.MainWorktree != repo || r.Name != "shop" || r.Branch != "topic" || r.Root != wt {
		t.Errorf("worktree: %+v", r)
	}
	plain := filepath.Join(base, "plain")
	_ = os.Mkdir(plain, 0o700)
	var c Cache
	if r = c.Get(ctx, plain); r == nil || r.Kind != "directory" || r.Root != plain || r.Name != "plain" {
		t.Errorf("directory: %+v", r)
	}
	r.Name = "changed"
	if c.Get(ctx, plain).Name != "plain" {
		t.Error("the cache gives out its own value")
	}
	if c.Get(ctx, filepath.Join(base, "none")) != nil || c.Get(ctx, "relative") != nil {
		t.Error("a missing directory has facts")
	}
}

// A repository must not be able to start a program through its configuration.
func TestUntrustedConfig(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	repo := t.TempDir()
	mark := filepath.Join(repo, "..", "started-"+filepath.Base(repo))
	t.Cleanup(func() { os.Remove(mark) })
	git(t, repo, "init", "-q")
	_ = os.WriteFile(filepath.Join(repo, "a"), []byte("a\n"), 0o600)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "one")
	script := filepath.Join(repo, "x.sh")
	_ = os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+mark+"'\ncat\n"), 0o700)
	git(t, repo, "config", "core.fsmonitor", script)
	git(t, repo, "config", "diff.external", script)
	git(t, repo, "config", "diff.evil.textconv", script)
	git(t, repo, "config", "filter.evil.clean", script)
	git(t, repo, "config", "filter.evil.required", "true")
	_ = os.WriteFile(filepath.Join(repo, ".gitattributes"), []byte("a filter=evil diff=evil\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "a"), []byte("b\n"), 0o600)
	Read(ctx, repo)
	off := NoFilters(ctx, repo)
	if _, err := Run(ctx, repo, 1000, append(off, "status", "--porcelain")...); err != nil {
		t.Error(err)
	}
	out, err := Run(ctx, repo, 1000, append(off, "diff", "--no-ext-diff", "--no-textconv", "HEAD")...)
	if err != nil || !strings.Contains(string(out), "+b") {
		t.Errorf("%v %s", err, out)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the repository started a program")
	}
}

func TestCleanRemote(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://tok@github.com/a/b.git": "https://github.com/a/b.git",
		"ssh://git@host:22/a":            "ssh://host:22/a",
		"git@github.com:a/b.git":         "github.com:a/b.git",
		"/srv/git/a.git":                 "/srv/git/a.git",
		"":                               "",
	} {
		if got := CleanRemote(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
