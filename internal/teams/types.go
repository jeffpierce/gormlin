// Package teams owns the durable, principal-scoped collaboration channels
// shown by the Teams surface. DAG activity and conversation transcripts remain
// owned by their original domains; this package stores only Teams messages and
// delivery evidence.
package teams

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaVersion = "gormlin.teams.collaboration.v1"

type ChannelKind string

const (
	ChannelBroadcast ChannelKind = "broadcast"
	ChannelAgent     ChannelKind = "agent"
	ChannelTeam      ChannelKind = "team"
)

func (k ChannelKind) Valid() bool {
	return k == ChannelBroadcast || k == ChannelAgent || k == ChannelTeam
}

type DeliveryState string

const (
	DeliveryPending     DeliveryState = "pending"
	DeliveryAccepted    DeliveryState = "accepted"
	DeliveryCompleted   DeliveryState = "completed"
	DeliveryFailed      DeliveryState = "failed"
	DeliveryInterrupted DeliveryState = "interrupted"
	DeliveryHeld        DeliveryState = "held"
	// DeliveryPartial is a message state only: some deliveries completed and some failed.
	DeliveryPartial DeliveryState = "partial"
)

type Member struct {
	StandingAgentID    string
	DisplayName        string
	DefinitionRevision uint64
	Enabled            bool
	Role               string
	ObservedAt         time.Time
	Target             *DeliveryTarget
	Unavailable        string
}

// DeliveryTarget is captured from the current conversation and provider
// authorities. Its fields are never reconstructed from an agent label.
type DeliveryTarget struct {
	StandingAgentID        string
	ConversationID         string
	HeadID                 string
	Generation             int
	Binding                seam.BindingCoordinate
	RouteModel             *seam.RouteModelCoordinate
	ExpectedConfigRevision uint64
	// ExpectedBinding is the captured semantic binding identity when the
	// config authority exposed a billing lane for this coordinate.
	ExpectedBinding *seam.WorkBindingIntent
}

func (t DeliveryTarget) AdmissionBinding() (seam.WorkBindingIntent, bool) {
	if t.RouteModel != nil || t.ExpectedConfigRevision == 0 || t.ExpectedBinding == nil || !workBindingComplete(*t.ExpectedBinding) {
		return seam.WorkBindingIntent{}, false
	}
	return *t.ExpectedBinding, true
}

func (t DeliveryTarget) AdmissionRouteModel() (*seam.RouteModelCoordinate, bool) {
	if t.RouteModel == nil || !t.RouteModel.RouteModelIntent.Complete() ||
		!t.RouteModel.ProvenanceValid() || t.ExpectedConfigRevision != t.RouteModel.ConfigurationRevision ||
		t.Binding.ModelBindingID != "" || t.ExpectedBinding != nil {
		return nil, false
	}
	choice := *t.RouteModel
	return &choice, true
}

// AdmissionSelectionValid preserves exact legacy targets and admits new
// route/model coordinates without inventing model-binding IDs.
func (t DeliveryTarget) AdmissionSelectionValid() bool {
	if _, ok := t.AdmissionRouteModel(); ok {
		return true
	}
	_, ok := t.AdmissionBinding()
	return ok
}

func workBindingComplete(i seam.WorkBindingIntent) bool {
	return i.ModelBindingID != "" && i.AccountID != "" && i.RouteInstanceID != "" && i.RouteTypeID != "" && i.VendorModelID != "" && i.ExecutionMode.Valid() && i.CredentialReferenceID != "" && i.CredentialSourceID != "" && i.BillingLaneID != ""
}

// Valid qualifies the exact agent conversation destination. Provider selection
// is captured later, at send admission, and checked separately.
func (t DeliveryTarget) Valid() bool {
	return t.StandingAgentID != "" && t.ConversationID != "" && t.HeadID != "" && t.Generation >= 0
}

type DirectorySnapshot struct {
	Revision       uint64
	ConfigRevision uint64
	Members        []Member
}

