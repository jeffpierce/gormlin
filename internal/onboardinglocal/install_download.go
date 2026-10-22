package onboardinglocal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

func downloadFile(ctx context.Context, client *http.Client, source, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return &Error{Cause: "installer_request_invalid"}
	}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &Error{Cause: "installer_transport_error"}
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return &Error{Cause: fmt.Sprintf("installer_http_status_%d", response.StatusCode)}
	}
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700)
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	defer file.Close()
	discard := func() {
		_ = file.Close()
		_ = os.Remove(target)
	}
	buffer := make([]byte, 32<<10)
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			written, writeErr := file.Write(buffer[:count])
			if writeErr != nil || written != count {
				discard()
				return &Error{Cause: "installer_staging_failed"}
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				discard()
				return ctx.Err()
			}
			if !errors.Is(readErr, io.EOF) {
				discard()
				return &Error{Cause: "installer_transport_error"}
			}
			break
		}
	}
	if err := file.Sync(); err != nil {
		discard()
		return &Error{Cause: "install_staging_failed"}
	}
	return nil
}

func existingExecutable(paths ...string) string {
	for _, path := range paths {
		if filepath.IsAbs(path) {
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				return path
			}
		}
	}
	return ""
}
