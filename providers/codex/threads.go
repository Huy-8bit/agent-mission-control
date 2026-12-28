package codex

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"missioncontrol/internal/collector/ipc"
)

// threads keeps which Codex thread belongs to which session. Mission Control chooses the
// ID of a session, but Codex chooses the ID of its thread and has no option for it. The
// list is a file in the state directory, because sessions are continued after a restart.
type threads struct {
	path string // empty: only in memory

	mu       sync.RWMutex
	sessions map[string]threadRecord // by session ID of Mission Control
	owner    map[string]string       // session ID by thread
}

type threadRecord struct {
	Thread string `json:"thread"`
	// Instructions is a hash of the instructions that the thread got last.
	Instructions string `json:"instructions,omitempty"`
	// Usage is the total of the thread after its last managed run.
	Usage *tokens `json:"usage,omitempty"`
}

var errDamaged = errors.New("the list of Codex threads is damaged")

func readThreads(path string) (map[string]threadRecord, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Sessions map[string]threadRecord `json:"sessions"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: %v", errDamaged, err)
	}
	return f.Sessions, nil
}

func openThreads(path string) (*threads, error) {
	t := &threads{path: path, sessions: map[string]threadRecord{}, owner: map[string]string{}}
	if path == "" {
		return t, nil
	}
	m, err := readThreads(path)
	if errors.Is(err, errDamaged) { // keep it for a person, and go on without it
		slog.Warn("managed Codex sessions from before cannot be continued", "error", err, "file", path+".damaged")
		err = os.Rename(path, path+".damaged")
	}
	if err != nil {
		return nil, err
	}
	t.merge(m)
	return t, nil
}

func (t *threads) merge(m map[string]threadRecord) {
	for s, r := range m {
		if _, ok := t.sessions[s]; !ok && r.Thread != "" {
			t.sessions[s], t.owner[r.Thread] = r, s
		}
	}
}

func (t *threads) get(session string) (threadRecord, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	r, ok := t.sessions[session]
	return r, ok
}

// resolve gives the session under which a thread is reported. It looks only into memory.
func (t *threads) resolve(thread string) (session string, managed bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if s, ok := t.owner[thread]; ok {
		return s, true
	}
	return thread, false
}

// put changes the record of a session. The memory has the change also if the file fails.
func (t *threads) put(session string, change func(*threadRecord)) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.sessions[session]
	if t.owner[r.Thread] == session {
		delete(t.owner, r.Thread)
	}
	change(&r)
	t.sessions[session], t.owner[r.Thread] = r, session
	if t.path == "" {
		return nil
	}
	if m, err := readThreads(t.path); err == nil {
		t.merge(m) // what another process has added
	}
	b, err := json.Marshal(map[string]any{"version": 1, "sessions": t.sessions})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o700); err != nil {
		return err
	}
	return ipc.WriteFileAtomic(t.path, b, 0o600)
}
