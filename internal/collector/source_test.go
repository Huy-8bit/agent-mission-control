package collector

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/collector/collectortest"
	"missioncontrol/internal/collector/ipc"
)

// sourceRepo has two committed files that are older than the build.
func sourceRepo(t *testing.T, built time.Time) (dir string, write func(name string, at time.Time)) {
	t.Helper()
	dir = t.TempDir()
	write = func(name string, at time.Time) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, []byte(name), 0o600), os.Chtimes(p, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("cmd/a.go", built.Add(-time.Hour))
	write("internal/b.go", built.Add(-time.Hour))
	write("compose.yaml", built.Add(-time.Hour))
	write("scripts/setup.sh", built.Add(-time.Hour))
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "First version")
	for _, d := range []string{"cmd", "internal", "."} {
		_ = os.Chtimes(filepath.Join(dir, d), built.Add(-time.Hour), built.Add(-time.Hour))
	}
	return dir, write
}

func TestReadSource(t *testing.T) {
	t.Parallel()
	built := time.Now().Add(-time.Hour).UTC()
	dir, write := sourceRepo(t, built)
	old := readSource(t.Context(), dir, built)
	if old == nil || old.Changed != 0 || old.ChangedAt != nil || old.Uncommitted != 0 || len(old.Commit) != 40 || old.Subject != "First version" {
		t.Fatalf("nothing new: %+v", old)
	}
	// These are not part of the installed programs.
	write("docs/x.md", time.Now())
	write("internal/b_test.go", time.Now())
	if s := readSource(t.Context(), dir, built); s.ID != old.ID || s.Changed != 0 || s.Uncommitted != 0 {
		t.Errorf("documents and tests count: %+v", s)
	}
	write("internal/new.go", built.Add(10*time.Minute)) // not known to Git yet
	if err := os.Remove(filepath.Join(dir, "cmd/a.go")); err != nil {
		t.Fatal(err)
	}
	s := readSource(t.Context(), dir, built)
	if s.ID == old.ID || s.Changed != 2 || s.Uncommitted != 2 || s.ChangedAt == nil || !slices.Equal(s.Files, []string{"cmd/a.go", "internal/new.go"}) {
		t.Errorf("new code: %+v", s)
	}
	if s := readSource(t.Context(), t.TempDir(), built); s != nil {
		t.Errorf("without Git nothing is known: %+v", s)
	}
}

func TestUpdateRefusesOtherSource(t *testing.T) {
	dir, _ := sourceRepo(t, time.Now())
	t.Setenv(ipc.EnvHome, dir)
	d := testDaemon(t, collectortest.New(t), t.TempDir())
	defer d.Close()
	d.cfg.AMCPath = filepath.Join(dir, "missing") // nothing can start, whatever happens
	other := uuid.New()
	if err := d.startUpdate(context.Background(), command{ID: uuid.New(), Source: &other}); !errors.Is(err, errSourceChanged) {
		t.Errorf("another source: %v", err)
	}
	now := d.source(t.Context(), dir, true)
	if err := d.startUpdate(context.Background(), command{ID: uuid.New(), Source: &now.ID}); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the same source: %v", err)
	}
	if ipc.ReadUpdate(d.state) != nil {
		t.Error("an update was started")
	}
}
