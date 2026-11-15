package extensions

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxCopyFiles = 20000
	maxCopyBytes = 512 << 20
	maxSlugRunes = 40
)

// loadBody is Chrome's own "Load unpacked". Its folder chooser is answered by
// the armed folder, and a load Chrome refuses comes back as a LoadError.
const loadBody = `async(cb)=>{
const r=await cb(chrome.developerPrivate,'loadUnpacked',{failQuietly:true,populateError:true});
return r||null}`

// InstallExtensionFolder copies the unpacked extension at folder into the data
// root and loads the copy. Only a definitely refused copy is removed; uncertain loads retain their resources.
func (a *Authority) InstallExtensionFolder(ctx context.Context, folder string) (seam.BrowserExtension, error) {
	a.installs.Lock()
	defer a.installs.Unlock()
	folder = filepath.Clean(folder)
	if info, err := os.Stat(filepath.Join(folder, "manifest.json")); err != nil || !info.Mode().IsRegular() {
		return seam.BrowserExtension{}, refused("This folder is not an extension: it has no manifest.json.")
	}
	m := a.readManifest(folder)
	dest, err := a.copyFolder(folder, slug(m.Name, filepath.Base(folder)))
	if err != nil {
		return seam.BrowserExtension{}, err
	}
	loaded, safeToRemove, err := a.loadCopy(ctx, dest)
	if err != nil {
		if !safeToRemove {
			a.log.Warn("extension load outcome uncertain", "module", string(seam.ModuleBrowser), "receipt", true, "copy", dest, "effect", "copy_preserved", "error", err)
			return seam.BrowserExtension{}, fmt.Errorf("Extension installation could not be confirmed; its copy was preserved at %s. Refresh the extensions list before retrying: %w", dest, err)
		}
		if rmErr := os.RemoveAll(dest); rmErr != nil {
			a.log.Warn("extension copy not removed", "effect", "orphan_folder_left_on_disk", "module", string(seam.ModuleBrowser),
				"copy", dest, "error", rmErr)
		}
		return seam.BrowserExtension{}, err
	}
	a.log.Info("extension installed", "module", string(seam.ModuleBrowser), "receipt", true,
		"id", loaded.ID, "name", loaded.Name, "version", loaded.Version, "copy", dest)
	return loaded, nil
}

// safeToRemove is true only before dispatch or after Chrome explicitly refuses.
func (a *Authority) loadCopy(ctx context.Context, dest string) (loaded seam.BrowserExtension, safeToRemove bool, err error) {
	release, err := a.control.ExtensionChooseFolder(ctx, dest)
	if err != nil {
		return loaded, true, err
	}
	defer release()
	raw, loadErr := a.control.ExtensionRun(ctx, loadBody)
	if loadErr == nil {
		var answer *struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(raw), &answer); err != nil {
			loadErr = fmt.Errorf("Chrome's answer to the load could not be read: %w", err)
		} else if answer != nil && answer.Error != "" {
			return loaded, true, refused(answer.Error)
		}
	}
	// A timeout may follow a committed load. Reconcile when the caller is still
	// live; a missing entry is not proof that an in-flight Chrome load cannot finish.
	if ctx.Err() != nil {
		return loaded, false, errors.Join(loadErr, ctx.Err())
	}
	entries, listErr := a.entries(ctx)
	if listErr != nil {
		return loaded, false, errors.Join(loadErr, listErr)
	}
	for _, e := range entries {
		if e.path != "" && sameExtensionPath(e.path, dest) {
			return e.ext, false, nil
		}
	}
	return loaded, false, errors.Join(loadErr, errors.New("Chrome does not yet list the extension"))
}

// copyFolder copies src to <managed>/<slug>-<8 hex> through a temp sibling and
// a rename, so a half copy is never a managed extension.
func (a *Authority) copyFolder(src, name string) (string, error) {
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", fmt.Errorf("choosing a name for the extension copy: %w", err)
	}
	dest := filepath.Join(a.managed, name+"-"+hex.EncodeToString(suffix[:]))
	temp := dest + ".tmp"
	if err := os.MkdirAll(a.managed, 0o700); err != nil {
		return "", fmt.Errorf("creating the extensions folder: %w", err)
	}
	files, bytes := 0, int64(0)
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(temp, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return refused(fmt.Sprintf("%s is not a plain file or folder, so it cannot be copied.", rel))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if files++; files > maxCopyFiles {
			return refused(fmt.Sprintf("This folder has more than %d files, too many for an extension.", maxCopyFiles))
		}
		if bytes += info.Size(); bytes > maxCopyBytes {
			return refused(fmt.Sprintf("This folder is larger than %d MiB, too large for an extension.", maxCopyBytes>>20))
		}
		return copyFile(path, target)
	})
	if err == nil {
		err = os.Rename(temp, dest)
	}
	if err != nil {
		if rmErr := os.RemoveAll(temp); rmErr != nil {
			a.log.Warn("extension temp copy not removed", "effect", "orphan_folder_left_on_disk", "module", string(seam.ModuleBrowser),
				"copy", temp, "error", rmErr)
		}
		return "", fmt.Errorf("copying the extension folder: %w", err)
	}
	return dest, nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := out.ReadFrom(in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// slug is the folder-name form of the extension's name: lower case letters and
// digits joined by single dashes. A localized (__MSG_) or empty manifest name
// uses the source folder's name instead.
func slug(name, fallback string) string {
	if name == "" || strings.HasPrefix(name, "__MSG_") {
		name = fallback
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
			if b.Len() >= maxSlugRunes {
				break
			}
		} else {
			dash = true
		}
	}
	if b.Len() == 0 {
		return "extension"
	}
	return b.String()
}

// Windows paths are case-insensitive; distinct case-sensitive paths elsewhere
// must not reconcile to an unrelated installed copy.
func sameExtensionPath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
