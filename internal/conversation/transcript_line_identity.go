package conversation

import (
	"bytes"
	"encoding/json"
	"fmt"
)

func decodeTranscriptJSON(raw json.RawMessage, out *any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	return d.Decode(out)
}

// Entry time and generated assistant identity are assigned by the first write,
// not by retry invocation. All semantic payload and operation coordinates agree.
func sameTranscriptLine(a, b transcriptFileLine) bool {
	a.At = b.At
	if a.Kind == "message" && a.Message != nil && b.Message != nil {
		x, y := *a.Message, *b.Message
		x.CreatedAt = y.CreatedAt
		if x.Role == "assistant" || (a.OperationID == "" && b.OperationID == "") {
			x.MessageID = y.MessageID
		}
		if !sameTranscriptJSON(x.Content, y.Content) {
			return false
		}
		x.Content, y.Content = nil, nil
		a.Message, b.Message = &x, &y
	}
	if a.Kind == "result" {
		if !sameTranscriptJSON(a.Result, b.Result) {
			return false
		}
		a.Result, b.Result = nil, nil
	}
	x, err := json.Marshal(a)
	if err != nil {
		return false
	}
	y, err := json.Marshal(b)
	return err == nil && sameTranscriptJSON(x, y)
}

func operationMessageEntryID(conversationID, operationID string, generation int64, role string) string {
	return digestID(conversationID + "\x00message\x00" + operationID + "\x00" + fmt.Sprint(generation) + "\x00" + role)
}
