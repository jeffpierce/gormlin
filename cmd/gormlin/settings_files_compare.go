package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/filewatch"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// settingsFilesCompare holds the two settings files' last seen size and
// modification time. It belongs to the watch goroutine.
type settingsFilesCompare struct {
	overridePath, settingsPath string
	override, settings         fileStamp
	overrideChanged            *statewatch.Signal
	log                        *slog.Logger
}

// compare stats both files and reports a change only when one of them moved.
func (c *settingsFilesCompare) compare(cause string) {
	nextOverride, nextSettings := statFile(c.overridePath), statFile(c.settingsPath)
	overrideMoved, settingsMoved := !nextOverride.same(c.override), !nextSettings.same(c.settings)
	c.override, c.settings = nextOverride, nextSettings
	c.log.Debug("settings files compared", "module", "config", "cause", cause,
		"gormlin_json_changed", overrideMoved, "settings_json_changed", settingsMoved)
	if overrideMoved {
		c.log.Debug("settings file changed on disk", "module", "config", "file", "gormlin.json", "size", c.override.size, "exists", c.override.exists)
		c.overrideChanged.Raise()
	}
	if settingsMoved {
		c.log.Debug("settings file changed on disk", "module", "config", "file", settingsfile.Path, "size", c.settings.size, "exists", c.settings.exists)
	}
	noteSettingsFilesChecked(overrideMoved || settingsMoved)
}

// A save reports several changes (truncate, write, close; or create and
// rename). The files are compared once the folder has been quiet for
// settingsFilesSettle, so a save is not read half written, and at most
// settingsFilesSettleMax after the first change of a burst.
const (
	settingsFilesSettle    = 100 * time.Millisecond
	settingsFilesSettleMax = time.Second
)

// followNotifications compares the files once now, for an edit made while
// the watch was being set up, then after each burst of changes the watcher
// reports, until ctx ends (false) or the notification stops (true). The only
// timer is the end of a burst's settle.
func (c *settingsFilesCompare) followNotifications(ctx context.Context, w filewatch.Watcher) (stopped bool) {
	busy := &settingsFileFollowers.busy
	busy.Store(time.Now().UnixNano())
	c.compare("watch_started")
	busy.Store(0)
	var settle statewatch.Alarm
	defer settle.Stop()
	var first time.Time
	for {
		select {
		case <-ctx.Done():
			return false
		case <-w.Done():
			return true
		case <-w.Changes():
			now := time.Now()
			if first.IsZero() {
				first = now
				busy.Store(now.UnixNano())
			}
			at := now.Add(settingsFilesSettle)
			if limit := first.Add(settingsFilesSettleMax); at.After(limit) {
				at = limit
			}
			settle.At(at)
			continue
		case <-settle.C():
			settle.Fired()
		}
		c.compare("change_notification")
		first = time.Time{}
		busy.Store(0)
	}
}

// compareEachSecond is the fallback for a run without the notification.
func (c *settingsFilesCompare) compareEachSecond(ctx context.Context) {
	ticker := time.NewTicker(settingsFilesCheckInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		c.compare("each_second")
	}
}
