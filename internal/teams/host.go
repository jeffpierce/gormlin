package teams

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Host is the bridge-facing Teams authority. It stamps the live endpoint's
// principal and keeps wire projection separate from the durable domain types.
type Host struct {
	authority       *Authority
	currentEndpoint func() seam.SurfaceEndpoint
	runtimeReader   func(context.Context, seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string)
}

// SetRuntimeReader is configured before the host is published to the bridge.
func (h *Host) SetRuntimeReader(read func(context.Context, seam.OpaqueID) (*seam.AgentRuntimeObservation, string, string)) {
	h.runtimeReader = read
}

// OpenProducer is used by the common executor factory. The durable delivery,
// not this endpoint incarnation, owns the producer resource.
func (h *Host) OpenProducer(ctx, lifetime context.Context, deliveryID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if h == nil || h.authority == nil {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: authority unavailable")
	}
	return h.authority.OpenProducer(ctx, lifetime, deliveryID)
}

func (h *Host) OpenDeliveryProducer(ctx, lifetime context.Context, deliveryID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	return h.OpenProducer(ctx, lifetime, deliveryID)
}

func NewHost(authority *Authority, currentEndpoint func() seam.SurfaceEndpoint) *Host {
	return &Host{authority: authority, currentEndpoint: currentEndpoint}
}

func (h *Host) endpointOK(endpoint seam.SurfaceEndpoint) bool {
	if h == nil || h.authority == nil || endpoint.EndpointID == "" || endpoint.PrincipalID == "" || endpoint.HostID == "" || endpoint.Generation < 1 {
		return false
	}
	if h.currentEndpoint == nil {
		return true
	}
	current := h.currentEndpoint()
	return current.EndpointID == endpoint.EndpointID && current.PrincipalID == endpoint.PrincipalID && current.HostID == endpoint.HostID && current.Generation == endpoint.Generation
}

func (h *Host) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.TeamsReadQuery) (seam.TeamsProjection, error) {
	if !h.endpointOK(endpoint) {
		return seam.TeamsProjection{}, fmt.Errorf("teams: endpoint is stale or unqualified")
	}
	channel := ChannelKind(query.Channel)
	snapshot, err := h.authority.Read(ctx, string(endpoint.PrincipalID), channel, query.TargetAgentID, query.BeforeSequence, query.AfterSequence, query.Limit, query.ChannelID)
	if err != nil {
		return seam.TeamsProjection{}, err
	}
	return h.projection(ctx, endpoint.PrincipalID, channel, query.TargetAgentID, snapshot)
}

func (h *Host) Send(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.TeamsSendCommand) (seam.TeamsSendReply, error) {
	if !h.endpointOK(endpoint) {
		return seam.TeamsSendReply{}, fmt.Errorf("teams: endpoint is stale or unqualified")
	}
	reply, err := h.authority.Send(ctx, MessageRequest{CommandID: string(command.CommandID), SenderID: string(endpoint.PrincipalID), Channel: ChannelKind(command.Channel), TargetAgentID: command.TargetAgentID, ChannelID: command.ChannelID, Body: command.Body, RouteModel: command.RouteModel})
	if err != nil {
		return seam.TeamsSendReply{}, err
	}
	snapshot, readErr := h.authority.Read(ctx, string(endpoint.PrincipalID), ChannelKind(command.Channel), command.TargetAgentID, 0, 0, 100, command.ChannelID)
	if readErr != nil {
		// Admission is durable. Preserve the command identity for a retry rather
		// than returning a partial projection that conceals observation failure.
		return seam.TeamsSendReply{}, readErr
	}
	projection, readErr := h.projection(ctx, endpoint.PrincipalID, ChannelKind(command.Channel), command.TargetAgentID, snapshot)
	if readErr != nil {
		return seam.TeamsSendReply{}, readErr
	}
	return seam.TeamsSendReply{Projection: projection, Replayed: reply.Replayed}, nil
}

func (h *Host) MarkRead(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.TeamsMarkReadCommand) (seam.TeamsMarkReadReply, error) {
	if !h.endpointOK(endpoint) {
		return seam.TeamsMarkReadReply{}, fmt.Errorf("teams: endpoint is stale or unqualified")
	}
	result, err := h.authority.MarkRead(ctx, string(endpoint.PrincipalID), ChannelKind(command.Channel), command.TargetAgentID, command.Sequence, command.ActivitySequence, command.ChannelID)
	if err != nil {
		return seam.TeamsMarkReadReply{}, err
	}
	return seam.TeamsMarkReadReply{Applied: true, Sequence: result.Sequence, ActivitySequence: result.ActivitySequence}, nil
}

func (h *Host) Recover(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.TeamsRecoverCommand) (seam.TeamsRecoverReply, error) {
	if !h.endpointOK(endpoint) {
		return seam.TeamsRecoverReply{}, fmt.Errorf("teams: endpoint is stale or unqualified")
	}
	settled, err := h.authority.RecoverPending(ctx, command.Limit)
	if err != nil {
		return seam.TeamsRecoverReply{}, err
	}
	diagnostics, err := h.authority.Diagnostics(ctx)
	if err != nil {
		return seam.TeamsRecoverReply{}, err
	}
	return seam.TeamsRecoverReply{Settled: settled, Diagnostics: seam.TeamsDiagnostics{ObservedAt: diagnostics.ObservedAt, MessagesAdmitted: diagnostics.MessagesAdmitted, PendingDeliveries: diagnostics.PendingDeliveries, UncertainDeliveries: diagnostics.UncertainDeliveries, LastError: diagnostics.LastError}}, nil
}

