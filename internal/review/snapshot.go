// Package review retains whole proposed changes with explicit file provenance.
package review

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

const MaxFiles = 64
const MaxFileBytes = 2 << 20
const MaxSnapshotBytes = 16 << 20

// FileImage distinguishes deletion from an empty file and preserves Git mode.
type FileImage struct {
	Exists  bool   `json:"exists"`
	Mode    string `json:"mode"`
	SHA256  string `json:"sha256"`
	Content []byte `json:"content"`
}
type FileChange struct {
	Path   string    `json:"path"`
	Before FileImage `json:"before"`
	After  FileImage `json:"after"`
	Diff   FileDiff  `json:"diff"`
	Index  FileImage `json:"index"`
}
type Snapshot struct {
	CaptureKind string        `json:"capture_kind,omitempty"`
	Semantics   FileSemantics `json:"file_semantics"`
	Repository  string        `json:"repository"`
	BaseCommit  string        `json:"base_commit"`
	Files       []FileChange  `json:"files"`
	Digest      string        `json:"digest"`
}

// Capture is a read-only data boundary, not publication or authorization.
// The production publisher must qualify the originating worker separately.
// It never enumerates dirty files to infer which ones belong to a run.
func Capture(ctx context.Context, repository string, paths []string) (Snapshot, error) {
	return captureManifest(ctx, repository, paths, "")
}

func captureManifest(ctx context.Context, repository string, paths []string, kind string) (Snapshot, error) {
	var out Snapshot
	if len(paths) == 0 || (kind != "run_review_set" && len(paths) > MaxFiles) {
		return out, fmt.Errorf("review: explicit manifest requires 1..%d files", MaxFiles)
	}
	out.CaptureKind = kind
	root, err := repositoryRoot(ctx, repository)
	if err != nil {
		return out, err
	}
	head, err := gitText(ctx, root, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return out, fmt.Errorf("review: read base commit: %w", err)
	}
	out.Repository, out.BaseCommit = root, head
	out.Semantics, err = semantics(ctx, root)
	if err != nil {
		return Snapshot{}, err
	}
	ordered := append([]string(nil), paths...)
	sort.Strings(ordered)
	seen := map[string]bool{}
	size := 0
	for _, path := range ordered {
		canonical, err := literalPath(root, path)
		if err != nil {
			return Snapshot{}, err
		}
		key := pathIdentity(canonical)
		if seen[key] {
			return Snapshot{}, fmt.Errorf("review: duplicate manifest path %q", canonical)
		}
		seen[key] = true
		before, err := committedImage(ctx, root, head, canonical)
		if err != nil {
			return Snapshot{}, err
		}
		after, err := readWorkingImage(ctx, root, canonical, out.Semantics)
		if err != nil {
			return Snapshot{}, err
		}
		if kind != "run_review_set" && equalImage(before, after) {
			return Snapshot{}, fmt.Errorf("review: manifest path %q has no proposed change", canonical)
		}
		size += len(before.Content) + len(after.Content)
		if size > MaxSnapshotBytes {
			return Snapshot{}, errors.New("review: complete snapshot exceeds content bound")
		}
		index, err := stagedImage(ctx, root, canonical)
		if err != nil {
			return Snapshot{}, err
		}
		size += len(index.Content)
		if size > MaxSnapshotBytes {
			return Snapshot{}, errors.New("review: complete snapshot exceeds content bound")
		}
		file := FileChange{Path: canonical, Before: before, After: after, Index: index}
		file.Diff, err = UnifiedDiff(ctx, file)
		if err != nil {
			return Snapshot{}, err
		}
		out.Files = append(out.Files, file)
	}
	if err := out.CheckCurrent(ctx); err != nil {
		return Snapshot{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return Snapshot{}, err
	}
	out.Digest = digest(raw)
	return out, nil
}

// CheckCurrent refuses stale snapshots. It neither refreshes an approval's
// target nor overwrites newer content to make an old proposal fit.
func (s Snapshot) CheckCurrent(ctx context.Context) error {
	if s.Digest != "" {
		if err := s.Verify(); err != nil {
			return err
		}
	}
	head, err := gitText(ctx, s.Repository, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err
	}
	if head != s.BaseCommit {
		return errors.New("review: repository HEAD changed")
	}
	for _, file := range s.Files {
		current, err := readWorkingImage(ctx, s.Repository, file.Path, s.Semantics)
		if err != nil {
			return err
		}
		if !equalImage(current, file.After) {
			return fmt.Errorf("review: proposed file changed: %s", file.Path)
		}
		index, err := stagedImage(ctx, s.Repository, file.Path)
		if err != nil {
			return err
		}
		if !equalImage(index, file.Index) {
			return fmt.Errorf("review: staged file changed: %s", file.Path)
		}
	}
	return nil
}

// Verify catches corrupt persisted content before any review/landing consumer.
func (s Snapshot) Verify() error {
	if s.Digest == "" || len(s.Files) == 0 || (s.CaptureKind != "run_review_set" && len(s.Files) > MaxFiles) ||
		(s.CaptureKind != "" && s.CaptureKind != "run_review_set") {
		return errors.New("review: incomplete captured manifest")
	}
	expected := s.Digest
	s.Digest = ""
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if digest(raw) != expected {
		return errors.New("review: manifest digest mismatch")
	}
	return nil
}

func equalImage(a, b FileImage) bool {
	return a.Exists == b.Exists && a.Mode == b.Mode && a.SHA256 == b.SHA256
}
func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
