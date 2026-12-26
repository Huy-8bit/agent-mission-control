package collector

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"missioncontrol/internal/gitinfo"
	"missioncontrol/internal/redact"
)

// sourceState says what an installation would bring now, compared with the program that
// runs. The basis is the time of the files: what is newer than the program is not in it.
type sourceState struct {
	ID          uuid.UUID  `json:"id"` // names, sizes and times of the files; a commit alone does not change it
	Commit      string     `json:"commit"`
	Subject     string     `json:"subject"`
	Uncommitted int        `json:"uncommitted"` // files that differ from the commit
	BuiltAt     time.Time  `json:"built_at"`    // the program that runs
	ChangedAt   *time.Time `json:"changed_at"`  // the last change after that, or null
	Changed     int        `json:"changed"`     // files that are newer than the program
	Files       []string   `json:"files"`       // the first of them
}

const (
	sourceFiles = 25
	sourceAge   = 5 * time.Second
)

// builtAt is read at the start, because the file can be replaced while this process runs.
var builtAt = func() time.Time {
	if self, err := os.Executable(); err == nil {
		if st, err := os.Stat(self); err == nil {
			return st.ModTime().UTC()
		}
	}
	return time.Time{}
}()

// installs tells whether a file of the source can change the installed programs.
func installs(p string) bool {
	top, _, _ := strings.Cut(p, "/")
	switch {
	case strings.HasPrefix(top, "."), slices.Contains([]string{"docs", "tests", "benchmarks", "backups", "scripts", "Makefile"}, top),
		strings.HasSuffix(p, ".md"), strings.HasSuffix(p, "_test.go"), strings.HasPrefix(p, "apps/web/src/test/"):
		return false
	}
	return true
}

// readSource returns nil when Git cannot list the files: then nothing is known.
func readSource(ctx context.Context, dir string, built time.Time) *sourceState {
	const most = 8 << 20
	out, err := gitinfo.Run(ctx, dir, most, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil || len(out) == most || built.IsZero() {
		return nil
	}
	names := strings.Split(strings.TrimRight(string(out), "\x00"), "\x00")
	slices.Sort(names)
	s := &sourceState{BuiltAt: built, Files: []string{}}
	sum := sha256.New()
	for _, name := range slices.Compact(names) {
		if name == "" || !installs(name) {
			continue
		}
		var at time.Time
		if st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(name))); err == nil {
			at = st.ModTime()
			fmt.Fprintf(sum, "%s\x00%d\x00%d\x00", name, st.Size(), at.UnixNano())
		} else { // deleted, but not committed: its folder has the time
			fmt.Fprintf(sum, "%s\x00gone\x00", name)
			at = folderTime(dir, name)
		}
		if !at.After(built) {
			continue
		}
		s.Changed++
		if at = at.UTC(); s.ChangedAt == nil || at.After(*s.ChangedAt) {
			s.ChangedAt = &at
		}
		if len(s.Files) < sourceFiles {
			s.Files = append(s.Files, name)
		}
	}
	s.ID, _ = uuid.FromBytes(sum.Sum(nil)[:16])
	if s.Commit = gitinfo.Head(ctx, dir); s.Commit != "" {
		if b, err := gitinfo.Run(ctx, dir, 4<<10, "log", "-1", "--no-show-signature", "--format=%s"); err == nil {
			s.Subject = redact.Cut(strings.TrimSpace(string(b)), 120)
		}
	}
	b, err := gitinfo.Run(ctx, dir, most, append(gitinfo.NoFilters(ctx, dir), "status", "--porcelain", "-z", "--untracked-files=all", "--no-renames")...)
	if err != nil {
		return nil
	}
	for _, l := range strings.Split(string(b), "\x00") {
		if len(l) > 3 && installs(l[3:]) {
			s.Uncommitted++
		}
	}
	return s
}

func folderTime(dir, name string) time.Time {
	for p := path.Dir(name); ; p = path.Dir(p) {
		st, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(p)))
		if err == nil {
			return st.ModTime()
		}
		if p == "." || !errors.Is(err, fs.ErrNotExist) {
			return time.Time{}
		}
	}
}

// source is the state of the source, a few seconds old at most.
func (d *Daemon) source(ctx context.Context, dir string, fresh bool) *sourceState {
	if dir == "" {
		return nil
	}
	d.sourceMu.Lock()
	defer d.sourceMu.Unlock()
	if fresh || time.Since(d.sourceAt) > sourceAge {
		limit := 5 * time.Second // a heartbeat must not wait for long
		if fresh {
			limit = 20 * time.Second // a person waits for the answer, for less than updateWait
		}
		ctx, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		d.sourceNow = readSource(ctx, dir, builtAt)
		d.sourceAt = time.Now()
	}
	return d.sourceNow
}