type MessageRequest struct {
	CommandID     string
	SenderID      string
	Channel       ChannelKind
	TargetAgentID string
	ChannelID     string
	Body          string
	RouteModel    *seam.RouteModelIntent
	// OwnerID is the operator principal that owns the channel. Empty means
	// the sender is that principal. An agent's post names it here.
	OwnerID string
	// WakeText is what each recipient's wake carries. Empty means the body.
	WakeText string
}

type Message struct {
	Sequence        int64
	MessageID       string
	CommandID       string
	SenderID        string
	Channel         ChannelKind
	TargetAgentID   string
	ChannelID       string
	ChannelRevision int64
	Body            string
	CreatedAt       time.Time
	State           DeliveryState
	// OwnerID is the operator principal whose channel this was posted in; it
	// equals SenderID for the operator's own posts.
	OwnerID string
}

type HistoryPage struct {
	Messages       []Message
	OldestSequence int64
	NewestSequence int64
	HasOlder       bool
	HasNewer       bool
}

type ActivitySummary struct {
	Channel                ChannelKind
	TargetAgentID          string
	ChannelID              string
	ReadSequence           int64
	UnreadCount            int64
	ReadActivitySequence   int64
	LatestActivitySequence int64
}

type Delivery struct {
	DeliveryID         string
	MessageID          string
	TargetAgentID      string
	ConversationID     string
	Target             *DeliveryTarget
	WorkOriginID       string
	EnrollmentSequence int64
	ProducerRevision   int64
	OperationID        string
	ReceiptID          string
	State              DeliveryState
	ExecutionOutcome   seam.Outcome
	Error              string
	CreatedAt          time.Time
	SettledAt          *time.Time
	Reply              *DeliveryReply
}

type DeliveryReceipt struct {
	OperationID string
	ReceiptID   string
	State       DeliveryState
	ObservedAt  time.Time
	Error       string
}

type PendingDelivery struct {
	Message  Message
	Delivery Delivery
}

type Directory interface {
	Snapshot(context.Context) (DirectorySnapshot, error)
}

type Snapshot struct {
	SchemaVersion  string
	Directory      DirectorySnapshot
	Messages       []Message
	History        HistoryPage
	Deliveries     map[string][]Delivery
	ReadSequence   int64
	Activity       []ActivitySummary
	TeamChannel    *NamedChannel
	ChannelMembers []Member
}

type Diagnostics struct {
	ObservedAt            time.Time
	MessagesAdmitted      int64
	PendingDeliveries     int64
	InterruptedDeliveries int64
	LastError             string
}

var (
	ErrInvalidChannel    = errors.New("teams: channel kind or destination coordinates are invalid")
	ErrUnexpectedTarget  = errors.New("teams: broadcast cannot carry an agent target")
	ErrMissingTarget     = errors.New("teams: agent channel requires an exact target")
	ErrMemberMissing     = errors.New("teams: target agent is not an observed member")
	ErrTargetUnavailable = errors.New("teams: target coordinate is unavailable or stale")
	ErrStaleDirectory    = errors.New("teams: directory revision is stale")
	ErrNoRecipients      = errors.New("teams: destination has no recipients")
	ErrBodyTooLarge      = errors.New("teams: message body exceeds 8192 UTF-8 bytes")
	ErrCommandConflict   = errors.New("teams: command identity already names a different request")
	ErrChannelMissing    = errors.New("teams: named channel does not exist")
	ErrChannelArchived   = errors.New("teams: archived channel cannot accept a new message")
	ErrChannelRevision   = errors.New("teams: channel changed during admission")
	ErrChannelConflict   = errors.New("teams: channel name or command identity conflicts")
	ErrStaleChannel      = errors.New("teams: channel revision is stale")
	ErrChannelValidation = errors.New("teams: invalid channel command")
	ErrNotMember         = errors.New("teams: agent is not a member of this channel")
	ErrNoChainRoute      = errors.New("teams: no operator post has chosen a model for this channel in this run, so an agent post cannot wake anyone yet")
	ErrChainLimit        = errors.New("teams: the agent-to-agent limit for this channel is reached")
)
