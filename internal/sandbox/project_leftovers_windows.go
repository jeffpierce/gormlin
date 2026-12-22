//go:build windows

package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/psec"
	"golang.org/x/sys/windows"
)

// Windows removes an environment's folder under LOCALAPPDATA\Packages when it
// closes, also after a crash. When it refuses to create one, the folder stays.
// Other programs make folders with the same kind of name, so Gormlin writes
// down the ones its own failed calls left and removes only those, at a later
// start, while they still hold no file.
const leftoversFile = "project-exec/failed-environments.json"

type leftover struct {
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
}

var (
	createMu  sync.Mutex
	sweepOnce sync.Once
)

// createEnvironment is psec.Create with that record.
func (c *Confiner) createEnvironment(spec psec.Spec, log *slog.Logger) (windows.Handle, error) {
	createMu.Lock()
	defer createMu.Unlock()
	packages := filepath.Join(os.Getenv("LOCALAPPDATA"), "Packages")
	sweepOnce.Do(func() { sweepLeftovers(c.DataRoot, packages, log) })
	before := environmentFolders(packages)
	env, err := psec.Create(spec)
	if err == nil {
		return env, nil
	}
	var left []leftover
	for _, folder := range environmentFolders(packages) {
		if !slices.Contains(before, folder) {
			left = append(left, folder)
		}
	}
	if len(left) > 0 {
		saved, readErr := readLeftovers(c.DataRoot)
		saveErr := errors.Join(readErr, writeLeftovers(c.DataRoot, append(saved, left...)))
		log.Warn("Windows left the folder of an environment it refused to create", "module", "sandbox", "receipt", true,
			"folders", left, "cause", err.Error(), "record_error", saveErr, "effect", "removed at a later Gormlin start if still empty")
	}
	return 0, err
}

func environmentFolders(packages string) (out []leftover) {
	found, _ := filepath.Glob(filepath.Join(packages, "sandbox.{*}"))
	for _, path := range found {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			out = append(out, leftover{Name: filepath.Base(path), Created: createdAt(info)})
		}
	}
	return out
}

func createdAt(info fs.FileInfo) time.Time {
	if data, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		return time.Unix(0, data.CreationTime.Nanoseconds()).UTC()
	}
	return time.Time{}
}

// sweepLeftovers removes the recorded folders that are still the same folder
// and still hold no file, and forgets those already gone.
func sweepLeftovers(dataRoot, packages string, log *slog.Logger) {
	recorded, err := readLeftovers(dataRoot)
	if err != nil {
		log.Warn("record of failed environments unreadable", "module", "sandbox", "cause", err.Error(), "effect", "their folders stay")
		return
	}
	if len(recorded) == 0 {
		return
	}
	var keep []leftover
	for _, entry := range recorded {
		path := filepath.Join(packages, entry.Name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) || err == nil && !createdAt(info).Equal(entry.Created) {
			continue
		}
		if err == nil && holdsFile(path) {
			err = errors.New("it holds a file now")
		}
		if err == nil {
			err = deleteContainerProfile(entry.Name)
		}
		if err != nil {
			keep = append(keep, entry)
		}
		log.Info("folder of a failed environment swept", "module", "sandbox", "receipt", true, "folder", path, "removed", err == nil, "cause", err)
	}
	if err := writeLeftovers(dataRoot, keep); err != nil {
		log.Warn("record of failed environments not saved", "module", "sandbox", "cause", err.Error())
	}
}

func holdsFile(root string) bool {
	return filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return errors.New("holds something else than folders")
		}
		return nil
	}) != nil
}

var procDeleteAppContainerProfile = windows.NewLazySystemDLL("userenv.dll").NewProc("DeleteAppContainerProfile")

func deleteContainerProfile(name string) error {
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if hr, _, _ := procDeleteAppContainerProfile.Call(uintptr(unsafe.Pointer(wide))); int32(hr) < 0 {
		return fmt.Errorf("DeleteAppContainerProfile: 0x%08X", uint32(hr))
	}
	return nil
}

func readLeftovers(dataRoot string) (out []leftover, err error) {
	raw, err := os.ReadFile(filepath.Join(dataRoot, leftoversFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(raw, &out)
}

func writeLeftovers(dataRoot string, entries []leftover) error {
	return writeRecord(dataRoot, leftoversFile, entries)
}
