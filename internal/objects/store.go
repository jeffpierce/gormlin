// Package objects stores immutable bytes by their SHA-256 digest. Metadata and
// logical references belong to the callers' own records, never to files in this store.
package objects

import (
	"context"
	"encoding/hex"
	"fmt"
	"mime"
	"path/filepath"
	"strings"
)

const MaxSize int64 = 32 << 20

// MaxAttachmentSize is the largest operator attachment file the composer
// accepts (128 MiB). It is the per-store Limit of the scoped copy a document
// attachment is published to and read through, so a file that large survives
// the store; the bound for every other object stays MaxSize.
const MaxAttachmentSize int64 = 128 << 20

const (
	CodeMissing   = "missing"
	CodeCorrupt   = "corrupt"
	CodeInvalid   = "invalid"
	CodeTooLarge  = "too_large"
	CodeCancelled = "cancelled"
	CodeIO        = "io"
)

type Ref struct {
	Digest    string `json:"digest"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
}

// Root is the exact absolute <DataRoot>/objects directory.
type Store struct {
	Root string
	// Limit is an optional per-store override. Ordinary object callers retain
	// the global 32 MiB bound; artifact storage opts into its own 128 MiB cap
	// and a document attachment store copy uses MaxAttachmentSize.
	Limit int64
}

func (s Store) maxSize() int64 {
	if s.Limit > 0 {
		return s.Limit
	}
	return MaxSize
}

// Error reports metadata only. Cause remains available through errors.Is/As;
// its text is deliberately not copied into ordinary object-store diagnostics.
type Error struct {
	Code  string
	Op    string
	Cause error
}

func (e *Error) Error() string { return fmt.Sprintf("objects %s: %s", e.Op, e.Code) }
func (e *Error) Unwrap() error { return e.Cause }

func failure(op, code string, cause error) error {
	return &Error{Code: code, Op: op, Cause: cause}
}

func validMediaType(value string) bool {
	parsed, params, err := mime.ParseMediaType(value)
	return err == nil && len(params) == 0 && parsed == value &&
		strings.Count(value, "/") == 1 && !strings.Contains(value, "*")
}

func validateRef(ref Ref, maxSize int64) error {
	if ref.Size > maxSize {
		return failure("validate", CodeTooLarge, nil)
	}
	if ref.Size < 0 || len(ref.Digest) != 64 || ref.Digest != strings.ToLower(ref.Digest) || !validMediaType(ref.MediaType) {
		return failure("validate", CodeInvalid, nil)
	}
	if _, err := hex.DecodeString(ref.Digest); err != nil {
		return failure("validate", CodeInvalid, nil)
	}
	return nil
}

func (s Store) Path(ref Ref) (string, error) {
	if err := validateRef(ref, s.maxSize()); err != nil {
		return "", err
	}
	if s.Root == "" || !filepath.IsAbs(s.Root) {
		return "", failure("path", CodeInvalid, nil)
	}
	return filepath.Join(s.Root, "sha256", ref.Digest[:2], ref.Digest[2:4], ref.Digest), nil
}

func (s Store) URI(ref Ref) string {
	if validateRef(ref, s.maxSize()) != nil {
		return ""
	}
	return "gormlin-objects://sha256/" + ref.Digest[:2] + "/" + ref.Digest[2:4] + "/" + ref.Digest
}

func checkContext(ctx context.Context, op string) error {
	if err := ctx.Err(); err != nil {
		return failure(op, CodeCancelled, err)
	}
	return nil
}
