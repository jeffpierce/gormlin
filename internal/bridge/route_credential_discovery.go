package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Routing for contracts/catalog/credential-discovery.v1.md (query lane, no page
// input). The source-models command lane it used to share this file with now
// lives in route_source_models.go. Both stamp the principal here, never from the
// page.

func init() {
	schemaTable[KindQuery][seam.CredentialDiscoverySchema] = struct{}{}
	schemaTable[KindReply][seam.CredentialDiscoverySchema] = struct{}{}
}

// routeCredentialDiscovery admits the machine-fact read. The request carries no
// fields: the host owns the candidate table, so the page names no environment
// variable, file path, or endpoint.
func (r *Router) routeCredentialDiscovery(env Envelope, deps Deps, log *slog.Logger) {
	if deps.CredentialDiscovery == nil || !discoveryEndpointReady(deps) {
		r.replyError(env, seam.CodeRouteUnavailable, "Credential discovery is unavailable for this host endpoint.", log)
		return
	}
	if env.Kind != KindQuery {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Credential discovery accepts a query message.", log)
		return
	}
	var request seam.CredentialDiscoveryRequest
	if !decodeDiscovery(env.Payload, &request) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Credential discovery takes no request fields.", log)
		return
	}
	request.PrincipalID = deps.Endpoint.PrincipalID
	ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		snapshot, err := deps.CredentialDiscovery.Discover(ctx, request)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, seam.CredentialDiscoverySchema, env.CorrelationID, snapshot)
		r.post(kind, payload, env.CorrelationID)
		logDiscoveryReceipt(log, snapshot)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// logDiscoveryReceipt writes ONE required durable receipt per served read: how many
// candidate rows the host observed, and each row's source_id with the state it was
// observed in. It is a receipt (never filtered, available without --debug) because
// the question it answers — "did discovery actually run, and what did it see?" — is
// the question Jeff's r82 run could not answer: its logs held 141 page posts and no
// discovery line at all, since no --debug selection was active.
//
// PRESENCE ONLY. No credential value, length, prefix, or fingerprint reaches this
// line, and neither does an env var's value: env_name is a NAME the host owns, and
// only source_id and state are written here. The row count is bounded by
// seam.CredentialDiscoverySourceLimit, so the line cannot grow without bound.
func logDiscoveryReceipt(log *slog.Logger, snapshot seam.CredentialDiscoverySnapshot) {
	states := make([]string, 0, len(snapshot.Sources))
	for _, row := range snapshot.Sources {
		states = append(states, row.SourceID+"="+string(row.State))
	}
	log.Info("bridge: credential discovery receipt", "module", string(seam.ModuleBridge), "receipt", true,
		"schema", seam.CredentialDiscoverySchema, "sources", len(snapshot.Sources),
		"observed_at", snapshot.ObservedAt, "states", strings.Join(states, " "))
}

func discoveryEndpointReady(deps Deps) bool {
	return deps.Lanes != nil && deps.Endpoint != nil && deps.Endpoint.EndpointID != "" &&
		deps.Endpoint.PrincipalID != "" && deps.Endpoint.Generation >= 1
}

func decodeDiscovery(raw []byte, target any) bool {
	if len(raw) > 8192 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}
