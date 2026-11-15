package appserver

import (
	"encoding/json"
	"errors"
)

var errReplyShape = errors.New("appserver: reply must contain exactly one valid result or error")
var errRequestCapacity = errors.New("appserver: request admission capacity unavailable")

func (e *envelope) UnmarshalJSON(raw []byte) error {
	type plain envelope
	var decoded plain
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	*e = envelope(decoded)
	if !e.isReply() {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	_, resultPresent := fields["result"]
	errorRaw, errorPresent := fields["error"]
	e.invalidReply = resultPresent == errorPresent
	if errorPresent {
		var detail map[string]json.RawMessage
		if json.Unmarshal(errorRaw, &detail) != nil || detail == nil {
			e.invalidReply = true
			return nil
		}
		var code int64
		var message string
		if len(detail["code"]) == 0 || len(detail["message"]) == 0 || string(detail["code"]) == "null" || string(detail["message"]) == "null" || json.Unmarshal(detail["code"], &code) != nil || json.Unmarshal(detail["message"], &message) != nil {
			e.invalidReply = true
		}
	}
	return nil
}

func (e envelope) validReply() bool {
	return !e.invalidReply && ((len(e.Result) > 0) != (e.Error != nil))
}
