package teams

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *Host) ListChannels(ctx context.Context, endpoint seam.SurfaceEndpoint, query seam.TeamsChannelListQuery) (seam.TeamsChannelList, error) {
	listed, err := h.authority.store.ListChannels(ctx, string(endpoint.PrincipalID), query.AfterSequence, query.Limit, query.IncludeArchived)
	if err != nil {
		return seam.TeamsChannelList{}, err
	}
	out := seam.TeamsChannelList{
		Revision: listed.Revision, HasMore: listed.HasMore, NextAfterSequence: listed.NextAfterSequence,
		Channels: make([]seam.TeamsNamedChannel, 0, len(listed.Channels)),
	}
	for _, channel := range listed.Channels {
		out.Channels = append(out.Channels, channel.Wire())
	}
	return out, nil
}

func (h *Host) ManageChannel(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.TeamsChannelCommand) (seam.TeamsChannelMutation, error) {
	result, err := h.authority.store.ManageChannel(ctx, string(endpoint.PrincipalID), ChannelCommand{
		CommandID: command.CommandID, Action: string(command.Action), ChannelID: command.ChannelID,
		ExpectedRevision: command.ExpectedRevision, Name: command.Name, StandingAgentID: command.StandingAgentID,
	})
	if err != nil {
		// Only these domain refusals are known to precede a commit. Storage,
		// timeout and interrupted commit outcomes retain the exact pending command.
		if errors.Is(err, ErrChannelValidation) || errors.Is(err, ErrChannelConflict) ||
			errors.Is(err, ErrChannelMissing) || errors.Is(err, ErrChannelArchived) || errors.Is(err, ErrCommandConflict) {
			return seam.TeamsChannelMutation{}, preAdmission(err)
		}
		return seam.TeamsChannelMutation{}, err
	}
	return seam.TeamsChannelMutation{
		CommandID: result.CommandID, Channel: result.Channel.Wire(), Disposition: seam.TeamsChannelDisposition(result.Disposition),
	}, nil
}

var _ seam.TeamsChannelManager = (*Host)(nil)
