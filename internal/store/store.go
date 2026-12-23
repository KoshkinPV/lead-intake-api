package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/KoshkinPV/lead-intake-api/internal/model"
)

// ErrNotFound is returned when a lead ID does not exist.
var ErrNotFound = errors.New("lead not found")

// LeadStore defines the storage contract so FileStore can be swapped
// for PostgreSQL or SQLite without changing HTTP or worker layers.
type LeadStore interface {
	Create(lead model.Lead) (model.Lead, error)
	GetByID(id string) (model.Lead, error)
	List(statusFilter string, limit int) ([]model.Lead, error)
	UpdateNotifyStatus(id, status, errMsg string, attempts int) error
}

// FileStore is a thread-safe JSON file store with atomic writes.
type FileStore struct {
	path  string
	mu    sync.RWMutex
	leads []model.Lead
}

func NewFileStore(path string) (*FileStore, error) {
	s := &FileStore{
		path:  path,
		leads: make([]model.Lead, 0),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *FileStore) load() error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, &s.leads)
}

func (s *FileStore) Create(lead model.Lead) (model.Lead, error) {
	now := time.Now().UTC()
	if lead.ID == "" {
		lead.ID = generateID()
	}
	if lead.NotifyStatus == "" {
		lead.NotifyStatus = model.NotifyStatusPending
	}
	if lead.CreatedAt.IsZero() {
		lead.CreatedAt = now
	}
	lead.UpdatedAt = now

	s.mu.Lock()
	defer s.mu.Unlock()
	s.leads = append(s.leads, lead)
	if err := s.saveLocked(); err != nil {
		s.leads = s.leads[:len(s.leads)-1]
		return model.Lead{}, err
	}
	return lead, nil
}

func (s *FileStore) GetByID(id string) (model.Lead, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, l := range s.leads {
		if l.ID == id {
			return l, nil
		}
	}
	return model.Lead{}, ErrNotFound
}

// List returns leads newest-first, optionally filtered by notify_status.
func (s *FileStore) List(statusFilter string, limit int) ([]model.Lead, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]model.Lead, 0, len(s.leads))
	for _, l := range slices.Backward(s.leads) {
		if statusFilter != "" && l.NotifyStatus != statusFilter {
			continue
		}
		out = append(out, l)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *FileStore) UpdateNotifyStatus(id, status, errMsg string, attempts int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for i := range s.leads {
		if s.leads[i].ID == id {
			s.leads[i].NotifyStatus = status
			s.leads[i].NotifyError = errMsg
			s.leads[i].Attempts = attempts
			s.leads[i].UpdatedAt = time.Now().UTC()
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

func (s *FileStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	raw, err := json.MarshalIndent(s.leads, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func generateID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return time.Now().UTC().Format("20060102150405.000000000")
	}
	return "lead_" + hex.EncodeToString(b)
}
