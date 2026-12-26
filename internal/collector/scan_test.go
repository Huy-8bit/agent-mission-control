package collector

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"missioncontrol/internal/collector/collectortest"
)

func TestScanDirectory(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
	for _, f := range []string{"README.md", "docs/a.md", "docs/deep/b.pdf", "docs/node_modules/x.md", "notes/n1.md", "notes/n2.md", "notes/n3.md", "src/main.go",
		".hidden/secret.md", "other/.git/HEAD", "other/readme.md", "../outside/c.md"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	srv := collectortest.New(t)
	d := testDaemon(t, srv, filepath.Join(base, "state"))
	d.runner.setRules(Execution{MaxConcurrent: 1, Enabled: true, AllowedRoots: []string{root}})
	ended := make(chan struct{})
	start(t, func(ctx context.Context) { defer close(ended); _ = d.Run(ctx) })

	for _, dir := range []string{outside, filepath.Join(root, "linked"), filepath.Join(root, "missing")} {
		if a := srv.WaitAck(t, srv.Scan(dir)); a.Accepted {
			t.Errorf("%s was scanned", dir)
		}
	}
	// A folder that is too large must not hide the ones after it.
	if err := os.Mkdir(filepath.Join(root, "archive"), 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range scanEntries {
		if err := os.WriteFile(filepath.Join(root, "archive", strconv.Itoa(i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := srv.WaitAck(t, srv.Scan(root))
	var got scan
	if err := json.Unmarshal(a.Scan, &got); err != nil || !a.Accepted {
		t.Fatalf("%+v: %v", a, err)
	}
	if !got.Truncated {
		t.Error("the scan must say that it stopped early")
	}
	want := []source{{"docs", "directory", 2, true}, {"README.md", "file", 1, true}, {"notes", "directory", 3, false}}
	if len(got.Sources) != len(want) {
		t.Fatalf("sources: %+v", got.Sources)
	}
	for i := range want {
		if got.Sources[i] != want[i] {
			t.Errorf("source %d: %+v, want %+v", i, got.Sources[i], want[i])
		}
	}
}
