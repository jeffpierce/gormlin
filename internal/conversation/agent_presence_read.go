package conversation

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func asTyped(err error, target *seam.TypedError) bool { return errors.As(err, target) }

// ReadAgentPresencePage returns registration facts. The
// optional agent list is bounded so a host cannot turn this reader into an
// unbounded directory scan. Rows remain scoped to their exact host endpoint;
// multiple hosts are intentionally preserved.
func (s *Store) ReadAgentPresencePage(ctx context.Context, principal seam.OpaqueID, agents []seam.OpaqueID, cursor string, limit int) (out seam.AgentPresencePage, err error) {
	if len(agents) > 128 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_agent_limit", "At most 128 standing-agent identities may be read at once.")
	}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 100 {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_page_limit", "Presence pages must contain between 1 and 100 registrations.")
	}
	if cursor != "" && !boundedIdentity(cursor, 512) {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_cursor_invalid", "The presence cursor is invalid.")
	}
	wanted := make(map[seam.OpaqueID]struct{}, len(agents))
	for _, id := range agents {
		if id == "" || !boundedIdentity(string(id), 512) {
			return out, catalogError(seam.CodeProtocolUnqualified, "presence_agent_invalid", "The presence agent identity is invalid.")
		}
		wanted[id] = struct{}{}
	}
	hub.mu.Lock()
	var rows []seam.AgentPresenceView
	for id, v := range hub.presence {
		if string(id) <= cursor {
			continue
		}
		if _, ok := wanted[v.StandingAgentID]; len(wanted) > 0 && !ok {
			continue
		}
		rows = append(rows, v)
	}
	hub.mu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].RegistrationID < rows[j].RegistrationID })
	if len(rows) > limit+1 {
		rows = rows[:limit+1]
	}
	for _, v := range rows {
		observed, observeErr := observePresence(ctx, v)
		if observeErr != nil {
			return out, observeErr
		}
		out.Registrations = append(out.Registrations, observed)
	}
	out.ObservedAt = time.Now().UTC()
	if len(out.Registrations) > limit {
		next := string(out.Registrations[limit-1].RegistrationID)
		out.Registrations = out.Registrations[:limit]
		out.NextCursor = &next
	}
	return out, nil
}

// ReadAgentPresenceRegistration reads one host-owned registration without
// choosing among historical rows. A closed endpoint remains observable as
// expired.
func (s *Store) ReadAgentPresenceRegistration(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (seam.AgentPresenceView, error) {
	return readPresenceTx(ctx, id)
}

var _ seam.AgentPresenceStore = (*Store)(nil)
