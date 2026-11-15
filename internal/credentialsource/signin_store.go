package credentialsource

import (
	"bytes"
	"context"

	"path/filepath"
)

// signInStore is the exact backing store selected for one sign-in read. Its
// locator is private to session selection and is never logged. Vendor storage
// is read-only: it exposes no supported conditional replacement contract.
type signInStore interface {
	Read(context.Context) ([]byte, error)

	Locator() string
	Name() string
}

type fileSignInStore struct{ path string }

func newFileSignInStore(path string) *fileSignInStore {
	absolute, err := filepath.Abs(path)
	if err == nil {
		path = absolute
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	return &fileSignInStore{path: filepath.Clean(path)}
}

func (s *fileSignInStore) Locator() string { return "file:" + s.path }
func (*fileSignInStore) Name() string      { return "file" }
func (s *fileSignInStore) Read(ctx context.Context) ([]byte, error) {
	return readCredentialSnapshot(ctx, s.path)
}

func validateSignInPayload(value []byte) bool {
	return len(value) > 0 && int64(len(value)) <= maxCredentialFileBytes && !bytes.Contains(value, []byte{0})
}
