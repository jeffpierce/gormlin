package seam

import "time"

const (
	ChildResultSchema            = "gormlin.work.child-result.v1"
	ChildResultPublicationSchema = "gormlin.work.child-result-publication.v1"
	ChildResultEventSchema       = "gormlin.conversation.child-result.v1"
	ChildResultInputSchema       = "gormlin.work.child-result-input.v1"
	// ChildResultObservationSchema is the page query that reads one captured child result.
	ChildResultObservationSchema = "gormlin.conversation.child-result-observation.v1"
)

type ChildResultSource struct {
	Kind              string   `json:"kind"`
	OperationID       OpaqueID `json:"operation_id"`
	ReceiptID         OpaqueID `json:"receipt_id"`
	DecisionCommandID OpaqueID `json:"decision_command_id,omitempty"`
	RecoveryEventID   OpaqueID `json:"recovery_event_id,omitempty"`
}

type ChildResultCaptureCommand struct {
	CommandID         OpaqueID          `json:"command_id"`
	ProducerRevision  int64             `json:"producer_revision"`
	ChildWorkOriginID OpaqueID          `json:"child_work_origin_id"`
	Source            ChildResultSource `json:"source"`
}

type ChildResultObservation struct {
	SchemaVersion       string                 `json:"schema_version"`
	ResultID            OpaqueID               `json:"result_id"`
	ReceiptID           OpaqueID               `json:"receipt_id"`
	ResultSequence      int64                  `json:"result_sequence"`
	ChildWorkOriginID   OpaqueID               `json:"child_work_origin_id"`
	Producer            WorkProducerIdentity   `json:"producer"`
	Child               ConversationCoordinate `json:"child"`
	Parent              ConversationCoordinate `json:"parent"`
	Source              ChildResultSource      `json:"source"`
	InvocationID        OpaqueID               `json:"invocation_id,omitempty"`
	OriginalOperationID OpaqueID               `json:"original_operation_id,omitempty"`
	DecisionID          OpaqueID               `json:"decision_id,omitempty"`
	Outcome             Outcome                `json:"outcome"`
	Response            *Content               `json:"response,omitempty"`
	// ResponseKept is set when Response was cut down to the child's final
	// segment because the whole run is kept in the child's transcript: it says
	// where, and what the run held. A reader that needs the run reads it there.
	ResponseKept *ChildResponseKept `json:"response_kept,omitempty"`
	// FinalAssistantReport carries the exact host-qualified presentation source
	// from the canonical child result. Response remains the complete transcript.
	FinalAssistantReport  *AssistantReportReference `json:"final_assistant_report,omitempty"`
	FinalAssistantContent *Content                  `json:"final_assistant_content,omitempty"`
	Error                 *TypedError               `json:"error,omitempty"`
	Hold                  *Hold                     `json:"hold,omitempty"`
	SourceObservedAt      time.Time                 `json:"source_observed_at"`
	SourceDigest          string                    `json:"source_digest"`
	// CloseoutRolloverCommandID marks a completed result as the closeout of a
	// context rollover: a handoff, not the work origin's result. Optional;
	// results retained before it existed carry none and read as ordinary.
	CloseoutRolloverCommandID OpaqueID `json:"closeout_rollover_command_id,omitempty"`
	// TaskTurn is what this turn was to its Jobs task, decided when the result
	// was captured. An open turn is a handoff like a closeout: it ended without
	// the task being finished, so it is not the work origin's result. Optional;
	// results that are not a Jobs worker's, or are older, carry none.
	TaskTurn  *TaskTurn `json:"task_turn,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ChildResponseKept names the child transcript entry that holds a result's
// whole run (the assistant entry of OperationID in ConversationID) and counts
// what the run held, so delivery and fan-in can describe it without reading it.
type ChildResponseKept struct {
	ConversationID  OpaqueID `json:"conversation_id"`
	OperationID     OpaqueID `json:"operation_id"`
	Blocks          int      `json:"blocks"`
	ToolCalls       int      `json:"tool_calls"`
	ToolResults     int      `json:"tool_results"`
	ReasoningBlocks int      `json:"reasoning_blocks"`
	TextBlocks      int      `json:"text_blocks"`
	OtherBlocks     int      `json:"other_blocks"`
	Bytes           int      `json:"bytes"`
}

type PendingChildResultPage struct {
	Results         []ChildResultObservation `json:"results"`
	ThroughSequence int64                    `json:"through_sequence"`
	HasMore         bool                     `json:"has_more"`
}

type ChildResultPublishCommand struct {
	CommandID              OpaqueID               `json:"command_id"`
	ProducerRevision       int64                  `json:"producer_revision"`
	ResultID               OpaqueID               `json:"result_id"`
	Parent                 ConversationCoordinate `json:"parent"`
	Binding                WorkBindingIntent      `json:"binding"`
	RouteModel             *RouteModelCoordinate  `json:"route_model,omitempty"`
	ExpectedConfigRevision uint64                 `json:"expected_config_revision"`
	OriginalAttachment     *AttachmentCoordinate  `json:"-"`
}

type ChildResultPublication struct {
	SchemaVersion   string          `json:"schema_version"`
	CommandID       OpaqueID        `json:"command_id"`
	ReceiptID       OpaqueID        `json:"receipt_id"`
	ResultID        OpaqueID        `json:"result_id"`
	ResultReceiptID OpaqueID        `json:"result_receipt_id"`
	Wake            WakeAdmission   `json:"wake"`
	ResultFrame     FrameCoordinate `json:"result_frame"`
	CreatedAt       time.Time       `json:"created_at"`
}

type ChildResultEvent struct {
	SchemaVersion        string   `json:"schema_version"`
	PublicationReceiptID OpaqueID `json:"publication_receipt_id"`
	WakeWorkOriginID     OpaqueID `json:"wake_work_origin_id"`
	WakeOperationID      OpaqueID `json:"wake_operation_id"`
	// Observation is retained only for legacy full-payload frames.
	Observation     *ChildResultObservation `json:"observation,omitempty"`
	ResultReference *ChildResultReference   `json:"result_reference,omitempty"`
}

// ChildResultDisposition tells an owner's publication hook what the fan-in rule
// did with the result: Quiet is a no-text turn recorded without a wake because
// the child's own subagents, jobs or queued turns are still outstanding. The
// counts are those the rule read when it decided.
type ChildResultDisposition struct {
	Quiet       bool
	Reason      string
	Outstanding int
	Children    int
	Jobs        int
}

// ChildResultReference points to the immutable captured result in its child
// assignment. Frames never duplicate the potentially 16 MiB observation.
type ChildResultReference struct {
	ResultID          OpaqueID `json:"result_id"`
	ResultReceiptID   OpaqueID `json:"result_receipt_id"`
	ChildWorkOriginID OpaqueID `json:"child_work_origin_id"`
}
