//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
#include "shim_download.h"
*/
import "C"

import (
	"errors"
	"log/slog"
)

// DownloadInfo carries one download's progress. Name is the suggested file
// name; Path is the saved location once the operator has chosen one. The
// source URL is never carried. Cancellable is true while the shim holds a
// cancel callback for this download.
type DownloadInfo struct {
	ID              uint32
	ReceivedBytes   int64
	TotalBytes      int64
	State           string
	InterruptReason int
	Cancellable     bool
	Paused          bool
	Name            string
	Path            string
}

// Download operations the shim runs on a tracked download's callback.
const (
	downloadOpCancel = iota
	downloadOpPause
	downloadOpResume
)

func (h *Host) controlDownload(id uint32, op int, verb string) error {
	return h.Do(func() error {
		if C.shim_download_control(C.uint(id), C.int(op)) == 0 {
			return errors.New("cef: download cannot be " + verb + " (finished, or not tracked)")
		}
		return nil
	})
}

// CancelDownload asks CEF to cancel an in-progress download by id. The shim
// table is touched only on the CEF thread, so the call runs through Do.
func (h *Host) CancelDownload(id uint32) error {
	return h.controlDownload(id, downloadOpCancel, "cancelled")
}

// PauseDownload asks CEF to pause an in-progress download by id.
func (h *Host) PauseDownload(id uint32) error {
	return h.controlDownload(id, downloadOpPause, "paused")
}

// ResumeDownload asks CEF to resume a paused download by id.
func (h *Host) ResumeDownload(id uint32) error {
	return h.controlDownload(id, downloadOpResume, "resumed")
}

func downloadState(state int64) string {
	switch state {
	case 0:
		return "awaiting_save_as"
	case 1:
		return "in_progress"
	case 2:
		return "complete"
	case 3:
		return "cancelled"
	case 4:
		return "interrupted"
	default:
		return rawCode("download_state", int(state))
	}
}

//export goCefDownloadEvent
func goCefDownloadEvent(handle C.int, downloadID C.uint, received C.longlong,
	total C.longlong, state C.int, interruptReason C.int, cancellable C.int, paused C.int,
	name *C.ushort, nameLen C.int, path *C.ushort, pathLen C.int) {
	if handle <= 0 {
		return
	}
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.download.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser)
		return
	}
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventDownload,
		Download: DownloadInfo{ID: uint32(downloadID), ReceivedBytes: int64(received),
			TotalBytes: int64(total), State: downloadState(int64(state)), InterruptReason: int(interruptReason),
			Cancellable: cancellable != 0, Paused: paused != 0, Name: decodeUTF16(name, nameLen), Path: decodeUTF16(path, pathLen)}})
}
