package teams

import (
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
		if command.ChannelID != "" || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
		command.Name = strings.TrimSpace(command.Name)
		if err := validateChannelName(command.Name); err != nil {
			return canonicalCommand{}, err
		}
	case "rename":
		if command.ChannelID == "" || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
		command.Name = strings.TrimSpace(command.Name)
		if err := validateChannelName(command.Name); err != nil {
			return canonicalCommand{}, err
		}
	case "archive":
		if command.ChannelID == "" || command.Name != "" || command.StandingAgentID != "" {
			return canonicalCommand{}, ErrChannelValidation
		}
	case "assign", "remove":
		if command.ChannelID == "" || command.Name != "" || command.StandingAgentID == "" {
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
