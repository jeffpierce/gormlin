package seam

import (
	"context"
	"time"
)

const (
	SchemaTeamsRead           = "gormlin.teams.read.v1"
	SchemaTeamsSend           = "gormlin.teams.send.v1"
	SchemaTeamsMarkRead       = "gormlin.teams.mark-read.v1"
	SchemaTeamsRecover        = "gormlin.teams.recover.v1"
	SchemaTeamsProjection     = "gormlin.teams.projection.v1"
	SchemaTeamsChannelsList   = "gormlin.teams.channels.list.v1"
	SchemaTeamsChannelsManage = "gormlin.teams.channels.manage.v1"
)

type TeamsChannelKind string

const (
	TeamsChannelBroadcast TeamsChannelKind = "broadcast"
	TeamsChannelAgent     TeamsChannelKind = "agent"
	TeamsChannelTeam      TeamsChannelKind = "team"
)

// TeamsDeliveryState is a message or delivery state; "partial" is a message
// state only (some deliveries completed and some failed).
type TeamsDeliveryState string

const (
	TeamsDeliveryPending     TeamsDeliveryState = "pending"
	TeamsDeliveryAccepted    TeamsDeliveryState = "accepted"
	TeamsDeliveryCompleted   TeamsDeliveryState = "completed"
	TeamsDeliveryFailed      TeamsDeliveryState = "failed"
	TeamsDeliveryInterrupted TeamsDeliveryState = "interrupted"
	TeamsDeliveryHeld        TeamsDeliveryState = "held"
	TeamsDeliveryPartial     TeamsDeliveryState = "partial"
)

type TeamsMemberStatus string

const (
	TeamsMemberAvailable      TeamsMemberStatus = "available"
	TeamsMemberWorking        TeamsMemberStatus = "working"
	TeamsMemberHeld           TeamsMemberStatus = "held"
	TeamsMemberNeedsAttention TeamsMemberStatus = "needs_attention"
	TeamsMemberUnavailable    TeamsMemberStatus = "unavailable"
)

type TeamsChannelState string

const (
	TeamsChannelActive   TeamsChannelState = "active"
	TeamsChannelArchived TeamsChannelState = "archived"
)

type TeamsChannelAction string

const (
	TeamsChannelCreate    TeamsChannelAction = "create"
	TeamsChannelRename    TeamsChannelAction = "rename"
	TeamsChannelArchive   TeamsChannelAction = "archive"
	TeamsChannelUnarchive TeamsChannelAction = "unarchive"
	TeamsChannelAssign    TeamsChannelAction = "assign"
	TeamsChannelRemove    TeamsChannelAction = "remove"
)

type TeamsChannelDisposition string

const (
	TeamsDispositionCreated    TeamsChannelDisposition = "created"
	TeamsDispositionRenamed    TeamsChannelDisposition = "renamed"
	TeamsDispositionArchived   TeamsChannelDisposition = "archived"
	TeamsDispositionUnarchived TeamsChannelDisposition = "unarchived"
	TeamsDispositionAssigned   TeamsChannelDisposition = "assigned"
	TeamsDispositionRemoved    TeamsChannelDisposition = "removed"
	TeamsDispositionUnchanged  TeamsChannelDisposition = "unchanged"
)

type TeamsReadQuery struct {
	Endpoint       SurfaceEndpoint  `json:"-"`
	Channel        TeamsChannelKind `json:"channel"`
	TargetAgentID  string           `json:"target_agent_id,omitempty"`
	ChannelID      string           `json:"channel_id,omitempty"`
	BeforeSequence int64            `json:"before_sequence,omitempty"`
	AfterSequence  int64            `json:"after_sequence"`
	Limit          int              `json:"limit"`
}

type TeamsSendCommand struct {
	Endpoint      SurfaceEndpoint  `json:"-"`
	CommandID     OpaqueID         `json:"command_id"`
	Channel       TeamsChannelKind `json:"channel"`
	TargetAgentID string           `json:"target_agent_id,omitempty"`
	ChannelID     string           `json:"channel_id,omitempty"`
	Body          string           `json:"body"`
	// Accepted for older clients but ignored: the current recipient directory
	// is resolved by the host before admission.
	ExpectedDirectoryRevision uint64            `json:"expected_directory_revision,omitempty"`
	RouteModel                *RouteModelIntent `json:"route_model,omitempty"`
}

