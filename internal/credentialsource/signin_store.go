package credentialsource

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
)

// signInStore is the exact backing store selected for one sign-in read. Its
// locator is private to the process and is never logged.
type signInStore interface {
	Read(context.Context) ([]byte, error)
	WriteBack(context.Context, []byte) error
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

func (s *fileSignInStore) WriteBack(ctx context.Context, value []byte) error {
	if ctx == nil || ctx.Err() != nil {
		return credentialReadFailure(credentialReadIncomplete)
	}
	info, err := os.Stat(s.path)
	if err != nil {
		return credentialReadFailure(credentialReadCauseForError(err))
	}
	if !info.Mode().IsRegular() {
		return credentialReadFailure(credentialReadNotRegularFile)
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".claude-signin-*")
	if err != nil {
		return credentialReadFailure(credentialReadCauseForError(err))
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err = tmp.Chmod(info.Mode().Perm()); err == nil {
		_, err = tmp.Write(value)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return credentialReadFailure(credentialReadPlatformUnavailable)
	}
	if ctx.Err() != nil {
		return credentialReadFailure(credentialReadIncomplete)
	}
	if err = replaceSignInFile(tmpPath, s.path); err != nil {
		return credentialReadFailure(credentialReadPlatformUnavailable)
	}
	return nil
}

func validateSignInPayload(value []byte) bool {
	return len(value) > 0 && int64(len(value)) <= maxCredentialFileBytes && !bytes.Contains(value, []byte{0})
}
