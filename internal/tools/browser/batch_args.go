package browser

import "encoding/json"

// batchCall is one step: the arguments of a single browser call. The step's
// own action refuses what is wrong with them.
type batchCall struct {
	action string
	tabID  string
	raw    json.RawMessage
}

func parseBatch(arguments json.RawMessage) ([]batchCall, error) {
	// Case-sensitive keys, as an Ask card for the batch reads them.
	var fields map[string]json.RawMessage
	var actions []json.RawMessage
	err := json.Unmarshal(arguments, &fields)
	if err == nil && fields["actions"] != nil {
		err = json.Unmarshal(fields["actions"], &actions)
	}
	if err != nil || len(actions) == 0 {
		return nil, newError(CodeUnknown, "batch", "batch needs actions, a list of steps. Nothing was run.", err)
	}
	calls := make([]batchCall, 0, len(actions))
	for _, raw := range actions {
		var params map[string]any
		_ = json.Unmarshal(raw, &params)
		calls = append(calls, batchCall{action: stringParam(params, "action"), tabID: stringParam(params, "tab_id"), raw: raw})
	}
	return calls, nil
}
