package secretstore

import (
	"log/slog"
	"sort"
	"sync"
)

var (
	noticeMu sync.Mutex
	notices  = map[string]string{}
)

// NoteUnprotected records that subject (for example "provider key abc" or
// "MCP server x FOO") is held in plaintext because the store failed with
// cause. It logs credential.material.unprotected once per subject and cause
// and keeps the notice for Admin until ClearNotice.
func NoteUnprotected(subject string, cause error) {
	noticeMu.Lock()
	defer noticeMu.Unlock()
	text := cause.Error()
	if notices[subject] == text {
		return
	}
	notices[subject] = text
	slog.Default().Warn("credential.material.unprotected", "module", "credential", "subject", subject, "store", platformMethod, "cause", text, "effect", "secret kept in plaintext")
}

// ClearNotice drops subject's notice once it is protected or gone.
func ClearNotice(subject string) {
	noticeMu.Lock()
	delete(notices, subject)
	noticeMu.Unlock()
}

// Notices lists the Admin notices, one line per unprotected subject.
func Notices() []string {
	noticeMu.Lock()
	defer noticeMu.Unlock()
	out := make([]string, 0, len(notices))
	for subject, cause := range notices {
		out = append(out, subject+" is stored unprotected: "+platformMethod+" failed: "+cause)
	}
	sort.Strings(out)
	return out
}
