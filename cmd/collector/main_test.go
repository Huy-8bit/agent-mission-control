package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"missioncontrol/internal/collector"
	"missioncontrol/providers/claudecode"
	"missioncontrol/providers/codex"
)

// A configuration from before a provider existed has no entry for it. That means on.
func TestOlderConfiguration(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "collector.json")
	t.Setenv("AMC_STATE_DIR", filepath.Join(base, "state"))
	t.Setenv("CODEX_HOME", filepath.Join(base, "none"))
	if err := initialize([]string{"--config", path, "--server", "http://localhost:7410", "--token", "x"}); err != nil {
		t.Fatal(err)
	}
	c, err := collector.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{claudecode.ID, codex.ID} {
		if string(c.Providers[id]) == "" {
			t.Errorf("a new configuration does not name %s", id)
		}
	}
	delete(c.Providers, codex.ID)
	if err := collector.SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	d, err := open(path, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := d.Status(t.Context()).Health.Power; p == nil || p.Reason != collector.PowerUnsupported {
		t.Errorf("power without a system: %+v", p)
	}
	d.Close()
}

func TestAllow(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	path, dir := filepath.Join(base, "collector.json"), filepath.Join(base, "project")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := collector.DefaultConfig()
	c.ServerURL = "http://localhost:7410"
	c.Power.Disabled = true
	if err := collector.SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	for _, bad := range [][]string{{}, {"/"}, {home}, {path}, {filepath.Join(base, "missing")}, {"--off", dir}} {
		if allow(append([]string{"--config", path}, bad...)) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
	if c, _ = collector.LoadConfig(path); c.Execution.Enabled {
		t.Error("a refused command switched execution on")
	}
	for range 2 {
		if err := allow([]string{"--config", path, dir}); err != nil {
			t.Fatal(err)
		}
	}
	if c, _ = collector.LoadConfig(path); !c.Execution.Enabled || !slices.Equal(c.Execution.AllowedRoots, []string{dir}) {
		t.Errorf("%+v", c.Execution)
	}
	if err := allow([]string{"--config", path, "--off"}); err != nil {
		t.Fatal(err)
	}
	if c, _ = collector.LoadConfig(path); c.Execution.Enabled {
		t.Error("still on")
	}
	if !c.Power.Disabled {
		t.Error("the choice about power actions was lost")
	}
}

// Neither a pipe nor a task can approve a plugin.
func TestPluginCommands(t *testing.T) {
	t.Setenv("AMC_STATE_DIR", t.TempDir())
	t.Setenv("AMC_EXECUTION_ID", "")
	if err := plugins(t.Context(), []string{"list"}); err != nil {
		t.Error(err)
	}
	in, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	old := os.Stdin
	defer func() { os.Stdin = old }()
	os.Stdin = in
	in.Close()
	for _, f := range []*os.File{in, r} {
		os.Stdin = f
		if err := plugins(t.Context(), []string{"approve", "hello"}); err == nil || !strings.Contains(err.Error(), "terminal") {
			t.Errorf("approved without a terminal: %v", err)
		}
	}
	t.Setenv("AMC_EXECUTION_ID", "x")
	for _, c := range []string{"approve", "remove"} {
		if err := plugins(t.Context(), []string{c, "hello"}); err == nil || !strings.Contains(err.Error(), "task") {
			t.Errorf("a task may %s: %v", c, err)
		}
	}
	for _, bad := range [][]string{nil, {"x"}, {"remove"}} {
		if plugins(t.Context(), bad) == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

// The answers of a test instead of the windows must not get into a normal program.
func TestWindowsAreReal(t *testing.T) {
	if noWindows != nil {
		t.Error("this build replaces the windows that ask the person")
	}
}
