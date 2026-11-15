//go:build windows

package onboardinglocal

import (
	"errors"
	"fmt"

	"golang.org/x/sys/windows"
)

func (s *windowsSetupStage) identity() (string, error) {
	if s.dir == 0 {
		return "", errors.New("setup staging handle is unavailable")
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(s.dir, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return "", errors.New("created setup staging identity unavailable")
	}
	index := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	return fmt.Sprintf("windows:%x:%x", info.VolumeSerialNumber, index), nil
}

// Called under the path and process cleanup gates. A live exact handle can
// recover an interrupted observation; saved paths cannot authorize recovery.
func (m *Manager) qualifyOwnedSetupStageRetry(op *operation, path string) (bool, error) {
	if op == nil || op.kind != "embedding_setup" {
		return false, nil
	}
	m.mu.Lock()
	stage, ok := m.setupStageHandles[path].(*windowsSetupStage)
	m.mu.Unlock()
	if !ok || stage == nil {
		return false, nil
	}
	_, _, err := m.setupResourcePathIdentity(op, path)
	if stage.dir == 0 {
		// Cleanup already disposed and closed this exact directory. Keep the
		// persisted observation requirement while closing remaining handles.
		return err == nil, err
	}
	if err == nil {
		return false, nil
	}
	m.setupMu.Lock()
	m.mu.Lock()
	id := ""
	previousIdentity := ""
	valid := !op.setupPersistError && op.setupResourcePersisted == op.setupResourceRevision && m.retainedPaths[path] == op && m.setupStageHandles[path] == stage
	for _, resource := range op.setupResources {
		if resource.Path != path || resource.Kind == "macos_mount" || resource.State == "released" || resource.State == "not_created" {
			continue
		}
		if id != "" || resource.State != "unconfirmed" {
			valid = false
		}
		id = resource.ID
		previousIdentity = resource.Identity.Filesystem
	}
	m.mu.Unlock()
	m.setupMu.Unlock()
	if !valid || id == "" {
		return false, err
	}
	identity, identityErr := stage.identity()
	if identityErr != nil {
		return false, identityErr
	}
	if previousIdentity != "" && previousIdentity != identity {
		return false, errors.New("setup staging handle identity changed")
	}
	if observeErr := m.observeSetupResource(op, id, setupResourceIdentity{Filesystem: identity}); observeErr != nil {
		return false, observeErr
	}
	// The ordinary comparison below rechecks durable revision and pathname.
	return false, nil
}
