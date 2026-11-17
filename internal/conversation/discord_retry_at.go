package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// DiscordRetryAt is when the unresolved Discord delivery that blocks this
// binding may be sent again, when it waits on a rate limit; the zero time
// otherwise. The host arms its next look for that moment.
func (s *Store) DiscordRetryAt(endpoint seam.SurfaceEndpoint, destination seam.DiscordDestination) time.Time {
	unresolved, due := readDiscordUnresolved(endpoint, destination)
	if unresolved == nil || due || unresolved.Status != "pending" || !unresolved.NextAttemptAt.After(time.Now()) {
		return time.Time{}
	}
	return unresolved.NextAttemptAt
}
