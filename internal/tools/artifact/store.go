package artifact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
)

const (
	MaxContent = 1 << 20
	MaxFile    = 128 << 20
)

type Version struct {
	Version      int    `json:"version"`
	Title        string `json:"title"`
	Kind         string `json:"kind,omitempty"`
	Family       string `json:"family,omitempty"`
	MediaType    string `json:"media_type,omitempty"`
	Filename     string `json:"filename,omitempty"`
	Language     string `json:"language,omitempty"`
	Digest       string `json:"digest"`
	Size         int64  `json:"size"`
	URI          string `json:"uri,omitempty"`
	Conversation string `json:"conversation"`
	Author       string `json:"author_agent"`
	Operation    string `json:"operation_id"`
	CreatedAt    string `json:"created_at,omitempty"`
}

type manifest struct {
	ID       string    `json:"id"`
	Versions []Version `json:"versions"`
}
type Document struct {
	Version
	Content string `json:"content,omitempty"`
}
type Receipt struct {
	Schema       string `json:"schema"`
	ID           string `json:"id"`
	Version      int    `json:"version"`
	Title        string `json:"title"`
	Family       string `json:"family"`
	MediaType    string `json:"media_type"`
	Filename     string `json:"filename"`
	Language     string `json:"language,omitempty"`
	Digest       string `json:"digest"`
	Size         int64  `json:"size"`
	URI          string `json:"uri"`
	Conversation string `json:"conversation"`
	Author       string `json:"author_agent"`
	Operation    string `json:"operation_id"`
	CreatedAt    string `json:"created_at"`
}
type Store struct {
	Root    string
	Objects objects.Store
	mu      sync.Mutex
}

func (s *Store) Create(ctx context.Context, id, title, kind, content, conversation, author, operation string) (Document, error) {
	family, media, filename, language := legacyKind(kind)
	return s.CreateBytes(ctx, id, title, family, media, filename, language, []byte(content), conversation, author, operation)
}
func (s *Store) CreateBytes(ctx context.Context, id, title, family, media, filename, language string, data []byte, conversation, author, operation string) (Document, error) {
	if !validID(id) {
		return Document{}, fmt.Errorf("invalid artifact id")
	}
	if err := validate(title, family, int64(len(data))); err != nil {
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
	return s.write(ctx, manifest{ID: id}, title, family, media, filename, language, data, conversation, author, operation)
}
func (s *Store) Update(ctx context.Context, id, title, kind, content, conversation, author, operation string) (Document, error) {
	var family, media, filename, language string
	if kind != "" {
		family, media, filename, language = legacyKind(kind)
	}
	return s.UpdateBytes(ctx, id, title, family, media, filename, language, []byte(content), conversation, author, operation)
}
func (s *Store) UpdateBytes(ctx context.Context, id, title, family, media, filename, language string, data []byte, conversation, author, operation string) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.load(id)
	if err != nil {
		return Document{}, err
	}
	if len(row.Versions) == 0 {
		return Document{}, fmt.Errorf("artifact has no stored versions")
	}
	previous := row.Versions[len(row.Versions)-1]
	if title == "" {
		title = previous.Title
	}
	if family == "" {
		family = familyFor(previous)
	}
	if media == "" {
		media = mediaFor(previous)
	}
	if filename == "" {
		filename = compatibleFilename(previous.Filename, family, media)
	}
	if language == "" {
		language = previous.Language
	}
	if err := validate(title, family, int64(len(data))); err != nil {
		return Document{}, err
	}
	return s.write(ctx, row, title, family, media, filename, language, data, conversation, author, operation)
}
func (s *Store) Get(ctx context.Context, id string, version int) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, err := s.load(id)
	if err != nil {
		return Document{}, err
	}
	meta, err := versionAt(row, version)
	if err != nil {
		return Document{}, err
	}
	meta = normalizeLegacy(meta)
	data, err := s.Objects.Read(ctx, objects.Ref{Digest: meta.Digest, MediaType: meta.MediaType, Size: meta.Size})
	if err != nil {
		return Document{}, err
	}
	doc := Document{Version: meta}
	if textFamily(meta.Family) {
		doc.Content = string(data)
	}
	return doc, nil
}
func (s *Store) Receipt(id string, version int, doc Document) Receipt {
	return receipt(id, version, doc.Version)
}
func (s *Store) List(conversation string, offset, limit int) ([]Receipt, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	all := make([]Receipt, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, e := os.ReadFile(filepath.Join(s.Root, entry.Name()))
		if e != nil {
			return nil, 0, e
		}
		var row manifest
		if e = json.Unmarshal(data, &row); e != nil {
			return nil, 0, e
		}
		if len(row.Versions) == 0 {
			continue
		}
		meta := normalizeLegacy(row.Versions[len(row.Versions)-1])
		if meta.Conversation != conversation {
			continue
		}
		all = append(all, receipt(row.ID, meta.Version, meta))
	}
	sort.Slice(all, func(i, j int) bool {
		a, _ := time.Parse(time.RFC3339Nano, all[i].CreatedAt)
		b, _ := time.Parse(time.RFC3339Nano, all[j].CreatedAt)
		if a.Equal(b) {
			return all[i].ID > all[j].ID
		}
		return a.After(b)
	})
	total := len(all)
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []Receipt{}, total, nil
	}
	all = all[offset:]
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, total, nil
}
func (s *Store) write(ctx context.Context, row manifest, title, family, media, filename, language string, data []byte, conversation, author, operation string) (Document, error) {
	ref, err := s.Objects.Put(ctx, data, media)
	if err != nil {
		return Document{}, err
	}
	meta := Version{Version: len(row.Versions) + 1, Title: title, Family: family, MediaType: media, Filename: filename, Language: language, Digest: ref.Digest, Size: ref.Size, URI: s.Objects.URI(ref), Conversation: conversation, Author: author, Operation: operation, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	switch family {
	case "html", "svg", "markdown", "mermaid":
		meta.Kind = family
	}
	row.Versions = append(row.Versions, meta)
	encoded, err := json.Marshal(row)
	if err != nil {
		return Document{}, err
	}
	if err = atomicWrite(s.path(row.ID), encoded); err != nil {
		return Document{}, err
	}
	doc := Document{Version: meta}
	if textFamily(family) {
		doc.Content = string(data)
	}
	return doc, nil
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
