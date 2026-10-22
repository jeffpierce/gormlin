package seam

import (
	"context"
	"time"
)

const (
	SchemaDiscordAdminRead       = "gormlin.discord.admin.read.v1"
	SchemaDiscordAdminApply      = "gormlin.discord.admin.apply.v1"
	SchemaDiscordDeliveryHistory = "gormlin.discord.delivery.history.v1"
	SchemaDiscordDeliveryReroute = "gormlin.discord.delivery.reroute.v1"
)

type DiscordAdminSettings struct {
	IntegrationID        OpaqueID  `json:"integration_id,omitempty"`
	Revision             uint64    `json:"revision"`
	Enabled              bool      `json:"enabled"`
	Configured           bool      `json:"configured"`
	OperatorID           string    `json:"operator_id"`
	DMChannelID          string    `json:"dm_channel_id"`
	BotID                string    `json:"bot_id,omitempty"`
	CredentialReference  OpaqueID  `json:"credential_reference_id,omitempty"`
	CredentialGeneration int64     `json:"credential_generation,omitempty"`
	BindingRevision      int64     `json:"binding_revision,omitempty"`
	ConnectionState      string    `json:"connection_state"`
	ObservedAt           time.Time `json:"observed_at,omitempty"`
	Cause                string    `json:"cause,omitempty"`
}

type DiscordAdminApply struct {
	CommandID         OpaqueID `json:"command_id"`
	ExpectedRevision  uint64   `json:"expected_revision"`
	Enabled           bool     `json:"enabled"`
	OperatorID        string   `json:"operator_id"`
	DMChannelID       string   `json:"dm_channel_id"`
	BotToken          string   `json:"bot_token,omitempty"`
	ReplaceCredential bool     `json:"replace_credential,omitempty"`
}

type DiscordAdminReceipt struct {
	CommandID            OpaqueID `json:"command_id"`
	Outcome              string   `json:"outcome"`
	Message              string   `json:"message"`
	Revision             uint64   `json:"revision"`
	CredentialReference  OpaqueID `json:"credential_reference_id,omitempty"`
	CredentialGeneration int64    `json:"credential_generation,omitempty"`
}

type DiscordAdminAuthority interface {
	ReadDiscordAdmin(context.Context, SurfaceEndpoint) (DiscordAdminSettings, error)
	ApplyDiscordAdmin(context.Context, SurfaceEndpoint, DiscordAdminApply) (DiscordAdminReceipt, error)
}

type DiscordRouteIntent struct {
	RemoteMessageID string `json:"remote_message_id,omitempty"`
	RemoteThreadID  string `json:"remote_thread_id,omitempty"`
}

type DiscordSourceEvent struct {
	IntegrationID OpaqueID            `json:"integration_id"`
	EventID       string              `json:"event_id"`
	BotID         string              `json:"bot_id"`
	OperatorID    string              `json:"operator_id"`
	DMChannelID   string              `json:"dm_channel_id"`
	BindingRev    int64               `json:"binding_revision"`
	ConfigRev     int64               `json:"config_revision"`
	SourceRef     string              `json:"source_ref,omitempty"`
	RouteIntent   *DiscordRouteIntent `json:"route_intent,omitempty"`
}

type DiscordInboxAdmission struct {
	Endpoint SurfaceEndpoint `json:"-"`
	Source   DiscordSourceEvent
	Content  Content
}

type DiscordInboxReceipt struct {
	Item         InboxItem
	Conversation ConversationCoordinate
	Attachment   ConversationAttachment
	Duplicate    bool
}

type DiscordInboxStore interface {
	SubmitDiscordInbox(context.Context, DiscordInboxAdmission) (DiscordInboxReceipt, error)
}

type DiscordDestination struct {
	IntegrationID OpaqueID `json:"integration_id"`
	BotID         string   `json:"bot_id"`
	OperatorID    string   `json:"operator_id"`
	DMChannelID   string   `json:"dm_channel_id"`
	BindingRev    int64    `json:"binding_revision"`
	ConfigRev     int64    `json:"config_revision"`
}

type DiscordRenderChunk struct {
	Ordinal     int                       `json:"ordinal"`
	Nonce       string                    `json:"nonce"`
	Content     string                    `json:"content"`
	Attachments []DiscordRenderAttachment `json:"attachments,omitempty"`
}

