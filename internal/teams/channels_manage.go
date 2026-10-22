package teams

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ManageChannel(ctx context.Context, principalID string, command ChannelCommand) (ChannelMutation, error) {
	if s == nil || s.ledger == nil || principalID == "" {
		return ChannelMutation{}, fmt.Errorf("teams: channel authority unavailable")
	}
	canonical, err := canonicalChannelCommand(command)
	if err != nil {
		return ChannelMutation{}, err
	}
	request, err := json.Marshal(canonical)
	if err != nil {
		return ChannelMutation{}, err
	}

	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return ChannelMutation{}, err
	}
	defer tx.Rollback()
	if replay, err := replayChannelCommand(ctx, tx, principalID, canonical.CommandID, string(request)); err != nil || replay != nil {
		if replay == nil {
			return ChannelMutation{}, err
		}
		if err := tx.Commit(); err != nil {
			return ChannelMutation{}, err
		}
		return *replay, nil
	}

	if _, err := tx.Exec(ctx, `INSERT OR IGNORE INTO teams_channel_catalog(principal_id) VALUES(?)`, principalID); err != nil {
		return ChannelMutation{}, err
	}
	var revision, nextSequence int64
	if err := tx.QueryRow(ctx, `SELECT revision,next_sequence FROM teams_channel_catalog WHERE principal_id=?`, principalID).Scan(&revision, &nextSequence); err != nil {
		return ChannelMutation{}, err
	}

	now := time.Now().UTC()
	var channel NamedChannel
	disposition := canonical.Action
	if canonical.Action == "create" {
		channel, err = createNamedChannel(ctx, tx, principalID, canonical.Name, nextSequence, now)
		if err != nil {
			return ChannelMutation{}, err
		}
		disposition = "created"
		revision++
		if _, err := tx.Exec(ctx, `UPDATE teams_channel_catalog SET revision=?,next_sequence=? WHERE principal_id=?`, revision, nextSequence+1, principalID); err != nil {
			return ChannelMutation{}, err
		}
	} else {
		channel, err = loadNamedChannel(ctx, tx, principalID, canonical.ChannelID)
		if err != nil {
			return ChannelMutation{}, err
		}
		channel, disposition, err = applyChannelCommand(ctx, tx, principalID, channel, canonical, now)
		if err != nil {
			return ChannelMutation{}, err
		}
		if disposition != "unchanged" {
			oldRevision := channel.Revision
			channel.Revision++
			channel.UpdatedAt = now
			if err := updateNamedChannel(ctx, tx, principalID, channel, oldRevision); err != nil {
				return ChannelMutation{}, err
			}
			revision++
			if _, err := tx.Exec(ctx, `UPDATE teams_channel_catalog SET revision=? WHERE principal_id=?`, revision, principalID); err != nil {
				return ChannelMutation{}, err
			}
		}
	}

	channel, err = loadNamedChannel(ctx, tx, principalID, channel.ChannelID)
	if err != nil {
		return ChannelMutation{}, err
	}
	result := ChannelMutation{CommandID: canonical.CommandID, Channel: channel, Disposition: disposition}
	encoded, err := json.Marshal(result)
	if err != nil {
		return ChannelMutation{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO teams_channel_commands(principal_id,command_id,request_json,result_json,created_at) VALUES(?,?,?,?,?)`, principalID, canonical.CommandID, string(request), string(encoded), stamp(now)); err != nil {
		return ChannelMutation{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChannelMutation{}, err
	}
	return result, nil
}

func replayChannelCommand(ctx context.Context, tx *ledger.WriteTx, principal, commandID, request string) (*ChannelMutation, error) {
	var oldRequest, oldResult string
	err := tx.QueryRow(ctx, `SELECT request_json,result_json FROM teams_channel_commands WHERE principal_id=? AND command_id=?`, principal, commandID).Scan(&oldRequest, &oldResult)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if oldRequest != request {
		return nil, ErrCommandConflict
	}
	var result ChannelMutation
	if err := json.Unmarshal([]byte(oldResult), &result); err != nil {
		return nil, err
	}
	if result.Disposition == "create" {
		var oldCommand canonicalCommand
		if err := json.Unmarshal([]byte(oldRequest), &oldCommand); err != nil {
			return nil, err
		}
		if oldCommand.Action == "create" && result.Channel.ChannelID != "" {
			result.Disposition = "created"
		}
	}
	result.Replayed = true
	return &result, nil
}

func createNamedChannel(ctx context.Context, tx *ledger.WriteTx, principal, name string, sequence int64, now time.Time) (NamedChannel, error) {
	channel := NamedChannel{
		ChannelID: string(seam.NewOpaqueID()), Sequence: sequence, Name: name,
		State: NamedChannelActive, Revision: 1, MemberAgentIDs: []string{}, CreatedAt: now, UpdatedAt: now,
	}
	_, err := tx.Exec(ctx, `INSERT INTO teams_channels(channel_id,principal_id,sequence,name,name_key,state,revision,created_at,updated_at) VALUES(?,?,?,?,?,'active',1,?,?)`,
		channel.ChannelID, principal, channel.Sequence, channel.Name, unicodeFoldKey(channel.Name), stamp(now), stamp(now))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return NamedChannel{}, ErrChannelConflict
		}
		return NamedChannel{}, err
	}
	return channel, nil
}

func applyChannelCommand(ctx context.Context, tx *ledger.WriteTx, principal string, channel NamedChannel, command canonicalCommand, now time.Time) (NamedChannel, string, error) {
	if command.Action == "archive" && channel.State == NamedChannelArchived {
		return channel, "unchanged", nil
	}
	switch command.Action {
	case "rename":
		if channel.State != NamedChannelActive {
			return NamedChannel{}, "", ErrChannelArchived
		}
		if channel.Name == command.Name {
			return channel, "unchanged", nil
		}
		channel.Name = command.Name
		return channel, "renamed", nil
	case "archive":
		channel.State = NamedChannelArchived
		return channel, "archived", nil
	case "assign":
		for _, id := range channel.MemberAgentIDs {
			if id == command.StandingAgentID {
				return channel, "unchanged", nil
			}
		}
		if channel.State != NamedChannelActive {
			return NamedChannel{}, "", ErrChannelArchived
		}
		if _, err := tx.Exec(ctx, `INSERT INTO teams_channel_members(principal_id,channel_id,standing_agent_id,added_at) VALUES(?,?,?,?)`, principal, channel.ChannelID, command.StandingAgentID, stamp(now)); err != nil {
			return NamedChannel{}, "", err
		}
		return channel, "assigned", nil
	case "remove":
		found := false
		for _, id := range channel.MemberAgentIDs {
			if id == command.StandingAgentID {
				found = true
				break
			}
		}
		if !found {
			return channel, "unchanged", nil
		}
		if channel.State != NamedChannelActive {
			return NamedChannel{}, "", ErrChannelArchived
		}
		if _, err := tx.Exec(ctx, `DELETE FROM teams_channel_members WHERE principal_id=? AND channel_id=? AND standing_agent_id=?`, principal, channel.ChannelID, command.StandingAgentID); err != nil {
			return NamedChannel{}, "", err
		}
		return channel, "removed", nil
	default:
		return NamedChannel{}, "", ErrChannelValidation
	}
}

func updateNamedChannel(ctx context.Context, tx *ledger.WriteTx, principal string, channel NamedChannel, previousRevision int64) error {
	_, err := tx.Exec(ctx, `UPDATE teams_channels SET name=?,name_key=?,state=?,revision=?,updated_at=? WHERE principal_id=? AND channel_id=? AND revision=?`,
		channel.Name, unicodeFoldKey(channel.Name), channel.State, channel.Revision, stamp(channel.UpdatedAt), principal, channel.ChannelID, previousRevision)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return ErrChannelConflict
		}
		return err
	}
	return nil
}
