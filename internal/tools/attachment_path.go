package tools

import "strings"

// AttachmentDigest parses only the exact host-issued virtual attachment path.
func AttachmentDigest(path string) (string, bool) {
	const prefix = "attachment:"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	digest := strings.TrimPrefix(path, prefix)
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
