//go:build darwin

package credentialsource

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

const claudeCodeKeychainService = "Claude Code-credentials"

// readAnthropicSignInStore follows Claude Code's default macOS storage order
// and returns the exact store selected for subsequent write-back.
func readAnthropicSignInStore(ctx context.Context, path string) ([]byte, signInStore, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, nil, credentialReadFailure(credentialReadIncomplete)
	}
	started := time.Now()
	if service := claudeKeychainService(filepath.Dir(path)); service != "" {
		store, storeErr := newKeychainSignInStore(ctx, filepath.Dir(path), service)
		if storeErr == nil {
			data, err := store.Read(ctx)
			if err == nil {
				logAnthropicSignInRead(ctx, store.Name(), started, data)
				return data, store, nil
			}
			storeErr = err
		}
		fileStore := newFileSignInStore(path)
		fileData, fileErr := fileStore.Read(ctx)
		if fileErr == nil {
			logAnthropicSignInRead(ctx, "file", started, fileData)
			return fileData, fileStore, nil
		}
		if storeErr != nil && readCause(fileErr) == credentialReadFileMissing {
			return nil, nil, storeErr
		}
		if storeErr != nil && ctx.Err() == nil {
			return nil, nil, storeErr
		}
		return nil, nil, fileErr
	}
	store := newFileSignInStore(path)
	data, err := store.Read(ctx)
	if err == nil {
		logAnthropicSignInRead(ctx, store.Name(), started, data)
	}
	return data, store, err
}

func readAnthropicSignIn(ctx context.Context, path string) ([]byte, error) {
	data, _, err := readAnthropicSignInStore(ctx, path)
	return data, err
}

// ClaudeSignInPresence reports a Keychain item or a regular credential file,
// without reading credential bytes from either store.
func ClaudeSignInPresence(ctx context.Context, path string) (bool, string, error) {
	if ctx == nil || ctx.Err() != nil {
		return false, "", credentialReadFailure(credentialReadIncomplete)
	}
	if service := claudeKeychainService(filepath.Dir(path)); service != "" {
		present, err := probeClaudeKeychain(ctx, filepath.Dir(path))
		if err == nil && present {
			return true, "keychain", nil
		}
		filePresent, _, fileErr := claudeSignInFilePresence(path)
		if fileErr == nil && filePresent {
			return true, "file", nil
		}
		if err != nil && ctx.Err() == nil {
			return false, "", err
		}
		return filePresent, "", fileErr
	}
	return claudeSignInFilePresence(path)
}

// claudeKeychainService only maps the default Claude Code directory. Custom
// directory service names remain unknown until a Mac witness establishes them.
func claudeKeychainService(configDir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" || configDir == "" {
		return ""
	}
	defaultDir := filepath.Join(home, ".claude")
	configAbs, err := filepath.Abs(configDir)
	if err != nil {
		return ""
	}
	defaultAbs, err := filepath.Abs(defaultDir)
	if err != nil || filepath.Clean(configAbs) != filepath.Clean(defaultAbs) {
		return ""
	}
	return claudeCodeKeychainService
}

func claudeSignInFilePresence(path string) (bool, string, error) {
	info, err := os.Stat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false, "", credentialReadFailure(credentialReadNotRegularFile)
		}
		return true, "file", nil
	}
	if credentialReadCauseForError(err) == credentialReadFileMissing {
		return false, "", nil
	}
	return false, "", credentialReadFailure(credentialReadCauseForError(err))
}
