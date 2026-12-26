package collector

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"missioncontrol/internal/event"
	"missioncontrol/internal/gitinfo"
	"missioncontrol/internal/redact"
)

const (
	gitTimeout       = 15 * time.Second
	maxUntracked     = 200 // files listed
	maxUntrackedSize = 32 << 10
)

// artifacts returns the outputs of a finished run: its final text and its diff.
func (r *runner) artifacts(x *run, res event.Execution) (out []event.Event) {
	add := func(a event.Artifact) {
		key := "artifact:" + x.spec.ExecutionID.String() + ":" + a.Kind
		e := r.newEvent(x, event.ArtifactCreated, key)
		a.ArtifactID = event.ID(x.session, key+":id")
		e.Summary = a.Title
		if a.Kind == "summary" {
			e.Basis = event.Reported
		}
		e.SetPayload(a)
		out = append(out, e)
	}
	if res.Result != "" {
		add(event.Artifact{Kind: "summary", Title: "Final result", Mime: "text/plain", Content: res.Result})
	}
	if x.base != "" {
		ctx, cancel := context.WithTimeout(context.Background(), gitTimeout)
		defer cancel()
		diff, truncated, err := workDiff(ctx, x.cwd, x.base)
		if err != nil {
			r.log.Warn("cannot read the changes of a run", "execution", x.spec.ExecutionID, "error", err)
		} else if diff != "" {
			title := "Changes in the working directory"
			if x.dirty {
				title += " (some were there before the run)"
			}
			add(event.Artifact{Kind: "diff", Title: title, Mime: "text/x-diff", Content: diff, Truncated: truncated})
		}
	}
	return out
}

// workDiff compares the working tree with base and adds untracked files.
func workDiff(ctx context.Context, dir, base string) (string, bool, error) {
	off := gitinfo.NoFilters(ctx, dir)
	limit := redact.MaxContent + 1
	diff, err := gitinfo.Run(ctx, dir, limit, append(off, "diff", "--no-ext-diff", "--no-textconv", "--no-color",
		"--ignore-submodules=all", "--find-renames", base, "--")...)
	if err != nil {
		return "", false, fmt.Errorf("git diff: %w", err)
	}
	out := bytes.NewBuffer(diff)
	top, err := gitinfo.Run(ctx, dir, 16<<10, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", false, err
	}
	root := strings.TrimSpace(string(top))
	list, err := gitinfo.Run(ctx, root, 256<<10, append(off, "ls-files", "--others", "--exclude-standard", "-z")...)
	if err != nil {
		return "", false, fmt.Errorf("git ls-files: %w", err)
	}
	truncated := false
	files := strings.Split(strings.TrimRight(string(list), "\x00"), "\x00")
	for i, f := range files {
		if f == "" {
			continue
		}
		if i >= maxUntracked || out.Len() >= limit {
			fmt.Fprintf(out, "# %d more untracked files\n", len(files)-i)
			truncated = true
			break
		}
		out.WriteString(newFileDiff(root, f))
	}
	s := strings.ToValidUTF8(out.String(), "\uFFFD")
	if len(s) > redact.MaxContent {
		s, truncated = redact.Cut(s, redact.MaxContent), true
	}
	return s, truncated, nil
}

// newFileDiff shows a small untracked text file as added, and only names any other.
func newFileDiff(root, name string) string {
	head := fmt.Sprintf("diff --git a/%s b/%s\nnew file\n", name, name)
	path := filepath.Join(root, filepath.FromSlash(name))
	st, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	if !st.Mode().IsRegular() {
		return head + "# not a regular file\n"
	}
	if st.Size() > maxUntrackedSize {
		return head + fmt.Sprintf("# content not shown: %d bytes\n", st.Size())
	}
	f, err := os.Open(path)
	if err != nil {
		return head + "# not readable\n"
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxUntrackedSize))
	if err != nil || bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
		return head + "# binary file\n"
	}
	if len(b) == 0 {
		return head
	}
	text := string(b)
	noEOL := !strings.HasSuffix(text, "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	var s strings.Builder
	fmt.Fprintf(&s, "%s--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", head, name, len(lines))
	for _, l := range lines {
		s.WriteString("+" + l + "\n")
	}
	if noEOL {
		s.WriteString("\\ No newline at end of file\n")
	}
	return s.String()
}
