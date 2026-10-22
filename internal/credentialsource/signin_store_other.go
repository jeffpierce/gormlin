//go:build !darwin

package credentialsource

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"time"
)

func readAnthropicSignIn(ctx context.Context, path string) ([]byte, error) {
	data, _, err := readAnthropicSignInStore(ctx, path)
	return data, err
}

func readAnthropicSignInStore(ctx context.Context, path string) ([]byte, signInStore, error) {
	started := time.Now()
	store := newFileSignInStore(path)
	data, err := store.Read(ctx)
	if err == nil {
		logAnthropicSignInRead(ctx, store.Name(), started, data)
	}
	return data, store, err
}

func ClaudeSignInPresence(ctx context.Context, path string) (bool, string, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, "", credentialReadFailure(credentialReadIncomplete)
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, "", nil
		}
		return false, "", credentialReadFailure(credentialReadCauseForError(err))
	}
	if !info.Mode().IsRegular() {
		return false, "", credentialReadFailure(credentialReadNotRegularFile)
	}
	return true, "file", nil
}
