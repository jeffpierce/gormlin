package teams

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) sendNamed(ctx context.Context, req MessageRequest) (SendReply, error) {
	directory, qualified, err := a.prepareSend(ctx, req)
	if err != nil {
		return SendReply{}, err
	}
	byID := assignedMembersByID(directory.Members)
	message, deliveries, err := a.store.admit(ctx, req, nil, func(message *Message, req *MessageRequest) ([]Recipient, error) {
		channel, err := a.store.activeChannelLocked(message.OwnerID, req.ChannelID)
		if err != nil {
			return nil, err
		}
		message.ChannelID, message.ChannelRevision = channel.ChannelID, channel.Revision
		req.WakeText = wakeText(channel.Name, "The operator", req.Body)
		return recipientsForAssigned(channel.MemberAgentIDs, byID, qualified), nil
	})
	if err != nil {
		if isPreAdmission(err) {
			return SendReply{}, preAdmission(err)
		}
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

func assignedMembersByID(members []Member) map[string]Member {
	byID := make(map[string]Member, len(members))
	for _, member := range members {
		byID[member.StandingAgentID] = member
	}
	return byID
}

func recipientsForAssigned(assigned []string, byID map[string]Member, choice seam.RouteModelCoordinate) []Recipient {
	recipients := make([]Recipient, 0, len(assigned))
	for _, id := range assigned {
		member, ok := byID[id]
		recipient := Recipient{AgentID: id}
		switch {
		case !ok:
			recipient.Unavailable = "assigned agent is not configured"
		case !member.Enabled:
			recipient.Unavailable = "assigned agent is disabled"
		case !memberTargetValid(member):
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
