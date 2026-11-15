package managedbroker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Process-lifetime exact identity storage. Immutable records avoid Windows
// replace/open-reader races. No credentials, callbacks or message bodies enter
// this directory. A failed write poisons the broker, never a successful lookup.
type retentionIndex struct {
	mu   sync.Mutex
	root string
}
type retainedTurn struct {
	Thread      string        `json:"thread"`
	Turn        string        `json:"turn"`
	Operation   string        `json:"operation,omitempty"`
	Trace       string        `json:"trace,omitempty"`
	Participant seam.OpaqueID `json:"participant,omitempty"`
	Authority   seam.OpaqueID `json:"authority,omitempty"`
	Attempt     seam.OpaqueID `json:"attempt,omitempty"`
}

func (s *retentionIndex) path(key turnKey, kind string) string {
	sum := sha256.Sum256([]byte(key.thread + "\x00" + key.turn))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(s.root, name[:2], name+"."+kind)
}

func (s *retentionIndex) read(key turnKey, kind string) (*retainedTurn, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	root := s.root
	s.mu.Unlock()
	if root == "" {
		return nil, nil
	}
	f, err := os.Open(s.path(key, kind))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Every field is a bounded opaque identifier, never arbitrary provider data.
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return nil, err
	}
	var record retainedTurn
	if len(data) > 4096 || json.Unmarshal(data, &record) != nil || record.Thread != key.thread || record.Turn != key.turn {
		return nil, errors.New("retained turn identity is unreadable or mismatched")
	}
	return &record, nil
}

func (s *retentionIndex) put(record retainedTurn, kind string) error {
	s.mu.Lock()
	if s.root == "" {
		root, err := os.MkdirTemp("", "gormlin-codex-retention-")
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.root = root
	}
	s.mu.Unlock()
	key := turnKey{record.Thread, record.Turn}
	old, err := s.read(key, kind)
	if err != nil {
		return err
	}
	if old != nil {
		if *old != record {
			return errors.New("retained turn identity changed")
		}
		return nil
	}
	path := s.path(key, kind)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	data, err := json.Marshal(record)
	if err != nil || len(data) > 4096 {
		return errors.New("retained turn record exceeds its identity shape")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	return errors.Join(writeErr, f.Close())
}
