//go:build windows || darwin || linux

package cef

/* typedef unsigned short cef_ushort; */
import "C"

import (
	"net/url"
	"strings"
	"time"
)

type attachmentIntentKey struct {
	handle Handle
	url    string
}

type attachmentIntent struct {
	expires time.Time
	count   int
}

const attachmentIntentLifetime = 30 * time.Second
const maxAttachmentIntents = 32

func IsOwnedObjectDownloadIntent(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "gormlin-objects" ||
		u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 4 || parts[0] != "sha256" || len(parts[1]) != 2 ||
		len(parts[2]) != 2 || len(parts[3]) != 64 || !lowerHex(parts[3]) ||
		parts[1] != parts[3][:2] || parts[2] != parts[3][2:4] {
		return false
	}
	download, _, valid := externalObjectDownload(u)
	return valid && download
}

//export goCefOwnedObjectDownloadIntent
func goCefOwnedObjectDownloadIntent(rawURL *C.cef_ushort, rawLen C.int) C.int {
	if rawURL == nil || rawLen <= 0 || rawLen > 4096 {
		return 0
	}
	if IsOwnedObjectDownloadIntent(decodeUTF16(rawURL, rawLen)) {
		return 1
	}
	return 0
}

//export goCefOwnedAttachmentDownloadIssued
func goCefOwnedAttachmentDownloadIssued(handle C.int, rawURL *C.cef_ushort, rawLen C.int) {
	if rawURL == nil || rawLen <= 0 || rawLen > 4096 {
		return
	}
	url := decodeUTF16(rawURL, rawLen)
	if !IsOwnedObjectDownloadIntent(url) {
		return
	}
	if host := getActiveHost(); host != nil {
		host.trackAttachmentIntent(Handle(handle), url)
		host.log.Info("cef.shell.attachment_download", "module", moduleBrowser,
			"receipt", true, "handle", int(handle), "cause", "owned_attachment",
			"result", "download_started")
	}
}

func (h *Host) trackAttachmentIntent(handle Handle, rawURL string) {
	if h == nil || handle <= 0 || !IsOwnedObjectDownloadIntent(rawURL) {
		return
	}
	h.attachmentMu.Lock()
	defer h.attachmentMu.Unlock()
	now := time.Now()
	h.pruneAttachmentIntents(now)
	if h.attachmentIntents == nil {
		h.attachmentIntents = make(map[attachmentIntentKey]attachmentIntent)
	}
	key := attachmentIntentKey{handle: handle, url: rawURL}
	if intent, exists := h.attachmentIntents[key]; exists {
		if h.pendingAttachmentIntentCount() >= maxAttachmentIntents {
			return
		}
		intent.expires = now.Add(attachmentIntentLifetime)
		intent.count++
		h.attachmentIntents[key] = intent
		return
	}
	if h.pendingAttachmentIntentCount() >= maxAttachmentIntents {
		var oldest attachmentIntentKey
		var earliest time.Time
		for candidate, intent := range h.attachmentIntents {
			if earliest.IsZero() || intent.expires.Before(earliest) {
				oldest, earliest = candidate, intent.expires
			}
		}
		delete(h.attachmentIntents, oldest)
	}
	h.attachmentIntents[key] = attachmentIntent{expires: now.Add(attachmentIntentLifetime), count: 1}
}

// ConsumeIssuedAttachmentAbort correlates a CEF abort with an issued download.
// The URL is held only in this bounded in-memory diagnostic correlation.
func (h *Host) ConsumeIssuedAttachmentAbort(handle Handle, rawURL string) bool {
	if h == nil || handle <= 0 || rawURL == "" {
		return false
	}
	h.attachmentMu.Lock()
	defer h.attachmentMu.Unlock()
	now := time.Now()
	h.pruneAttachmentIntents(now)
	key := attachmentIntentKey{handle: handle, url: rawURL}
	intent, ok := h.attachmentIntents[key]
	if !ok {
		return false
	}
	intent.count--
	if intent.count <= 0 {
		delete(h.attachmentIntents, key)
	} else {
		h.attachmentIntents[key] = intent
	}
	return true
}

func (h *Host) pendingAttachmentIntentCount() int {
	total := 0
	for _, intent := range h.attachmentIntents {
		total += intent.count
	}
	return total
}

func (h *Host) clearAttachmentIntents(handle Handle) {
	if h == nil {
		return
	}
	h.attachmentMu.Lock()
	defer h.attachmentMu.Unlock()
	for key := range h.attachmentIntents {
		if handle == 0 || key.handle == handle {
			delete(h.attachmentIntents, key)
		}
	}
}

func (h *Host) pruneAttachmentIntents(now time.Time) {
	for key, intent := range h.attachmentIntents {
		if !now.Before(intent.expires) {
			delete(h.attachmentIntents, key)
		}
	}
}