func (h *Host) projection(ctx context.Context, principalID seam.OpaqueID, channel ChannelKind, target string, snapshot Snapshot) (seam.TeamsProjection, error) {
	var out seam.TeamsProjection
	out.SchemaVersion = SchemaVersion
	out.Directory.Revision = snapshot.Directory.Revision
	out.Directory.Members = make([]seam.TeamsMember, 0, len(snapshot.Directory.Members))
	for _, member := range snapshot.Directory.Members {
		out.Directory.Members = append(out.Directory.Members, h.projectMember(ctx, member))
	}
	if snapshot.TeamChannel != nil {
		wire := snapshot.TeamChannel.Wire()
		out.ActiveTeamChannel = &wire
		out.ChannelMembers = make([]seam.TeamsMember, 0, len(snapshot.ChannelMembers))
		for _, member := range snapshot.ChannelMembers {
			out.ChannelMembers = append(out.ChannelMembers, h.projectMember(ctx, member))
		}
	}
	out.Messages = make([]seam.TeamsMessage, 0, len(snapshot.Messages))
	out.Deliveries = make(map[string][]seam.TeamsDelivery, len(snapshot.Deliveries))
	for _, message := range snapshot.Messages {
		out.Messages = append(out.Messages, seam.TeamsMessage{Sequence: message.Sequence, MessageID: message.MessageID, CommandID: message.CommandID, SenderID: message.SenderID, Channel: string(message.Channel), TargetAgentID: message.TargetAgentID, ChannelID: message.ChannelID, Body: message.Body, CreatedAt: message.CreatedAt, State: string(message.State)})
		for _, delivery := range snapshot.Deliveries[message.MessageID] {
			out.Deliveries = appendDelivery(out.Deliveries, message.MessageID, delivery)
		}
	}
	diagnostics, err := h.authority.Diagnostics(ctx)
	if err != nil {
		return seam.TeamsProjection{}, err
	}
	out.ReadSequence = snapshot.ReadSequence
	for _, activity := range snapshot.Activity {
		out.Channels = append(out.Channels, seam.TeamsActivitySummary{Channel: seam.TeamsChannelKind(activity.Channel), TargetAgentID: activity.TargetAgentID, ChannelID: activity.ChannelID, UnreadCount: activity.UnreadCount, ReadActivitySequence: activity.ReadActivitySequence, LatestActivitySequence: activity.LatestActivitySequence})
	}
	out.History = seam.TeamsHistoryPage{OldestSequence: snapshot.History.OldestSequence, NewestSequence: snapshot.History.NewestSequence, HasOlder: snapshot.History.HasOlder, HasNewer: snapshot.History.HasNewer}
	out.Diagnostics = seam.TeamsDiagnostics{ObservedAt: diagnostics.ObservedAt, MessagesAdmitted: diagnostics.MessagesAdmitted, PendingDeliveries: diagnostics.PendingDeliveries, UncertainDeliveries: diagnostics.UncertainDeliveries, LastError: diagnostics.LastError}
	return out, nil
}

func (h *Host) projectMember(ctx context.Context, member Member) seam.TeamsMember {
	projected := seam.TeamsMember{StandingAgentID: member.StandingAgentID, DisplayName: member.DisplayName, DefinitionRevision: member.DefinitionRevision, Enabled: member.Enabled, Role: member.Role, Status: "unknown", StatusReason: member.Unavailable, TargetAvailable: member.Target != nil && member.Target.Valid(), Unavailable: member.Unavailable, ObservedAt: member.ObservedAt}
	if h.runtimeReader != nil {
		projected.Runtime, projected.Status, projected.StatusReason = h.runtimeReader(ctx, seam.OpaqueID(member.StandingAgentID))
		if !member.Enabled || !projected.TargetAvailable {
			projected.Status = "unknown"
			projected.StatusReason = member.Unavailable
			if !member.Enabled {
				projected.StatusReason = "This agent is disabled."
			}
		}
	}
	return projected
}

func appendDelivery(rows map[string][]seam.TeamsDelivery, messageID string, delivery Delivery) map[string][]seam.TeamsDelivery {
	if rows == nil {
		rows = make(map[string][]seam.TeamsDelivery)
	}
	var reply *seam.TeamsDeliveryReply
	if delivery.Reply != nil {
		reply = &seam.TeamsDeliveryReply{OperationID: delivery.Reply.OperationID, ReceiptID: delivery.Reply.ReceiptID, ConversationID: delivery.Reply.ConversationID, ConversationHeadID: delivery.Reply.HeadID, ConversationGeneration: delivery.Reply.Generation, ObservedAt: delivery.Reply.ObservedAt, Response: delivery.Reply.Response}
	}
	rows[messageID] = append(rows[messageID], seam.TeamsDelivery{ExecutionOutcome: delivery.ExecutionOutcome, DeliveryID: delivery.DeliveryID, MessageID: messageID, TargetAgentID: delivery.TargetAgentID, WorkOriginID: delivery.WorkOriginID, State: string(delivery.State), OperationID: delivery.OperationID, ReceiptID: delivery.ReceiptID, Error: delivery.Error, CreatedAt: delivery.CreatedAt, SettledAt: delivery.SettledAt, Reply: reply})
	return rows
}

var _ seam.TeamsAuthority = (*Host)(nil)
