//go:build !windows

package credentialsource

import (
	"context"
	"io"
	"os"
)

func readCredentialSnapshot(ctx context.Context, path string) ([]byte, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, credentialReadFailure(credentialReadIncomplete)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, credentialReadFailure(credentialReadCauseForError(err))
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, credentialReadFailure(credentialReadCauseForError(err))
	}
	if !info.Mode().IsRegular() {
		return nil, credentialReadFailure(credentialReadNotRegularFile)
	}
	if info.Size() == 0 {
		return nil, credentialReadFailure(credentialReadFileEmpty)
	}
	if info.Size() < 0 {
		return nil, credentialReadFailure(credentialReadPlatformUnavailable)
	}
	if info.Size() > maxCredentialFileBytes {
		return nil, credentialReadFailure(credentialReadFileTooLarge)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxCredentialFileBytes+1))
	if err != nil {
		clear(data)
		return nil, credentialReadFailure(credentialReadCauseForError(err))
	}
	if int64(len(data)) > maxCredentialFileBytes {
		clear(data)
		return nil, credentialReadFailure(credentialReadFileTooLarge)
	}
	if int64(len(data)) != info.Size() {
		clear(data)
		return nil, credentialReadFailure(credentialReadIncomplete)
	}
	if ctx.Err() != nil {
		clear(data)
		return nil, credentialReadFailure(credentialReadIncomplete)
	}
	return data, nil
}
