package singleinstance

import "strings"

// OpenURLPrefix marks a payload that asks the running host to open a web page
// or local HTML file in a new Browser tab. It is what an OS "open this URL"
// request becomes when it is handed to the single-instance owner. The text
// after it is the raw target as the OS gave it; the owner validates it.
const OpenURLPrefix = "singleinstance:open-url:"

// MaxOpenTargetBytes is the longest target that fits one forwarded message.
const MaxOpenTargetBytes = maxPayloadBytes - len(OpenURLPrefix) - 1

// OpenURLPayload wraps target for forwarding. It reports false when the target
// is empty or too long for one bounded message.
func OpenURLPayload(target string) (string, bool) {
	if target == "" || len(target) > MaxOpenTargetBytes {
		return "", false
	}
	return OpenURLPrefix + target, true
}

// OpenURLTarget unwraps a payload made by OpenURLPayload.
func OpenURLTarget(payload string) (string, bool) {
	target, found := strings.CutPrefix(payload, OpenURLPrefix)
	return target, found && target != ""
}
