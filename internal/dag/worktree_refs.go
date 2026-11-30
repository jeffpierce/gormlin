package dag

import (
	"regexp"
	"strings"
)

var (
	commitIDPattern = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	branchRefPart   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
)

// safeCommit returns s when it is a full SHA-1 or SHA-256 commit ID.
func safeCommit(s string) (string, bool) {
	return s, commitIDPattern.MatchString(s)
}

// safeRef returns s when it is a plain branch ref (refs/heads/...) whose
// parts git accepts and that holds nothing else: no spaces, control
// characters, "..", or a part that starts with a dot or ends in ".lock".
func safeRef(s string) (string, bool) {
	rest, ok := strings.CutPrefix(s, "refs/heads/")
	if !ok || rest == "" || len(s) > 255 || strings.Contains(rest, "..") {
		return "", false
	}
	for _, part := range strings.Split(rest, "/") {
		if !branchRefPart.MatchString(part) || strings.HasSuffix(part, ".lock") {
			return "", false
		}
	}
	return s, true
}

// safeRefText is s when it is a valid branch ref, otherwise "malformed ref".
func safeRefText(s string) string {
	if r, ok := safeRef(s); ok {
		return r
	}
	return "malformed ref"
}

// tipText names a branch tip by its commit ID only: git's error text and
// anything that is not a commit ID stay out of the run file and the event.
func tipText(tip string, err error) string {
	switch {
	case err != nil:
		return "unreadable"
	case tip == "":
		return "branch no longer exists"
	}
	if c, ok := safeCommit(tip); ok {
		return c
	}
	return "malformed commit ID"
}
