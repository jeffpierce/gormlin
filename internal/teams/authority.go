package teams

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Authority struct {
	store             *Store
	directory         Directory
	log               *slog.Logger
	qualifyRouteModel func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError)
}

func (a *Authority) SetRouteModelChoiceReader(read func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError)) {
	if a != nil {
		a.qualifyRouteModel = read
	}
}

func (a *Authority) OpenProducer(ctx, lifetime context.Context, deliveryID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	if a == nil || a.store == nil {
		return nil, seam.WorkProducerIdentity{}, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.OpenProducer(ctx, lifetime, deliveryID)
}

func (a *Authority) OpenDeliveryProducer(ctx, lifetime context.Context, deliveryID seam.OpaqueID) (*conversation.WorkProducer, seam.WorkProducerIdentity, error) {
	return a.OpenProducer(ctx, lifetime, deliveryID)
}

func NewAuthority(store *Store, directory Directory, log *slog.Logger) *Authority {
	if log == nil {
		log = slog.Default()
	}
	return &Authority{store: store, directory: directory, log: log}
}

type SendReply struct {
	SchemaVersion     string
	Message           Message
	Deliveries        []Delivery
	DirectoryRevision uint64
}

func (a *Authority) Send(ctx context.Context, req MessageRequest) (SendReply, error) {
	if a == nil || a.store == nil || a.directory == nil {
		return SendReply{}, fmt.Errorf("teams: authority unavailable")
	}
	if !req.Channel.Valid() {
		return SendReply{}, preAdmission(ErrInvalidChannel)
	}
	if req.Channel == ChannelAgent && req.TargetAgentID == "" {
		return SendReply{}, preAdmission(ErrMissingTarget)
	}
	if req.Channel == ChannelBroadcast && req.TargetAgentID != "" {
		return SendReply{}, preAdmission(ErrUnexpectedTarget)
	}
	if req.Channel == ChannelTeam && (req.ChannelID == "" || req.TargetAgentID != "") || req.Channel != ChannelTeam && req.ChannelID != "" {
		return SendReply{}, preAdmission(ErrInvalidChannel)
	}
	if len([]byte(req.Body)) > 8192 {
		return SendReply{}, preAdmission(ErrBodyTooLarge)
	}
	if req.CommandID == "" {
		req.CommandID = newCommandID()
	} else if reply, found, err := a.store.replaySend(ctx, req); found || err != nil {
		return reply, err
	}
	if req.Channel == ChannelTeam {
		return a.sendNamed(ctx, req)
	}
	directory, qualified, err := a.prepareSend(ctx, req)
	if err != nil {
		return SendReply{}, err
	}
	if req.Channel == ChannelAgent {
		member, found := enabledMember(req.TargetAgentID, directory.Members)
		if !found {
			return SendReply{}, preAdmission(ErrMemberMissing)
		}
		if !memberTargetValid(member) {
			return SendReply{}, preAdmission(ErrTargetUnavailable)
		}
	}
	recipients := recipientsFor(req, directory.Members, qualified)
	if len(recipients) == 0 {
		return SendReply{}, preAdmission(ErrNoRecipients)
	}
	message, deliveries, err := a.store.Admit(ctx, req, recipients)
	if err != nil {
		if isPreAdmission(err) {
			return SendReply{}, preAdmission(err)
		}
		return SendReply{}, err
	}
	a.log.Info("teams message receipt", "message_id", message.MessageID, "channel", message.Channel, "state", message.State, "deliveries", len(deliveries))
	return SendReply{SchemaVersion: SchemaVersion, Message: message, Deliveries: deliveries, DirectoryRevision: directory.Revision}, nil
}

func recipientsFor(req MessageRequest, members []Member, choice seam.RouteModelCoordinate) []Recipient {
	var recipients []Recipient
	for _, member := range members {
		if !member.Enabled || (req.Channel == ChannelAgent && member.StandingAgentID != req.TargetAgentID) {
			continue
		}
		recipient := Recipient{AgentID: member.StandingAgentID, Unavailable: member.Unavailable}
		if memberTargetValid(member) {
			target := *member.Target
			target.RouteModel = &choice
			target.ExpectedConfigRevision = choice.ConfigurationRevision
			target.ExpectedBinding = nil
			target.Binding = seam.BindingCoordinate{}
			recipient.Target = &target
		}
		if recipient.Target == nil && recipient.Unavailable == "" {
			recipient.Unavailable = "target coordinate unavailable"
		}
		recipients = append(recipients, recipient)
	}
	return recipients
}

func routeModelSelected(choice seam.RouteModelIntent) bool {
	return !choice.IsPool() && choice.AccountID != "" && choice.RouteInstanceID != "" && choice.RouteTypeID != "" &&
		choice.BillingLaneID != "" && choice.VendorModelID != "" && choice.ExecutionMode.Valid()
}

func memberTargetValid(member Member) bool {
	return member.Target != nil && member.Target.Valid() && member.Target.StandingAgentID == member.StandingAgentID
}

// Prepare the provider and directory context without holding the Teams lock.
func (a *Authority) prepareSend(ctx context.Context, req MessageRequest) (DirectorySnapshot, seam.RouteModelCoordinate, error) {
	if req.RouteModel == nil || !routeModelSelected(*req.RouteModel) || a.qualifyRouteModel == nil {
		return DirectorySnapshot{}, seam.RouteModelCoordinate{}, preAdmission(ErrTargetUnavailable)
	}
	directory, err := a.directory.Snapshot(ctx)
	if err != nil {
		return DirectorySnapshot{}, seam.RouteModelCoordinate{}, err
	}
	choice, metadata, failure := a.qualifyRouteModel(ctx, seam.ConfigRevisionInt(int64(directory.ConfigRevision)), *req.RouteModel)
	if failure != nil {
		return DirectorySnapshot{}, seam.RouteModelCoordinate{}, preAdmission(failure)
	}
	if !seam.SameRouteModelSelection(choice.RouteModelIntent, *req.RouteModel) ||
		metadata.BillingLaneID != string(choice.BillingLaneID) {
		a.log.Warn("teams.send_route_mismatch", "command_id", req.CommandID, "channel", req.Channel,
			"account_id", req.RouteModel.AccountID, "route_instance_id", req.RouteModel.RouteInstanceID,
			"billing_lane_id", req.RouteModel.BillingLaneID, "cause", "qualified route does not match the selection or payer")
		return DirectorySnapshot{}, seam.RouteModelCoordinate{}, preAdmission(ErrTargetUnavailable)
	}
	if choice.ConfigurationRevision != directory.ConfigRevision {
		// Agents may have been disabled or lost their canonical route in the
		// intervening settings change. Resolve destinations again.
		refreshed, err := a.directory.Snapshot(ctx)
		if err != nil {
			a.log.Warn("teams.send_directory_refresh_failed", "command_id", req.CommandID,
				"directory_config_revision", directory.ConfigRevision, "qualified_config_revision", choice.ConfigurationRevision, "cause", err.Error())
			return DirectorySnapshot{}, seam.RouteModelCoordinate{}, err
		}
		a.log.Info("teams.send_directory_refreshed_for_route", "command_id", req.CommandID, "channel", req.Channel,
			"directory_config_revision", directory.ConfigRevision, "qualified_config_revision", choice.ConfigurationRevision,
			"refreshed_config_revision", refreshed.ConfigRevision, "account_id", choice.AccountID,
			"route_instance_id", choice.RouteInstanceID, "billing_lane_id", choice.BillingLaneID)
		directory = refreshed
	}
	return directory, choice, nil
}

func enabledMember(agentID string, members []Member) (Member, bool) {
	for _, member := range members {
		if member.Enabled && member.StandingAgentID == agentID {
			return member, true
		}
	}
	return Member{}, false
}

func (a *Authority) Read(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, before, after int64, limit int, channelIDs ...string) (Snapshot, error) {
	if a == nil || a.store == nil || a.directory == nil {
		return Snapshot{}, fmt.Errorf("teams: authority unavailable")
	}
	directory, err := a.directory.Snapshot(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	if _, err = a.store.ReconcilePending(ctx, 100); err != nil {
		return Snapshot{}, err
	}
	channelID := firstChannelID(channelIDs)
	var teamChannel *NamedChannel
	var channelMembers []Member
	if err := validateCoordinates(channel, targetAgentID, channelID, before, after, limit); err != nil {
		return Snapshot{}, err
	}
	if channel == ChannelTeam {
		loaded, loadErr := a.store.GetChannel(ctx, principalID, channelID)
		if loadErr != nil {
			return Snapshot{}, loadErr
		}
		teamChannel = &loaded
		byID := make(map[string]Member, len(directory.Members))
		for _, member := range directory.Members {
			byID[member.StandingAgentID] = member
		}
		for _, id := range loaded.MemberAgentIDs {
			member, ok := byID[id]
			if !ok {
				member = Member{StandingAgentID: id, DisplayName: id, Unavailable: "agent is not configured"}
			}
			channelMembers = append(channelMembers, member)
		}
	}
	page, activity, err := a.store.ListDestinationWithActivity(ctx, principalID, channel, targetAgentID, channelID, before, after, int64(limit), directory.Members)
	if err != nil {
		return Snapshot{}, err
	}
	deliveries := make(map[string][]Delivery, len(page.Messages))
	for _, message := range page.Messages {
		_, rows, loadErr := a.store.LoadByID(ctx, message.MessageID)
		if loadErr != nil {
			return Snapshot{}, loadErr
		}
		deliveries[message.MessageID] = rows
	}
	var readSequence int64
	for _, summary := range activity {
		if summary.Channel == channel && summary.TargetAgentID == targetAgentID && summary.ChannelID == channelID {
			readSequence = summary.ReadSequence
			break
		}
	}
	return Snapshot{SchemaVersion: SchemaVersion, Directory: directory, Messages: page.Messages, History: page, Deliveries: deliveries, ReadSequence: readSequence, Activity: activity, TeamChannel: teamChannel, ChannelMembers: channelMembers}, nil
}

func (a *Authority) MarkRead(ctx context.Context, principalID string, channel ChannelKind, targetAgentID string, sequence, activitySequence int64, channelIDs ...string) (MarkReadResult, error) {
	if a == nil || a.store == nil {
		return MarkReadResult{}, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.MarkReadBound(ctx, principalID, channel, targetAgentID, sequence, activitySequence, channelIDs...)
}

func (a *Authority) Diagnostics(ctx context.Context) (Diagnostics, error) {
	if a == nil || a.store == nil {
		return Diagnostics{}, fmt.Errorf("teams: authority unavailable")
	}
	return a.store.Diagnostics(ctx)
}

func newCommandID() string { return string(seam.NewOpaqueID()) }
