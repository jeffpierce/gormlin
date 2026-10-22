//go:build windows

package credentialsource

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func readCredentialSnapshot(ctx context.Context, path string) ([]byte, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, credentialReadFailure(credentialReadIncomplete)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, credentialReadFailure(credentialReadPlatformUnavailable)
	}
	retry := newCredentialReadRetry(time.Now())
	var handle windows.Handle
	for {
		handle, err = windows.CreateFile(name, windows.GENERIC_READ,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
			windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_SEQUENTIAL_SCAN, 0)
		if err == nil {
			break
		}
		cause := windowsCredentialReadCause(err)
		if cause != credentialReadFileLocked {
			return nil, credentialReadFailure(cause)
		}
		if !retry.wait(ctx, cause, true) {
			return nil, credentialReadFailure(credentialReadFileLocked)
		}
	}
	file := os.NewFile(uintptr(handle), "credential-source")
	if file == nil {
		windows.CloseHandle(handle)
		return nil, credentialReadFailure(credentialReadPlatformUnavailable)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, credentialReadFailure(windowsCredentialReadCause(err))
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
		return nil, credentialReadFailure(windowsCredentialReadCause(err))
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

func windowsCredentialReadCause(err error) string {
	switch {
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND), errors.Is(err, windows.ERROR_PATH_NOT_FOUND):
		return credentialReadFileMissing
	case errors.Is(err, windows.ERROR_ACCESS_DENIED), errors.Is(err, windows.ERROR_PRIVILEGE_NOT_HELD):
		return credentialReadPermissionDenied
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION), errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return credentialReadFileLocked
	default:
		return credentialReadPlatformUnavailable
	}
}
