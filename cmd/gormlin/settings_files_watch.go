package main

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/filewatch"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// settingsFilesCheckInterval is how often the two settings files are compared
// in a run where the operating system's change notification on their folder
// could not be set up or stopped working. With the notification, nothing is
// compared until it reports a change.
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
// are called on the watch goroutine and must be short.
var settingsFileFollowers struct {
	mu   sync.Mutex
	next int
	list map[int]func()
	// checked is when the last comparison finished.
	checked atomic.Int64
	// live is set while the change notification watches the files; busy is
	// when the comparison now running began, zero when none is.
	live atomic.Bool
	busy atomic.Int64
}

// followSettingsFiles runs changed after each comparison that saw either
// settings file change, until stop is called.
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

// settingsFilesCheckedAt is the moment up to which every change to the files
// has reached the followers. While the change notification watches them and
// no change is being handled, that is now: a change would have been reported.
// While one is handled, it is when that handling began. Comparing once a
// second, it is when the last comparison finished.
func settingsFilesCheckedAt() time.Time {
	f := &settingsFileFollowers
	if f.live.Load() {
		if since := f.busy.Load(); since != 0 {
			return time.Unix(0, since)
		}
		return time.Now()
	}
	if at := f.checked.Load(); at != 0 {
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

// startSettingsFilesWatch reports hand edits of gormlin.json (overridePath)
// and settings.json beside it until ctx ends; done closes then, after the
// notification's handles are closed. On each notification the files' size
// and modification time are compared; overrideChanged is raised when
// gormlin.json's changed, and the followers run when either file's did.
func startSettingsFilesWatch(ctx context.Context, overridePath string, log *slog.Logger) (overrideChanged *statewatch.Signal, done <-chan struct{}) {
	overrideChanged = statewatch.NewSignal()
	finished := make(chan struct{})
	files := &settingsFilesCompare{overridePath: overridePath, log: log, overrideChanged: overrideChanged,
		settingsPath: filepath.Join(filepath.Dir(overridePath), settingsfile.Path)}
	files.override, files.settings = statFile(files.overridePath), statFile(files.settingsPath)
	noteSettingsFilesChecked(false)
	watcher, err := filewatch.Watch(files.overridePath, files.settingsPath)
	if err != nil {
		log.Warn("settings files change notification unavailable", "module", "config", "cause", err.Error(),
			"effect", "hand edits of gormlin.json and settings.json are found by comparing them once a second for this run")
		log.Info("settings files watch started", "module", "config", "receipt", true, "mode", "compare_each_second",
			"wakes_on", "a one-second os.Stat of gormlin.json and settings.json, because the folder's change notification could not be set up; a file is read only when its size or modification time changed")
	} else {
		settingsFileFollowers.live.Store(true)
		log.Info("settings files watch started", "module", "config", "receipt", true, "mode", "change_notification",
			"wakes_on", "the operating system's change notification on the folder holding gormlin.json and settings.json; a file is read only when its size or modification time changed")
	}
	go func() {
		defer close(finished)
		if watcher != nil {
			stopped := files.followNotifications(ctx, watcher)
			settingsFileFollowers.live.Store(false)
			_ = watcher.Close()
			if !stopped {
				return
			}
			log.Warn("settings files change notification stopped", "module", "config", "cause", watchStopCause(watcher.Err()),
				"effect", "hand edits of gormlin.json and settings.json are found by comparing them once a second for the rest of this run")
		}
		files.compareEachSecond(ctx)
	}()
	return overrideChanged, finished
}

func watchStopCause(err error) string {
	if err == nil {
		return "unknown"
	}
	return err.Error()
}