type TeamsMarkReadCommand struct {
	Endpoint         SurfaceEndpoint  `json:"-"`
	Channel          TeamsChannelKind `json:"channel"`
	TargetAgentID    string           `json:"target_agent_id,omitempty"`
	ChannelID        string           `json:"channel_id,omitempty"`
	Sequence         int64            `json:"sequence"`
	ActivitySequence int64            `json:"activity_sequence,omitempty"`
}

type TeamsRecoverCommand struct {
	Endpoint SurfaceEndpoint `json:"-"`
	Limit    int             `json:"limit"`
}

type TeamsMember struct {
	StandingAgentID    string                   `json:"standing_agent_id"`
	DisplayName        string                   `json:"display_name"`
	DefinitionRevision uint64                   `json:"definition_revision"`
	Enabled            bool                     `json:"enabled"`
	Role               string                   `json:"role,omitempty"`
	Status             TeamsMemberStatus        `json:"status,omitempty"`
	StatusReason       string                   `json:"status_reason,omitempty"`
	TargetAvailable    bool                     `json:"target_available"`
	Unavailable        string                   `json:"unavailable,omitempty"`
	ObservedAt         time.Time                `json:"observed_at"`
	Runtime            *AgentRuntimeObservation `json:"runtime,omitempty"`
}

type TeamsMessage struct {
	Sequence      int64              `json:"sequence"`
	MessageID     string             `json:"message_id"`
	CommandID     string             `json:"command_id"`
	SenderID      string             `json:"sender_id"`
	Channel       TeamsChannelKind   `json:"channel"`
	TargetAgentID string             `json:"target_agent_id,omitempty"`
	ChannelID     string             `json:"channel_id,omitempty"`
	Body          string             `json:"body"`
	CreatedAt     time.Time          `json:"created_at"`
	State         TeamsDeliveryState `json:"state"`
}

type TeamsDelivery struct {
	ExecutionOutcome Outcome             `json:"execution_outcome,omitempty"`
	DeliveryID       string              `json:"delivery_id"`
	MessageID        string              `json:"message_id"`
	TargetAgentID    string              `json:"target_agent_id"`
	WorkOriginID     string              `json:"work_origin_id,omitempty"`
	State            TeamsDeliveryState  `json:"state"`
	OperationID      string              `json:"operation_id,omitempty"`
	ReceiptID        string              `json:"receipt_id,omitempty"`
	Error            string              `json:"error,omitempty"`
	CreatedAt        time.Time           `json:"created_at"`
	SettledAt        *time.Time          `json:"settled_at,omitempty"`
	Reply            *TeamsDeliveryReply `json:"reply,omitempty"`
}

type TeamsDeliveryReply struct {
	OperationID            string    `json:"operation_id"`
	ReceiptID              string    `json:"receipt_id"`
	ConversationID         string    `json:"conversation_id"`
	ConversationHeadID     string    `json:"conversation_head_id"`
	ConversationGeneration int       `json:"conversation_generation"`
	ObservedAt             time.Time `json:"observed_at"`
	Response               *Content  `json:"response,omitempty"`
}

type TeamsDiagnostics struct {
	ObservedAt            time.Time `json:"observed_at"`
	MessagesAdmitted      int64     `json:"messages_admitted"`
	PendingDeliveries     int64     `json:"pending_deliveries"`
	InterruptedDeliveries int64     `json:"interrupted_deliveries"`
	LastError             string    `json:"last_error,omitempty"`
}

type TeamsHistoryPage struct {
	OldestSequence int64 `json:"oldest_sequence"`
	NewestSequence int64 `json:"newest_sequence"`
	HasOlder       bool  `json:"has_older"`
	HasNewer       bool  `json:"has_newer"`
}

