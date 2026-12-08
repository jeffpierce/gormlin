package bridge

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Preserve the existing wire spellings and seam-owned aliases.
const (
	SchemaMessageSend        = seam.SchemaSendCommand
	SchemaMessageCancel      = seam.SchemaMessageCancel
	SchemaMessageAccepted    = seam.SchemaAccepted
	SchemaMessageStream      = seam.SchemaStreamEvent
	SchemaMessageResult      = seam.SchemaResult
	SchemaMessageError       = seam.SchemaErrorEvent
	SchemaTranscriptLoad     = seam.SchemaTranscriptLoad
	SchemaTranscriptLoadPage = seam.SchemaTranscriptLoadPage
	SchemaSendCommand        = SchemaMessageSend
	SchemaCancelCommand      = SchemaMessageCancel
	SchemaAccepted           = SchemaMessageAccepted
	SchemaStreamEvent        = SchemaMessageStream
	SchemaResult             = SchemaMessageResult
	SchemaErrorEvent         = SchemaMessageError
)

func registerMessageSchemas(table map[Kind]map[string]struct{}) {
	table[KindCommand][SchemaMessageSend] = struct{}{}
	table[KindCommand][SchemaMessageCancel] = struct{}{}
	table[KindEvent][SchemaMessageAccepted] = struct{}{}
	table[KindEvent][SchemaMessageStream] = struct{}{}
	table[KindEvent][SchemaMessageResult] = struct{}{}
	table[KindEvent][SchemaMessageError] = struct{}{}
	table[KindQuery][SchemaTranscriptLoad] = struct{}{}
	table[KindReply][SchemaTranscriptLoad] = struct{}{}
	table[KindQuery][SchemaTranscriptLoadPage] = struct{}{}
	table[KindReply][SchemaTranscriptLoadPage] = struct{}{}
	table[KindReply][SchemaMessageCancel] = struct{}{}
}
