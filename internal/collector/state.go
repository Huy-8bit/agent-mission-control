package collector

import (
	"encoding/json"
	"os"
	"sync"

	"missioncontrol/internal/collector/ipc"
)

// fileState keeps adapter state in one JSON file. Writes go to disk on flush, about
// once a second. After a crash an adapter may repeat events, which have the same IDs.
type fileState struct {
	path string

	mu    sync.Mutex
	m     map[string]string
	dirty bool
}

func openState(path string) (*fileState, error) {
	s := &fileState{path: path, m: map[string]string{}}
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(b, &s.m) != nil || s.m == nil {
		s.m = map[string]string{}
	}
	return s, nil
}

func (s *fileState) Get(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	return v, ok
}

func (s *fileState) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.m[key]; !ok || old != value {
		s.m[key], s.dirty = value, true
	}
	return nil
}

func (s *fileState) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[key]; ok {
		delete(s.m, key)
		s.dirty = true
	}
	return nil
}

func (s *fileState) flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.dirty {
		return nil
	}
	b, err := json.Marshal(s.m)
	if err != nil {
		return err
	}
	if err := ipc.WriteFileAtomic(s.path, b, 0o600); err != nil {
		return err
	}
	s.dirty = false
	return nil
}
