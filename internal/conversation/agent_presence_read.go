package conversation

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadAgentPresencePage returns registration facts for one principal. The
// optional agent list is bounded so a host cannot turn this reader into an
// unbounded directory scan. Rows remain scoped to their exact host endpoint;
// multiple hosts are intentionally preserved.
func (s *Store) ReadAgentPresencePage(ctx context.Context, principal seam.OpaqueID, agents []seam.OpaqueID, cursor string, limit int) (out seam.AgentPresencePage, err error) {
	if principal == "" || !boundedIdentity(string(principal), 512) {
		return out, catalogError(seam.CodeProtocolUnqualified, "presence_principal_invalid", "A presence read requires a bounded principal identity.")
	}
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
	seen := make(map[seam.OpaqueID]struct{}, len(agents))
	for _, id := range agents {
		if id == "" || !boundedIdentity(string(id), 512) {
			return out, catalogError(seam.CodeProtocolUnqualified, "presence_agent_invalid", "The presence agent identity is invalid.")
		}
		if _, ok := seen[id]; ok {
			return out, catalogError(seam.CodeProtocolUnqualified, "presence_agent_duplicate", "The presence agent list contains a duplicate identity.")
		}
		seen[id] = struct{}{}
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Close()
	args := []any{string(principal)}
	where := `principal_id=? AND registration_id>?`
	args = append(args, cursor)
	if len(agents) > 0 {
		marks := make([]string, len(agents))
		for i, id := range agents {
			marks[i] = "?"
			args = append(args, string(id))
		}
		where += " AND standing_agent_id IN (" + strings.Join(marks, ",") + ")"
	}
	query := `SELECT p.registration_id,p.principal_id,p.standing_agent_id,p.route_id,p.route_revision,p.conversation_id,p.head_id,p.generation,p.endpoint_id,p.endpoint_generation,p.host_id,p.lease_revision,p.state,p.expires_at,p.renewed_at,p.withdrawn_at,p.created_at,CASE WHEN e.endpoint_id IS NULL OR e.endpoint_generation<>p.endpoint_generation OR e.principal_id<>p.principal_id OR e.host_id<>p.host_id OR e.closed<>0 THEN 1 ELSE 0 END FROM agent_presence_registrations p LEFT JOIN surface_endpoints e ON e.endpoint_id=p.endpoint_id WHERE ` + strings.Replace(where, "principal_id", "p.principal_id", 1) + ` ORDER BY p.registration_id LIMIT ?`
	args = append(args, limit+1)
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		v, closed, scanErr := scanPresence(rows)
		if scanErr != nil {
			return out, scanErr
		}
		v.ObservedAt = time.Now().UTC()
		if closed || (v.State == seam.PresenceRegistered && !v.ExpiresAt.After(v.ObservedAt)) {
			v.State = seam.PresenceExpiredUnknown
		}
		out.Registrations = append(out.Registrations, v)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	out.ObservedAt = time.Now().UTC()
	if len(out.Registrations) > limit {
		next := string(out.Registrations[limit-1].RegistrationID)
		out.Registrations = out.Registrations[:limit]
		out.NextCursor = &next
	}
	return out, nil
}

type presenceScanner interface{ Scan(...any) error }

// ReadAgentPresenceRegistration reads one host-owned registration without
// choosing among historical rows. A closed endpoint remains observable as
// expired_unknown; a different incarnation is an attachment mismatch.
func (s *Store) ReadAgentPresenceRegistration(ctx context.Context, endpoint seam.SurfaceEndpoint, id seam.OpaqueID) (seam.AgentPresenceView, error) {
	if endpoint.EndpointID == "" || endpoint.Generation <= 0 || endpoint.PrincipalID == "" || endpoint.HostID == "" || id == "" || !boundedIdentity(string(id), 512) {
		return seam.AgentPresenceView{}, catalogError(seam.CodeProtocolUnqualified, "presence_registration_invalid", "The exact endpoint and registration are required.")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.AgentPresenceView{}, err
	}
	defer tx.Close()
	if _, err = endpointStateTx(ctx, tx, endpoint); err != nil {
		return seam.AgentPresenceView{}, err
	}
	view, err := readPresenceTx(ctx, tx, id, endpoint.PrincipalID)
	if err != nil {
		return view, err
	}
	if view.Endpoint != endpoint {
		return seam.AgentPresenceView{}, catalogError(seam.CodeAttachmentStale, "presence_endpoint_mismatch", "The registration belongs to another host endpoint incarnation.")
	}
	return view, nil
}

func scanPresence(row presenceScanner) (v seam.AgentPresenceView, closed bool, err error) {
	var state, expires, renewed, created string
	var withdrawn sql.NullString
	var closedInt bool
	err = row.Scan(&v.RegistrationID, &v.PrincipalID, &v.StandingAgentID, &v.RouteID, &v.RouteRevision, &v.ConversationID, &v.HeadID, &v.Generation, &v.Endpoint.EndpointID, &v.Endpoint.Generation, &v.Endpoint.HostID, &v.LeaseRevision, &state, &expires, &renewed, &withdrawn, &created, &closedInt)
	if err != nil {
		return v, false, err
	}
	v.Endpoint.PrincipalID = v.PrincipalID
	v.State = seam.PresenceState(state)
	closed = closedInt
	v.ExpiresAt, err = parsePresenceTime(expires, "expires_at")
	if err != nil {
		return v, closed, err
	}
	v.RenewedAt, err = parsePresenceTime(renewed, "renewed_at")
	if err != nil {
		return v, closed, err
	}
	if withdrawn.Valid {
		t, parseErr := parsePresenceTime(withdrawn.String, "withdrawn_at")
		if parseErr != nil {
			return v, closed, parseErr
		}
		v.WithdrawnAt = &t
	}
	_, err = parsePresenceTime(created, "created_at")
	return v, closed, err
}

func parsePresenceTime(raw, field string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("conversation: invalid presence %s: %w", field, err)
	}
	return t, nil
}

var _ seam.AgentPresenceStore = (*Store)(nil)
