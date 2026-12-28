//go:build amc_e2e

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"missioncontrol/internal/collector"
)

// A test must never open a window on the screen of the person who runs it. The folder
// E2E_WINDOW gets the question, and its file "answer" is the button. Without it: no.
func init() {
	noWindows = func(o *collector.Options) {
		dir := os.Getenv("E2E_WINDOW")
		o.ConfirmPlugin = func(_ context.Context, text, _ string) (bool, error) {
			if dir == "" {
				return false, nil
			}
			if err := os.WriteFile(filepath.Join(dir, "question"), []byte(text), 0o600); err != nil {
				return false, err
			}
			b, _ := os.ReadFile(filepath.Join(dir, "answer"))
			return strings.TrimSpace(string(b)) == "yes", nil
		}
		o.ChooseFolder = func(context.Context, string, string) (string, error) { return "", context.Canceled }
	}
}
