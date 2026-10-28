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
	Replayed          bool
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
	if req.CommandID != "" {
		message, deliveries, replayed, replayErr := a.store.LoadByCommandID(ctx, req.CommandID)
		if replayErr != nil {
			return SendReply{}, replayErr
		}
		if replayed {
			if message.SenderID != req.SenderID || message.Channel != req.Channel || message.TargetAgentID != req.TargetAgentID || message.ChannelID != req.ChannelID || message.Body != req.Body {
				return SendReply{}, preAdmission(ErrCommandConflict)
			}
			if !matchesRetainedRoute(req.RouteModel, deliveries) {
				return SendReply{}, preAdmission(ErrCommandConflict)
			}
			return SendReply{SchemaVersion: SchemaVersion, Message: message, Deliveries: deliveries, Replayed: true}, nil
		}
	}
	if req.CommandID == "" {
		req.CommandID = newCommandID()
	}
	if req.Channel == ChannelTeam {
		return a.sendNamed(ctx, req)
	}
	if req.RouteModel == nil || !routeModelSelected(*req.RouteModel) || a.qualifyRouteModel == nil {
		return SendReply{}, preAdmission(ErrTargetUnavailable)
	}
	// The picker revision is a preview, not an admission coordinate. Read the
	// current directory and route together, then freeze the qualified recipient
	// at admission.
	directory, err := a.directory.Snapshot(ctx)
	if err != nil {
		return SendReply{}, err
	}
	qualified, _, qualificationError := a.qualifyRouteModel(ctx, seam.ConfigRevisionInt(int64(directory.ConfigRevision)), *req.RouteModel)
	if qualificationError != nil {
		return SendReply{}, preAdmission(qualificationError)
	}
	if qualified.ConfigurationRevision != directory.ConfigRevision {
		return SendReply{}, fmt.Errorf("teams: configuration revision changed between directory read (%d) and route qualification (%d)", directory.ConfigRevision, qualified.ConfigurationRevision)
	}
	if req.Channel == ChannelAgent {
		member, found := enabledMember(req.TargetAgentID, directory.Members)
		if !found {
			return SendReply{}, preAdmission(ErrMemberMissing)
		}
		if member.Target == nil || !member.Target.Valid() {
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
	message, deliveries, err = a.store.LoadByID(ctx, message.MessageID)
	if err != nil {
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
		if member.Target != nil {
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
	return choice.AccountID != "" && choice.RouteInstanceID != "" && choice.RouteTypeID != "" &&
		choice.BillingLaneID != "" && choice.VendorModelID != "" && choice.ExecutionMode.Valid()
}

func matchesRetainedRoute(choice *seam.RouteModelIntent, deliveries []Delivery) bool {
	for _, delivery := range deliveries {
		if delivery.Target == nil {
			continue
		} // unavailable destination has no paid route
		if delivery.Target.RouteModel == nil {
			if choice != nil {
				return false
			}
			continue // historical binding delivery
		}
		if choice == nil || !sameRouteSelection(*choice, delivery.Target.RouteModel.RouteModelIntent) {
			return false
		}
	}
	return true
}

func sameRouteSelection(a, b seam.RouteModelIntent) bool {
	return a.AccountID == b.AccountID && a.RouteInstanceID == b.RouteInstanceID &&
		a.RouteTypeID == b.RouteTypeID && a.BillingLaneID == b.BillingLaneID &&
		a.VendorModelID == b.VendorModelID && a.ExecutionMode == b.ExecutionMode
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
