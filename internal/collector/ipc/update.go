package ipc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
)

// EnvHome names the folder of the source, for a program that does not lie in its bin folder.
const EnvHome = "AMC_HOME"

// AppHome finds the folder of the source of Mission Control, which holds compose.yaml. The
// installed programs are in its bin folder. It is empty when there is none.
func AppHome() string {
	d := os.Getenv(EnvHome)
	if d == "" {
		self, err := os.Executable()
		if err != nil {
			return ""
		}
		if self, err = filepath.EvalSymlinks(self); err != nil {
			return ""
		}
		d = filepath.Dir(filepath.Dir(self))
	}
	for _, f := range []string{"compose.yaml", filepath.Join("scripts", "setup.sh")} {
		if st, err := os.Stat(filepath.Join(d, f)); err != nil || !st.Mode().IsRegular() {
			return ""
		}
	}
	return d
}

// The states of an update of the app.
const (
	UpdateRunning = "running"
	UpdateDone    = "done"
	UpdateFailed  = "failed"
)

// The version of the app that runs after an update. Empty means that it is not known.
const (
	RunsOld = "old"
	RunsNew = "new"
)

// Update is the last update of the app on this machine. It is a file, because the
// programs that write and read it are replaced on the way.
type Update struct {
	ID        uuid.UUID  `json:"id"`
	State     string     `json:"state"`
	Step      string     `json:"step"`
	Error     string     `json:"error"`
	Runs      string     `json:"runs,omitempty"` // set at the end
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at"`
	// SeenAt moves while the updater works. A stale one means that it died.
	SeenAt time.Time `json:"seen_at"`
}

const updateSilence = 2 * time.Minute

func updatePath(state string) string { return filepath.Join(state, "update.json") }

// ReadUpdate returns nil when there was none. An updater that went silent has failed.
func ReadUpdate(state string) *Update {
	b, err := os.ReadFile(updatePath(state))
	if err != nil {
		return nil
	}
	var u Update
	if json.Unmarshal(b, &u) != nil {
		return nil
	}
	if u.State == UpdateRunning && time.Since(u.SeenAt) > updateSilence {
		end := u.SeenAt
		u.State, u.EndedAt, u.Error = UpdateFailed, &end, "The update stopped unexpectedly at this step: "+u.Step
		if u.Step != "replace" && u.Step != "collector" {
			u.Runs = RunsOld // nothing was touched before these steps
		}
	}
	return &u
}

func WriteUpdate(state string, u Update) error {
	u.SeenAt = time.Now().UTC()
	b, err := json.Marshal(u)
	if err != nil {
		return err
	}
	return WriteFileAtomic(updatePath(state), b, 0o600)
}
