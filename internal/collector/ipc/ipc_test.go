package ipc

import "testing"

// A test that runs inside a managed run must not reach the collector of the person.
func TestSocketBelongsToItsState(t *testing.T) {
	real, other := t.TempDir(), t.TempDir()
	t.Setenv(EnvSocket, "/real.sock")
	t.Setenv(EnvStateDir, real)
	if p := socketPath(real + "/"); p != "/real.sock" {
		t.Errorf("the hook of a run goes to %s", p)
	}
	if p := socketPath(other); p == "/real.sock" {
		t.Error("another collector was asked for, but the real one answers")
	}
}
