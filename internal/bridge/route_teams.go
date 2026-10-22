package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const teamsValidationCode seam.Code = "ERR-TEAMS-VALIDATION"

func init() {
	schemaTable[KindQuery][seam.SchemaTeamsRead] = struct{}{}
	schemaTable[KindQuery][seam.SchemaTeamsChannelsList] = struct{}{}
	for _, schema := range []string{seam.SchemaTeamsSend, seam.SchemaTeamsMarkRead, seam.SchemaTeamsRecover, seam.SchemaTeamsChannelsManage} {
		schemaTable[KindCommand][schema] = struct{}{}
	}
	for _, schema := range []string{seam.SchemaTeamsRead, seam.SchemaTeamsSend, seam.SchemaTeamsMarkRead, seam.SchemaTeamsRecover, seam.SchemaTeamsChannelsList, seam.SchemaTeamsChannelsManage} {
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeTeams(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Teams == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Teams authority is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		body, err := teamsRequest(ctx, env, deps)
		if err != nil {
			log.Warn("teams request rejected", "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable), "cause", err.Error())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func teamsRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	decode := func(target any) error {
		decoder := json.NewDecoder(bytes.NewReader(env.Payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(target); err != nil {
			return err
		}
		if err := decoder.Decode(&struct{}{}); err != io.EOF {
			return errors.New("request contains trailing JSON")
		}
		return nil
	}
	endpoint := *deps.Endpoint
	switch env.SchemaVersion {
	case seam.SchemaTeamsRead:
		var query seam.TeamsReadQuery
		if err := decode(&query); err != nil {
			return nil, err
		}
		query.Endpoint = endpoint
		if query.BeforeSequence < 0 || query.AfterSequence < 0 || (query.BeforeSequence != 0 && query.AfterSequence != 0) || query.Limit < 1 || query.Limit > 100 {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Teams history requires one non-negative cursor and a limit from 1 through 100."}
		}
		if !validTeamsDestination(query.Channel, query.TargetAgentID, query.ChannelID) {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Teams history target does not match its channel."}
		}
		return deps.Teams.Read(ctx, endpoint, query)
	case seam.SchemaTeamsSend:
		var command seam.TeamsSendCommand
		if err := decode(&command); err != nil {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Malformed Teams send command."}
		}
		command.Endpoint = endpoint
		if command.CommandID == "" || command.Body == "" {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Teams send requires command_id and body."}
		}
		if !validTeamsDestination(command.Channel, command.TargetAgentID, command.ChannelID) {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Teams send target does not match its channel."}
		}
		return deps.Teams.Send(ctx, endpoint, command)
	case seam.SchemaTeamsMarkRead:
		var command seam.TeamsMarkReadCommand
		if err := decode(&command); err != nil {
			return nil, err
		}
		command.Endpoint = endpoint
		if command.Sequence < 0 || command.ActivitySequence < 0 {
			return nil, errors.New("Teams read sequence must be non-negative")
		}
		if !validTeamsDestination(command.Channel, command.TargetAgentID, command.ChannelID) {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Teams read target does not match its channel."}
		}
		reply, err := deps.Teams.MarkRead(ctx, endpoint, command)
		if err != nil {
			return nil, err
		}
		return reply, nil
	case seam.SchemaTeamsRecover:
		var command seam.TeamsRecoverCommand
		if err := decode(&command); err != nil {
			return nil, err
		}
		command.Endpoint = endpoint
		return deps.Teams.Recover(ctx, endpoint, command)
	case seam.SchemaTeamsChannelsList:
		manager, ok := deps.Teams.(seam.TeamsChannelManager)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Teams channel management is unavailable."}
		}
		var query seam.TeamsChannelListQuery
		if err := decode(&query); err != nil {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Malformed Teams channel list query."}
		}
		query.Endpoint = endpoint
		return manager.ListChannels(ctx, endpoint, query)
	case seam.SchemaTeamsChannelsManage:
		manager, ok := deps.Teams.(seam.TeamsChannelManager)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Teams channel management is unavailable."}
		}
		var command seam.TeamsChannelCommand
		if err := decode(&command); err != nil {
			return nil, seam.TypedError{Code: teamsValidationCode, Message: "Malformed Teams channel command."}
		}
		command.Endpoint = endpoint
		return manager.ManageChannel(ctx, endpoint, command)
	default:
		return nil, errors.New("unsupported Teams schema")
	}
}

func validTeamsDestination(channel seam.TeamsChannelKind, targetAgentID, channelID string) bool {
	switch channel {
	case seam.TeamsChannelBroadcast:
		return targetAgentID == "" && channelID == ""
	case seam.TeamsChannelAgent:
		return targetAgentID != "" && channelID == ""
	case seam.TeamsChannelTeam:
		return targetAgentID == "" && channelID != ""
	default:
		return false
	}
}
