package conversation

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MigrationVersion is kept only until wave C removes the ledger; the
// conversation package no longer owns any migration.
const MigrationVersion = 2

// StandingAgentID is the stable identity of the standing main agent.
const StandingAgentID = "agent:prime:main"

// Message is the durable representation of one transcript message.
type Message struct {
	InboxItems           []seam.InboxItem
	MessageID            string
	OperationID          string
	Outcome              seam.Outcome
	ConversationID       string
	Generation           int64
	Role                 string
	Content              json.RawMessage
	CreatedAt            time.Time
	AcceptedAt           *time.Time
	WorkingTurns         *seam.WorkingTurnSequence
	Provenance           *seam.TranscriptProvenance
	AgentDefinition      *seam.AcceptedAgentDefinition
	FinalAssistantReport *seam.AssistantReportReference
	SentKeyframe         *string                 `json:"-"`
	HostPromptAppends    []seam.HostPromptAppend `json:"-"`
}

// Head is one committed conversation head.
type Head struct {
	ConversationID string
	HeadID         string
	Generation     int64
	CommittedAt    time.Time
	MessageID      string
}

// Standing identifies the standing agent's conversation and current head.
type Standing struct {
	StandingAgentID string
	ConversationID  string
	HeadID          string
	Generation      int64
}
