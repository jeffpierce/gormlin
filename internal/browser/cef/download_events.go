//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import "log/slog"

// DownloadInfo omits URL, suggested name and destination path.
type DownloadInfo struct {
	ID              uint32
	ReceivedBytes   int64
	TotalBytes      int64
	State           string
	InterruptReason int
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
		return "unknown"
	}
}

//export goCefDownloadEvent
func goCefDownloadEvent(handle C.int, downloadID C.uint, received C.longlong,
	total C.longlong, state C.int, interruptReason C.int) {
	if handle <= 0 {
		return
	}
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.download.no_active_host", "module", moduleBrowser)
		return
	}
	h.dispatchEvent(Event{Handle: Handle(handle), Kind: EventDownload,
		Download: DownloadInfo{ID: uint32(downloadID), ReceivedBytes: int64(received),
			TotalBytes: int64(total), State: downloadState(int64(state)), InterruptReason: int(interruptReason)}})
}