type TeamsActivitySummary struct {
	Channel                TeamsChannelKind `json:"channel"`
	TargetAgentID          string           `json:"target_agent_id,omitempty"`
	ChannelID              string           `json:"channel_id,omitempty"`
	UnreadCount            int64            `json:"unread_count"`
	ReadActivitySequence   int64            `json:"read_activity_sequence"`
	LatestActivitySequence int64            `json:"latest_activity_sequence"`
}

type TeamsDirectory struct {
	Revision uint64        `json:"revision"`
	Members  []TeamsMember `json:"members"`
}

type TeamsProjection struct {
	SchemaVersion     string                     `json:"schema_version"`
	Directory         TeamsDirectory             `json:"directory"`
	Messages          []TeamsMessage             `json:"messages"`
	History           TeamsHistoryPage           `json:"history"`
	Deliveries        map[string][]TeamsDelivery `json:"deliveries"`
	ReadSequence      int64                      `json:"read_sequence"`
	Channels          []TeamsActivitySummary     `json:"channels"`
	ActiveTeamChannel *TeamsNamedChannel         `json:"active_team_channel,omitempty"`
	ChannelMembers    []TeamsMember              `json:"channel_members,omitempty"`
	Diagnostics       TeamsDiagnostics           `json:"diagnostics"`
}

type TeamsSendReply struct {
	Projection TeamsProjection `json:"projection"`
}

type TeamsMarkReadReply struct {
	Applied          bool  `json:"applied"`
	Sequence         int64 `json:"sequence"`
	ActivitySequence int64 `json:"activity_sequence"`
}

type TeamsRecoverReply struct {
	Settled     int              `json:"settled"`
	Diagnostics TeamsDiagnostics `json:"diagnostics"`
}

type TeamsAuthority interface {
	Read(context.Context, SurfaceEndpoint, TeamsReadQuery) (TeamsProjection, error)
	Send(context.Context, SurfaceEndpoint, TeamsSendCommand) (TeamsSendReply, error)
	MarkRead(context.Context, SurfaceEndpoint, TeamsMarkReadCommand) (TeamsMarkReadReply, error)
	Recover(context.Context, SurfaceEndpoint, TeamsRecoverCommand) (TeamsRecoverReply, error)
}

type TeamsNamedChannel struct {
	ChannelID      string            `json:"channel_id"`
	Sequence       int64             `json:"sequence"`
	Name           string            `json:"name"`
	State          TeamsChannelState `json:"state"`
	Revision       int64             `json:"revision"`
	MemberAgentIDs []string          `json:"member_agent_ids"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

type TeamsChannelListQuery struct {
	Endpoint        SurfaceEndpoint `json:"-"`
	AfterSequence   int64           `json:"after_sequence,omitempty"`
	Limit           int             `json:"limit,omitempty"`
	IncludeArchived bool            `json:"include_archived,omitempty"`
}

type TeamsChannelList struct {
	Revision          int64               `json:"revision"`
	Channels          []TeamsNamedChannel `json:"channels"`
	HasMore           bool                `json:"has_more"`
	NextAfterSequence *int64              `json:"next_after_sequence,omitempty"`
}

type TeamsChannelCommand struct {
	Endpoint         SurfaceEndpoint    `json:"-"`
	CommandID        string             `json:"command_id"`
	Action           TeamsChannelAction `json:"action"`
	ChannelID        string             `json:"channel_id,omitempty"`
	ExpectedRevision int64              `json:"expected_revision,omitempty"`
	Name             string             `json:"name,omitempty"`
	StandingAgentID  string             `json:"standing_agent_id,omitempty"`
}

type TeamsChannelMutation struct {
	CommandID   string                  `json:"command_id"`
	Channel     TeamsNamedChannel       `json:"channel"`
	Disposition TeamsChannelDisposition `json:"disposition"`
}

type TeamsChannelManager interface {
	ListChannels(context.Context, SurfaceEndpoint, TeamsChannelListQuery) (TeamsChannelList, error)
	ManageChannel(context.Context, SurfaceEndpoint, TeamsChannelCommand) (TeamsChannelMutation, error)
}
