package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"missioncontrol/internal/collector"
)

func TestAllow(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	path, dir := filepath.Join(base, "collector.json"), filepath.Join(base, "project")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	c := collector.DefaultConfig()
	c.ServerURL = "http://localhost:7410"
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
}
