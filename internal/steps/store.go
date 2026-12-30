package steps

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// Store remembers only what the machine can't be asked: where the settings came
// from, and what a person said they had done.
type Store struct {
	mu   sync.Mutex
	path string
	data struct {
		ConfigRepo string            `json:"config_repo,omitempty"`
		Done       map[string]string `json:"done"`
	}
}

func OpenStore(path string) (*Store, error) {
	s := &Store{path: path}
	b, err := os.ReadFile(path)
	if err == nil {
		// A file cut short by a crash must not stop the installer that is meant
		// to survive crashes. Starting empty only means being asked again.
		_ = json.Unmarshal(b, &s.data)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if s.data.Done == nil {
		s.data.Done = map[string]string{}
	}
	return s, nil
}

func (s *Store) save() {
	b, _ := json.MarshalIndent(s.data, "", "  ")
	tmp := s.path + ".tmp"
	if os.MkdirAll(filepath.Dir(s.path), 0o700) == nil && os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.path)
	}
}

func (s *Store) Has(id, value string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data.Done[id]
	return ok && v == value
}

func (s *Store) Set(id, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Done[id] = value
	s.save()
}

func (s *Store) Forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Done, id)
	s.save()
}

func (s *Store) ConfigRepo() string { s.mu.Lock(); defer s.mu.Unlock(); return s.data.ConfigRepo }

func (s *Store) SetConfigRepo(url string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.ConfigRepo = url
	s.save()
}
