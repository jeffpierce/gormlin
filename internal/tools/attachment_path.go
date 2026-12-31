package tools

import "strings"

const (
	AttachmentPrefix           = "attachment:"
	AttachmentReadDefaultBytes = 32768
	AttachmentReadMaxBytes     = 65536
)

// AttachmentDigest parses only the exact host-issued virtual attachment path.
func AttachmentDigest(path string) (string, bool) {
	if !strings.HasPrefix(path, AttachmentPrefix) {
		return "", false
	}
	digest := strings.TrimPrefix(path, AttachmentPrefix)
	if len(digest) != 64 {
		return "", false
	}
	for _, c := range digest {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return "", false
		}
	}
	return digest, true
}
