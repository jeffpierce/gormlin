//go:build windows

package portablepwsh

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// sweep removes earlier versions nothing uses any more and what an interrupted
// install left. A folder still in use stays until a later command's sweep.
func (m *Manager) sweep() {
	if !m.sweeping.TryLock() {
		return
	}
	defer m.sweeping.Unlock()
	entries, err := os.ReadDir(m.root)
	if err != nil {
		m.log.Warn("project PowerShell folder not swept", "module", moduleName, "path", m.root, "cause", err.Error())
		return
	}
	for _, entry := range entries {
		name, path := entry.Name(), filepath.Join(m.root, entry.Name())
		reason := ""
		switch {
		case !entry.IsDir():
			continue
		case strings.HasPrefix(name, removePrefix):
			// Already out of service; only the delete is left.
			if err := os.RemoveAll(path); err != nil {
				m.log.Debug("project PowerShell leftover kept", "module", moduleName, "path", path, "reason", "retired", "cause", err.Error())
			}
			continue
		case strings.HasPrefix(name, stagingPrefix):
			reason = "interrupted_install"
		case olderFolder(name, m.release.folder()):
			reason = "earlier_version"
		default:
			continue
		}
		if err := m.retire(path); err != nil {
			m.log.Debug("project PowerShell leftover kept", "module", moduleName, "path", path, "reason", reason, "cause", err.Error())
			continue
		}
		m.log.Info("project PowerShell leftover removed", "module", moduleName, "receipt", true, "path", path, "reason", reason)
	}
}

// retire takes an unused install out of service in one step and deletes it.
// Windows lets the folder of a running program be renamed, so use is tested on
// pwsh.exe itself: a running image cannot be opened for writing. An open file,
// such as a running install's archive, refuses the rename.
func (m *Manager) retire(path string) error {
	exe, err := os.OpenFile(filepath.Join(path, "pwsh.exe"), os.O_RDWR, 0)
	if err == nil {
		exe.Close()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("in use: %w", err)
	}
	retired := filepath.Join(m.root, fmt.Sprintf("%s%d", removePrefix, time.Now().UnixNano()))
	if err := os.Rename(path, retired); err != nil {
		return fmt.Errorf("in use: %w", err)
	}
	if err := os.RemoveAll(retired); err != nil {
		m.log.Debug("project PowerShell leftover kept", "module", moduleName, "path", retired, "reason", "retired", "cause", err.Error())
	}
	return nil
}
