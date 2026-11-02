//go:build windows || darwin || linux

package cef

/* typedef unsigned short cef_ushort; */
import "C"

import (
	"net/url"
	"strings"
)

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
		host.log.Info("cef.shell.attachment_download", "module", moduleBrowser,
			"receipt", true, "handle", int(handle), "cause", "owned_attachment",
			"result", "download_started")
	}
}