type DiscordRenderAttachment struct {
	URI       string `json:"uri"`
	Filename  string `json:"filename"`
	MediaType string `json:"media_type"`
	Size      int64  `json:"size"`
}

type DiscordDelivery struct {
	DeliveryID             OpaqueID             `json:"delivery_id"`
	EndpointID             OpaqueID             `json:"endpoint_id"`
	AttachmentID           OpaqueID             `json:"attachment_id"`
	ConversationID         OpaqueID             `json:"conversation_id"`
	FrameID                OpaqueID             `json:"frame_id"`
	Sequence               int64                `json:"sequence"`
	OperationID            OpaqueID             `json:"operation_id,omitempty"`
	Destination            DiscordDestination   `json:"destination"`
	ProjectionRev          int64                `json:"projection_revision"`
	ThroughSequence        int64                `json:"through_sequence"`
	Chunks                 []DiscordRenderChunk `json:"chunks"`
	RemoteMessageIDs       []string             `json:"remote_message_ids"`
	Status                 string               `json:"status"`
	AttemptID              OpaqueID             `json:"attempt_id,omitempty"`
	ObservedConfigRevision int64                `json:"observed_config_revision,omitempty"`
	CredentialGeneration   int64                `json:"credential_generation,omitempty"`
	NextAttemptAt          time.Time            `json:"next_attempt_at,omitempty"`
	AttemptedAt            time.Time            `json:"attempted_at,omitempty"`
	Cause                  string               `json:"cause,omitempty"`
	CreatedAt              time.Time            `json:"created_at,omitempty"`
	UpdatedAt              time.Time            `json:"updated_at,omitempty"`
}

type DiscordDeliveryHistoryQuery struct {
	BeforeDeliveryID OpaqueID `json:"before_delivery_id,omitempty"`
	Limit            int      `json:"limit,omitempty"`
}

type DiscordDeliveryAttemptReceipt struct {
	AttemptID              OpaqueID  `json:"attempt_id"`
	Status                 string    `json:"status"`
	ObservedConfigRevision int64     `json:"observed_config_revision"`
	CredentialGeneration   int64     `json:"credential_generation"`
	RemoteMessageIDs       []string  `json:"remote_message_ids"`
	Cause                  string    `json:"cause,omitempty"`
	StartedAt              time.Time `json:"started_at"`
	FinishedAt             time.Time `json:"finished_at,omitempty"`
}

type DiscordDeliveryHistoryItem struct {
	Delivery DiscordDelivery                 `json:"delivery"`
	Attempts []DiscordDeliveryAttemptReceipt `json:"attempts"`
}

type DiscordDeliveryHistoryPage struct {
	Items                []DiscordDeliveryHistoryItem `json:"items"`
	NextBeforeDeliveryID OpaqueID                     `json:"next_before_delivery_id,omitempty"`
}

type DiscordDeliveryReroute struct {
	CommandID  OpaqueID `json:"command_id"`
	DeliveryID OpaqueID `json:"delivery_id"`
}

type DiscordDeliveryOperator interface {
	ReadDiscordDeliveryHistory(context.Context, SurfaceEndpoint, DiscordDeliveryHistoryQuery) (DiscordDeliveryHistoryPage, error)
	RerouteDiscordDelivery(context.Context, SurfaceEndpoint, DiscordDeliveryReroute) (DiscordDelivery, error)
}

type DiscordDeliverySink interface {
	EnqueueDiscordFrames(context.Context, SurfaceEndpoint, DiscordDestination, int) ([]DiscordDelivery, error)
	RecordDiscordDelivery(context.Context, SurfaceEndpoint, DiscordDelivery) error
	RerouteDiscordDelivery(context.Context, SurfaceEndpoint, OpaqueID, DiscordDestination, OpaqueID) (DiscordDelivery, error)
	RecoverDiscordDeliveries(context.Context, SurfaceEndpoint) error
	ReadDiscordDeliveryHistory(context.Context, SurfaceEndpoint, DiscordDeliveryHistoryQuery) (DiscordDeliveryHistoryPage, error)
}
