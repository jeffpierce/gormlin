//go:build windows

package onboardinglocal

import (
	"context"
	"fmt"
	"io"
	"net/http"
)

// downloadWindowsSetup writes only to the exact leaf created relative to the
// pinned stage. On failure the handle remains owned for exact cleanup.
func (m *Manager) downloadWindowsSetup(ctx context.Context, path string) error {
	m.mu.Lock()
	stage, ok := m.setupStageHandles[path].(*windowsSetupStage)
	m.mu.Unlock()
	if !ok || stage == nil {
		return &Error{Cause: "install_staging_failed"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ollama.com/download/OllamaSetup.exe", nil)
	if err != nil {
		return &Error{Cause: "installer_request_invalid"}
	}
	response, err := m.downloadClient.Do(req)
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
	file, err := stage.createInstaller()
	if err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	buffer := make([]byte, 32<<10)
	for {
		count, readErr := response.Body.Read(buffer)
		if count > 0 {
			written, writeErr := file.Write(buffer[:count])
			if writeErr != nil || written != count {
				return &Error{Cause: "install_staging_failed"}
			}
		}
		if readErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if readErr != io.EOF {
				return &Error{Cause: "installer_transport_error"}
			}
			break
		}
	}
	if err := stage.finishInstallerWrite(); err != nil {
		return &Error{Cause: "install_staging_failed"}
	}
	return nil
}
