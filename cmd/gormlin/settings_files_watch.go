package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// settingsFilesCheckInterval is the one remaining fixed-interval check in the
// host. gormlin.json and settings.json can be edited outside Gormlin, and
// without a new dependency there is no operating-system change notification
// here, so each check is one os.Stat of each file; nothing is read unless a
// size or modification time changed.
const settingsFilesCheckInterval = time.Second

type fileStamp struct {
	size   int64
	mod    time.Time
	exists bool
}

func (a fileStamp) same(b fileStamp) bool {
	return a.exists == b.exists && a.size == b.size && a.mod.Equal(b.mod)
}

func statFile(path string) fileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{size: info.Size(), mod: info.ModTime(), exists: true}
}

// settingsFileFollowers run when either settings file changed on disk. They
// are called on the check goroutine and must be short.
var settingsFileFollowers struct {
	mu      sync.Mutex
	next    int
	list    map[int]func()
	checked atomic.Int64
}

// followSettingsFiles runs changed after each check that saw either settings
// file change, until stop is called.
func followSettingsFiles(changed func()) (stop func()) {
	f := &settingsFileFollowers
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.list == nil {
		f.list = map[int]func(){}
	}
	f.next++
	id := f.next
	f.list[id] = changed
	return func() {
		f.mu.Lock()
		delete(f.list, id)
		f.mu.Unlock()
	}
}

// settingsFilesCheckedAt is when the last check finished: everything a
// follower holds reflects the files as they were then.
func settingsFilesCheckedAt() time.Time {
	if at := settingsFileFollowers.checked.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Time{}
}

func noteSettingsFilesChecked(changed bool) {
	f := &settingsFileFollowers
	if changed {
		f.mu.Lock()
		followers := make([]func(), 0, len(f.list))
		for _, fn := range f.list {
			followers = append(followers, fn)
		}
		f.mu.Unlock()
		for _, fn := range followers {
			fn()
		}
	}
	f.checked.Store(time.Now().UnixNano())
}

// startSettingsFilesWatch checks gormlin.json (overridePath) and settings.json
// beside it once a second until ctx ends; done closes then. overrideChanged is
// raised when gormlin.json's size or modification time changed; the followers
// run when either file's did.
func startSettingsFilesWatch(ctx context.Context, overridePath string, log *slog.Logger) (overrideChanged *statewatch.Signal, done <-chan struct{}) {
	overrideChanged = statewatch.NewSignal()
	finished := make(chan struct{})
	settingsPath := filepath.Join(filepath.Dir(overridePath), settingsfile.Path)
	override, settings := statFile(overridePath), statFile(settingsPath)
	noteSettingsFilesChecked(false)
	log.Info("settings files watch started", "module", "config", "receipt", true, "interval", settingsFilesCheckInterval.String(),
		"wakes_on", "a fixed one-second os.Stat of gormlin.json and settings.json (no file-change notification is available); a file is read only when its size or modification time changed")
	go func() {
		defer close(finished)
		ticker := time.NewTicker(settingsFilesCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			nextOverride, nextSettings := statFile(overridePath), statFile(settingsPath)
			overrideMoved, settingsMoved := !nextOverride.same(override), !nextSettings.same(settings)
			override, settings = nextOverride, nextSettings
			if overrideMoved {
				log.Debug("settings file changed on disk", "module", "config", "file", "gormlin.json", "size", override.size, "exists", override.exists)
				overrideChanged.Raise()
			}
			if settingsMoved {
				log.Debug("settings file changed on disk", "module", "config", "file", settingsfile.Path, "size", settings.size, "exists", settings.exists)
			}
			noteSettingsFilesChecked(overrideMoved || settingsMoved)
		}
	}()
	return overrideChanged, finished
}
