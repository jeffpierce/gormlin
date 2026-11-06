package seam

// ChildResultDeliveryShape names the delivered payload shape so a reader of the
// parent's inbox item can tell a final-text-only delivery from the legacy full
// transcript delivery. The stored observation is never changed by this shape.
const ChildResultDeliveryShape = "final_text_only.v1"

// ChildResultInput is the parent model's input for a published child result:
// the JSON of this value, as the inbox item's one text block. It is the one
// definition of that payload: the host encodes it, and the operator's card
// decodes the item's Content with it when the item declares a child result.
type ChildResultInput struct {
	SchemaVersion string              `json:"schema_version"`
	Observation   ChildResultDelivery `json:"observation"`
}

// ChildResultDelivery is the parent-inbox view of an observation. The embedded
// observation is a copy whose Response carries only the child's final text.
type ChildResultDelivery struct {
	ChildResultObservation
	Transcript ChildTranscriptSummary `json:"transcript"`
	// QuietTurns folds the results this child recorded without a wake since
	// its last wake into this delivery as a count.
	QuietTurns *ChildQuietFold `json:"quiet_turns,omitempty"`
}

// ChildQuietFold is what the next waking delivery says about the quiet turns
// since the last wake: their count, not copies of them.
type ChildQuietFold struct {
	Count        int      `json:"count"`
	LastResultID OpaqueID `json:"last_result_id"`
	Note         string   `json:"note"`
}

// ChildTranscriptSummary is delivery-only. It tells the parent what the child
// produced, what was delivered, and where the full transcript still lives.
type ChildTranscriptSummary struct {
	Delivery           string                  `json:"delivery"`
	Elided             bool                    `json:"elided"`
	TranscriptBytes    int                     `json:"transcript_bytes"`
	Blocks             int                     `json:"transcript_blocks"`
	ToolCalls          int                     `json:"tool_calls"`
	ToolResults        int                     `json:"tool_results"`
	ReasoningBlocks    int                     `json:"reasoning_blocks"`
	TextBlocks         int                     `json:"text_blocks"`
	OtherBlocks        int                     `json:"other_blocks"`
	DeliveredBlocks    int                     `json:"delivered_blocks"`
	DeliveredBytes     int                     `json:"delivered_text_bytes"`
	FinalText          string                  `json:"final_text"`
	FinalTextTruncated bool                    `json:"final_text_truncated,omitempty"`
	FinalTextNote      string                  `json:"final_text_note,omitempty"`
	FullTranscript     ChildTranscriptLocation `json:"full_transcript"`
}

type ChildTranscriptLocation struct {
	ResultID            OpaqueID `json:"result_id"`
	ChildConversationID OpaqueID `json:"child_conversation_id"`
	HostQuerySchema     string   `json:"host_query_schema"`
	Note                string   `json:"note"`
}
