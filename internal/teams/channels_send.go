package teams

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) sendNamed(ctx context.Context, req MessageRequest) (SendReply, error) {
	if req.RouteModel == nil || !routeModelSelected(*req.RouteModel) || a.qualifyRouteModel == nil {
		return SendReply{}, preAdmission(ErrTargetUnavailable)
	}
	for attempt := 0; attempt < 4; attempt++ {
		channel, err := a.store.GetChannel(ctx, req.SenderID, req.ChannelID)
		if err != nil {
			return SendReply{}, preAdmission(err)
		}
		if channel.State != NamedChannelActive {
			return SendReply{}, preAdmission(ErrChannelArchived)
		}
		if len(channel.MemberAgentIDs) == 0 {
			return SendReply{}, preAdmission(ErrNoRecipients)
		}

		directory, err := a.directory.Snapshot(ctx)
		if err != nil {
			return SendReply{}, err
		}
		qualified, _, qualificationError := a.qualifyRouteModel(
			ctx, seam.ConfigRevisionInt(int64(directory.ConfigRevision)), *req.RouteModel,
		)
		if qualificationError != nil {
			return SendReply{}, preAdmission(qualificationError)
		}
		if qualified.ConfigurationRevision != directory.ConfigRevision {
			if attempt == 3 {
				return SendReply{}, fmt.Errorf("teams: configuration changed continuously during recipient resolution")
			}
			continue
		}

		recipients := recipientsForAssigned(channel.MemberAgentIDs, directory.Members, qualified)
		message, deliveries, err := a.store.AdmitChannelSnapshot(
			ctx, req, recipients, channel.Revision, channel.MemberAgentIDs,
		)
		if err == ErrStaleChannel {
			if attempt < 3 {
				continue
			}
			return SendReply{}, preAdmission(ErrChannelRevision)
		}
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
		a.log.Info("teams named-channel message receipt",
			"message_id", message.MessageID,
			"channel_id", message.ChannelID,
			"channel_revision", message.ChannelRevision,
			"state", message.State,
			"deliveries", len(deliveries),
		)
		return SendReply{
			SchemaVersion: SchemaVersion, Message: message, Deliveries: deliveries,
			DirectoryRevision: directory.Revision,
		}, nil
	}
	return SendReply{}, preAdmission(ErrChannelRevision)
}

func recipientsForAssigned(assigned []string, members []Member, choice seam.RouteModelCoordinate) []Recipient {
	byID := make(map[string]Member, len(members))
	for _, member := range members {
		byID[member.StandingAgentID] = member
	}

	recipients := make([]Recipient, 0, len(assigned))
	for _, id := range assigned {
		member, ok := byID[id]
		recipient := Recipient{AgentID: id}
		switch {
		case !ok:
			recipient.Unavailable = "assigned agent is not configured"
		case !member.Enabled:
			recipient.Unavailable = "assigned agent is disabled"
		case member.Target == nil || !member.Target.Valid():
			recipient.Unavailable = member.Unavailable
			if recipient.Unavailable == "" {
				recipient.Unavailable = "assigned agent target coordinate unavailable"
			}
		default:
			target := *member.Target
			target.RouteModel = &choice
			target.ExpectedConfigRevision = choice.ConfigurationRevision
			target.ExpectedBinding = nil
			target.Binding = seam.BindingCoordinate{}
			recipient.Target = &target
		}
		recipients = append(recipients, recipient)
	}
	return recipients
}
