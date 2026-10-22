package credentialsource

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
)

const maxCredentialFileBytes int64 = 1024 * 1024

const (
	credentialReadFileMissing         = "file_missing"
	credentialReadPermissionDenied    = "permission_denied"
	credentialReadFileLocked          = "file_locked"
	credentialReadNotRegularFile      = "not_regular_file"
	credentialReadFileEmpty           = "file_empty"
	credentialReadFileTooLarge        = "file_too_large"
	credentialReadIncomplete          = "read_incomplete"
	credentialReadPlatformUnavailable = "platform_read_unavailable"
	credentialReadKeychainLocked      = "keychain_locked"
	credentialReadKeychainDenied      = "keychain_denied"
	credentialReadKeychainUnreadable  = "keychain_unreadable"
)

// credentialReadError carries only a closed cause. Its text never contains a
// path, an operating-system message, or file contents.
type credentialReadError struct {
	Cause        string
	SecurityExit int
}

type credentialReadLogContextKey struct{}

type credentialReadLogContext struct {
	logger   *slog.Logger
	sourceID string
}

func withCredentialReadLogContext(ctx context.Context, logger *slog.Logger, sourceID string) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, credentialReadLogContextKey{}, credentialReadLogContext{logger: logger, sourceID: sourceID})
}

func credentialReadLogTarget(ctx context.Context) (*slog.Logger, string) {
	if ctx != nil {
		if target, ok := ctx.Value(credentialReadLogContextKey{}).(credentialReadLogContext); ok {
			if target.logger != nil {
				return target.logger, target.sourceID
			}
			return slog.Default(), target.sourceID
		}
	}
	return slog.Default(), ""
}

func (e *credentialReadError) Error() string {
	if e == nil || !knownCredentialReadCause(e.Cause) {
		return credentialReadPlatformUnavailable
	}
	return e.Cause
}

func credentialReadFailure(cause string) error {
	if !knownCredentialReadCause(cause) {
		cause = credentialReadPlatformUnavailable
	}
	return &credentialReadError{Cause: cause}
}

func credentialReadFailureWithSecurityExit(cause string, exit int) error {
	if !knownCredentialReadCause(cause) {
		cause = credentialReadPlatformUnavailable
	}
	return &credentialReadError{Cause: cause, SecurityExit: exit}
}

func readCause(err error) string {
	var readErr *credentialReadError
	if errors.As(err, &readErr) && readErr != nil && knownCredentialReadCause(readErr.Cause) {
		return readErr.Cause
	}
	return credentialReadPlatformUnavailable
}

func knownCredentialReadCause(cause string) bool {
	switch cause {
	case credentialReadFileMissing, credentialReadPermissionDenied,
		credentialReadFileLocked, credentialReadNotRegularFile,
		credentialReadFileEmpty, credentialReadFileTooLarge,
		credentialReadIncomplete, credentialReadPlatformUnavailable,
		credentialReadKeychainLocked, credentialReadKeychainDenied,
		credentialReadKeychainUnreadable:
		return true
	default:
		return false
	}
}

func credentialReadSecurityExit(err error) (int, bool) {
	var readErr *credentialReadError
	if errors.As(err, &readErr) && readErr != nil && readErr.SecurityExit != 0 {
		return readErr.SecurityExit, true
	}
	return 0, false
}

func credentialReadCauseForError(err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return credentialReadFileMissing
	case errors.Is(err, fs.ErrPermission) || os.IsPermission(err):
		return credentialReadPermissionDenied
	default:
		return credentialReadPlatformUnavailable
	}
}
