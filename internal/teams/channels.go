package teams

import (
	"context"
	"database/sql"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type NamedChannelState string

const (
	NamedChannelActive   NamedChannelState = "active"
	NamedChannelArchived NamedChannelState = "archived"
)

type NamedChannel struct {
	ChannelID      string
	Sequence       int64
	Name           string
	State          NamedChannelState
	Revision       int64
	MemberAgentIDs []string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (c NamedChannel) Wire() seam.TeamsNamedChannel {
	members := make([]string, len(c.MemberAgentIDs))
	copy(members, c.MemberAgentIDs)
	return seam.TeamsNamedChannel{
		ChannelID: c.ChannelID, Sequence: c.Sequence, Name: c.Name, State: string(c.State),
		Revision: c.Revision, MemberAgentIDs: members,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

type ChannelList struct {
	Revision          int64
	Channels          []NamedChannel
	HasMore           bool
	NextAfterSequence *int64
}

type ChannelCommand struct {
	CommandID        string
	Action           string
	ChannelID        string
	ExpectedRevision int64
	Name             string
	StandingAgentID  string
}

type ChannelMutation struct {
	CommandID   string
	Channel     NamedChannel
	Disposition string
	Replayed    bool
}

type canonicalCommand struct {
	CommandID        string `json:"command_id"`
	Action           string `json:"action"`
	ChannelID        string `json:"channel_id,omitempty"`
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
	Name             string `json:"name,omitempty"`
	StandingAgentID  string `json:"standing_agent_id,omitempty"`
}

func canonicalChannelCommand(command ChannelCommand) (canonicalCommand, error) {
	if command.CommandID == "" {
		return canonicalCommand{}, ErrChannelValidation
	}
	switch command.Action {
	case "create":
		if command.ChannelID != "" || command.ExpectedRevision != 0 || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
		command.Name = strings.TrimSpace(command.Name)
		if err := validateChannelName(command.Name); err != nil {
			return canonicalCommand{}, err
		}
	case "rename":
		if command.ChannelID == "" || command.ExpectedRevision < 1 || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
		command.Name = strings.TrimSpace(command.Name)
		if err := validateChannelName(command.Name); err != nil {
			return canonicalCommand{}, err
		}
	case "archive":
		if command.ChannelID == "" || command.ExpectedRevision < 1 || command.Name != "" || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
	case "assign", "remove":
		if command.ChannelID == "" || command.ExpectedRevision < 1 || command.Name != "" || command.StandingAgentID == "" {
			return canonicalCommand{}, ErrChannelValidation
		}
	default:
		return canonicalCommand{}, ErrChannelValidation
	}
	return canonicalCommand{
		CommandID: command.CommandID, Action: command.Action, ChannelID: command.ChannelID,
		ExpectedRevision: command.ExpectedRevision, Name: command.Name,
		StandingAgentID: command.StandingAgentID,
	}, nil
}

func validateChannelName(name string) error {
	if !utf8.ValidString(name) || name == "" || utf8.RuneCountInString(name) > 256 {
		return ErrChannelValidation
	}
	if unicodeFoldKey(name) == unicodeFoldKey("main") {
		return ErrChannelConflict
	}
	return nil
}

// unicodeFoldKey makes the active-name index Unicode case-insensitive.
func unicodeFoldKey(name string) string {
	var key strings.Builder
	for _, value := range name {
		minimum := value
		for folded := unicode.SimpleFold(value); folded != value; folded = unicode.SimpleFold(folded) {
			if folded < minimum {
				minimum = folded
			}
		}
		key.WriteRune(minimum)
	}
	return key.String()
}

func (s *Store) GetChannel(ctx context.Context, principalID, channelID string) (NamedChannel, error) {
	if s == nil || s.ledger == nil || principalID == "" || channelID == "" {
		return NamedChannel{}, ErrChannelMissing
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return NamedChannel{}, err
	}
	defer tx.Close()
	return loadNamedChannel(ctx, tx, principalID, channelID)
}

func (s *Store) ListChannels(ctx context.Context, principalID string, after int64, limit int, includeArchived bool) (ChannelList, error) {
	if s == nil || s.ledger == nil || principalID == "" || after < 0 {
		return ChannelList{}, ErrChannelValidation
	}
	if limit == 0 {
		limit = 100
	}
	if limit < 1 || limit > 100 {
		return ChannelList{}, ErrChannelValidation
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return ChannelList{}, err
	}
	defer tx.Close()

	var result ChannelList
	result.Channels = make([]NamedChannel, 0, limit)
	err = tx.QueryRow(ctx, `SELECT revision FROM teams_channel_catalog WHERE principal_id=?`, principalID).Scan(&result.Revision)
	if err != nil && err != sql.ErrNoRows {
		return ChannelList{}, err
	}
	state := "active"
	if includeArchived {
		state = ""
	}
	rows, err := tx.Query(ctx, `SELECT channel_id FROM teams_channels WHERE principal_id=? AND sequence>? AND (?='' OR state=?) ORDER BY sequence LIMIT ?`, principalID, after, state, state, limit+1)
	if err != nil {
		return ChannelList{}, err
	}
	ids := make([]string, 0, limit+1)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return ChannelList{}, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return ChannelList{}, err
	}
	rows.Close()
	if len(ids) > limit {
		result.HasMore = true
		ids = ids[:limit]
	}
	for _, id := range ids {
		channel, err := loadNamedChannel(ctx, tx, principalID, id)
		if err != nil {
			return ChannelList{}, err
		}
		result.Channels = append(result.Channels, channel)
	}
	if result.HasMore && len(result.Channels) > 0 {
		next := result.Channels[len(result.Channels)-1].Sequence
		result.NextAfterSequence = &next
	}
	return result, nil
}

type channelReader interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func listAllNamedChannelsTx(ctx context.Context, tx channelReader, principal string) ([]NamedChannel, error) {
	rows, err := tx.Query(ctx, `SELECT channel_id FROM teams_channels WHERE principal_id=? ORDER BY sequence`, principal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var channels []NamedChannel
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		channel, err := loadNamedChannel(ctx, tx, principal, id)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

func loadNamedChannel(ctx context.Context, tx channelReader, principal, id string) (NamedChannel, error) {
	var channel NamedChannel
	var state, created, updated string
	err := tx.QueryRow(ctx, `SELECT channel_id,sequence,name,state,revision,created_at,updated_at FROM teams_channels WHERE principal_id=? AND channel_id=?`, principal, id).
		Scan(&channel.ChannelID, &channel.Sequence, &channel.Name, &state, &channel.Revision, &created, &updated)
	if err != nil {
		if err == sql.ErrNoRows {
			return NamedChannel{}, ErrChannelMissing
		}
		return NamedChannel{}, err
	}
	channel.State = NamedChannelState(state)
	channel.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	channel.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	channel.MemberAgentIDs = make([]string, 0)
	rows, err := tx.Query(ctx, `SELECT standing_agent_id FROM teams_channel_members WHERE principal_id=? AND channel_id=? ORDER BY standing_agent_id`, principal, id)
	if err != nil {
		return NamedChannel{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var member string
		if err := rows.Scan(&member); err != nil {
			return NamedChannel{}, err
		}
		channel.MemberAgentIDs = append(channel.MemberAgentIDs, member)
	}
	return channel, rows.Err()
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
