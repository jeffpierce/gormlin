//go:build windows

package portablepwsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	stagingPrefix = ".staging-"
	removePrefix  = ".remove-"
)

// install builds the whole install in a staging folder and publishes it with
// one rename, so a partial one is never found by ready. It runs detached from
// the call that started it: other callers may be waiting for it.
func (m *Manager) install(f *flight) (Runtime, error) {
	started := time.Now()
	ctx := context.Background()
	if m.release.URL == "" {
		return Runtime{}, m.failure(StagePlatform, fmt.Errorf("there is no pinned PowerShell for %s", m.release.Arch))
	}
	if !filepath.IsAbs(m.root) {
		return Runtime{}, m.failure(StageFolder, fmt.Errorf("the install folder %q is not an absolute path", m.root))
	}
	if err := os.MkdirAll(m.root, 0o700); err != nil {
		return Runtime{}, m.failure(StageFolder, err)
	}
	staging, err := os.MkdirTemp(m.root, stagingPrefix)
	if err != nil {
		return Runtime{}, m.failure(StageFolder, err)
	}
	// The archive stays open until the end: while it is, another Gormlin's
	// sweep cannot take this folder for an abandoned one.
	archive, err := os.OpenFile(filepath.Join(staging, "archive.zip"), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		os.RemoveAll(staging)
		return Runtime{}, m.failure(StageFolder, err)
	}
	defer func() {
		archive.Close()
		if err := os.RemoveAll(staging); err != nil {
			m.log.Warn("project PowerShell staging folder not removed", "module", moduleName, "path", staging, "cause", err.Error(), "effect", "a later command removes it")
		}
	}()

	got, err := m.download(ctx, archive, f.say)
	if err != nil {
		return Runtime{}, err
	}
	f.say(fmt.Sprintf("Installing PowerShell %s for Project commands", m.release.Version))
	tree := filepath.Join(staging, "tree")
	files, unpacked, err := extract(archive, m.release.Size, tree, defaultLimits)
	if err != nil {
		return Runtime{}, m.failure(StageExtract, err)
	}
	if err := m.installHook(ctx, staging, tree); err != nil {
		return Runtime{}, m.failure(StageHook, err)
	}
	if err := m.writeManifest(tree); err != nil {
		return Runtime{}, m.failure(StagePublish, err)
	}
	if err := m.createEmptyKey(); err != nil {
		return Runtime{}, m.failure(StageRegistry, err)
	}
	rt, err := m.publish(tree)
	if err != nil {
		return Runtime{}, m.failure(StagePublish, err)
	}
	m.log.Info("project PowerShell installed", "module", moduleName, "receipt", true,
		"version", m.release.Version, "arch", m.release.Arch, "source_host", got.host, "bytes", got.bytes, "download_ms", got.elapsed.Milliseconds(),
		"sha256", m.release.SHA256, "hash_check", "matched", "files", files, "unpacked_bytes", unpacked,
		"install_path", rt.Dir, "duration_ms", time.Since(started).Milliseconds())
	return rt, nil
}

func (m *Manager) writeManifest(tree string) error {
	raw, err := json.MarshalIndent(manifest{Version: m.release.Version, Arch: m.release.Arch, ArchiveSHA256: m.release.SHA256,
		HookSHA256: hookSourceSHA256(), Dir: m.dir(), InstalledAt: time.Now().UTC()}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(tree, manifestFile), raw, 0o600)
}

// publish renames tree into place. A security scanner can hold a new file for
// a moment, so a refused rename is tried again for a few seconds.
func (m *Manager) publish(tree string) (Runtime, error) {
	var last error
	for attempt := 0; attempt < 20; attempt++ {
		if attempt > 0 {
			time.Sleep(250 * time.Millisecond)
		}
		// Another Gormlin may have published the same install meanwhile.
		if rt, ok := m.ready(); ok {
			return rt, nil
		}
		if _, err := os.Stat(m.dir()); err == nil {
			if last = m.retire(m.dir()); last != nil {
				continue
			}
			m.log.Warn("project PowerShell install was incomplete and is replaced", "module", moduleName, "receipt", true, "path", m.dir())
		}
		if last = os.Rename(tree, m.dir()); last == nil {
			if rt, ok := m.ready(); ok {
				return rt, nil
			}
			return Runtime{}, errors.New("files disappeared right after the install; a security product may have removed them")
		}
	}
	return Runtime{}, last
}
