package conversation

import (
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MigrationVersion is the schema version owned by the conversation package.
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

var migrationSQL = []string{
	`CREATE TABLE conversations (
		conversation_id TEXT PRIMARY KEY,
		standing_agent_id TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE conversation_heads (
		conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		head_id TEXT NOT NULL,
		generation INTEGER NOT NULL,
		committed_at TEXT NOT NULL,
		message_id TEXT NULL,
		UNIQUE (conversation_id, generation)
	)`,
	`CREATE TABLE messages (
		message_id TEXT PRIMARY KEY,
		conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		generation INTEGER NOT NULL,
		role TEXT NOT NULL,
		content_json TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE TABLE operations (
		operation_id TEXT PRIMARY KEY,
		command_id TEXT NOT NULL UNIQUE,
		conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		message_id TEXT NULL,
		state TEXT NOT NULL,
		accepted_at TEXT NOT NULL,
		terminal_at TEXT NULL,
		config_revision INTEGER NOT NULL
	)`,
	`CREATE TABLE receipts (
		receipt_id TEXT PRIMARY KEY,
		operation_id TEXT NOT NULL REFERENCES operations(operation_id),
		receipt_json TEXT NOT NULL,
		outcome TEXT NOT NULL,
		created_at TEXT NOT NULL
	)`,
	`CREATE INDEX conversation_heads_conversation_idx
		ON conversation_heads (conversation_id)`,
	`CREATE INDEX messages_conversation_generation_idx
		ON messages (conversation_id, generation)`,
}

func init() {
	ledger.Register(ledger.Migration{
		Version: MigrationVersion,
		Name:    "conversation-core",
		SQL:     migrationSQL,
	})
}
