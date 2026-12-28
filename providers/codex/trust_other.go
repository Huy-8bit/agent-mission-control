//go:build !darwin

package codex

import "path/filepath"

// diskPath gives the path as the disk has it. On Windows, EvalSymlinks corrects the letters.
func diskPath(dir string) (string, error) { return filepath.EvalSymlinks(dir) }
