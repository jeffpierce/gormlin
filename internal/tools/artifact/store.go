package artifact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/objects"
)

const MaxContent = 1 << 20

type Version struct {
	Version      int    `json:"version"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Digest       string `json:"digest"`
	Size         int64  `json:"size"`
	Conversation string `json:"conversation"`
	Author       string `json:"author_agent"`
	Operation    string `json:"operation_id"`
}
type manifest struct {
	ID       string    `json:"id"`
	Versions []Version `json:"versions"`
}
type Document struct {
	Version
	Content string `json:"content"`
}
type Store struct {
	Root    string
	Objects objects.Store
	mu      sync.Mutex
}

func (s *Store) Create(ctx context.Context, id, title, kind, content, conversation, author, operation string) (Document, error) {
	if err := validate(title, kind, content); err != nil {
		return Document{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		return Document{}, err
	}
	path := s.path(id)
	if _, err := os.Stat(path); err == nil {
		return Document{}, fmt.Errorf("artifact id already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return Document{}, err
	}
	return s.write(ctx, manifest{ID: id}, title, kind, content, conversation, author, operation)
}
func (s *Store) Update(ctx context.Context, id, title, kind, content, conversation, author, operation string) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.load(id)
	if err != nil {
		return Document{}, err
	}
	if len(row.Versions) == 0 {
		return Document{}, fmt.Errorf("artifact has no stored versions")
	}
	if title == "" {
		title = row.Versions[len(row.Versions)-1].Title
	}
	if kind == "" {
		kind = row.Versions[len(row.Versions)-1].Kind
	}
	if err := validate(title, kind, content); err != nil {
		return Document{}, err
	}
	return s.write(ctx, row, title, kind, content, conversation, author, operation)
}
func (s *Store) Get(ctx context.Context, id string, version int) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.load(id)
	if err != nil {
		return Document{}, err
	}
	if version == 0 {
		version = len(row.Versions)
	}
	if version < 1 || version > len(row.Versions) {
		return Document{}, fmt.Errorf("artifact version unavailable")
	}
	meta := row.Versions[version-1]
	data, err := s.Objects.Read(ctx, objects.Ref{Digest: meta.Digest, MediaType: "text/plain", Size: meta.Size})
	if err != nil {
		return Document{}, err
	}
	return Document{Version: meta, Content: string(data)}, nil
}
func (s *Store) write(ctx context.Context, row manifest, title, kind, content, conversation, author, operation string) (Document, error) {
	ref, err := s.Objects.Put(ctx, []byte(content), "text/plain")
	if err != nil {
		return Document{}, err
	}
	meta := Version{Version: len(row.Versions) + 1, Title: title, Kind: kind, Digest: ref.Digest, Size: ref.Size, Conversation: conversation, Author: author, Operation: operation}
	row.Versions = append(row.Versions, meta)
	data, err := json.Marshal(row)
	if err != nil {
		return Document{}, err
	}
	if err = atomicWrite(s.path(row.ID), data); err != nil {
		return Document{}, err
	}
	return Document{Version: meta, Content: content}, nil
}
func (s *Store) load(id string) (manifest, error) {
	if !validID(id) {
		return manifest{}, fmt.Errorf("invalid artifact id")
	}
	data, err := os.ReadFile(s.path(id))
	if err != nil {
		return manifest{}, err
	}
	var row manifest
	err = json.Unmarshal(data, &row)
	return row, err
}
func (s *Store) path(id string) string { return filepath.Join(s.Root, id+".json") }
func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".artifact-*.tmp")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(name, path)
}
func validate(title, kind, content string) error {
	if kind != "html" && kind != "svg" && kind != "markdown" && kind != "mermaid" {
		return fmt.Errorf("ERR-ARTIFACT-DISALLOWED-KIND: kind must be html, svg, markdown, or mermaid")
	}
	if len(content) > MaxContent {
		return fmt.Errorf("ERR-ARTIFACT-OVERSIZE: content exceeds 1 MiB")
	}
	if title == "" || len(title) > 200 {
		return fmt.Errorf("artifact title must be 1–200 characters")
	}
	return nil
}
func validID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}
