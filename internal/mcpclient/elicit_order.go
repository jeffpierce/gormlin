package mcpclient

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A form's fields are shown in the order the server wrote them. Decoded JSON
// objects lose that order, so it is read from the raw frame: from the tool
// result for an input round, and, for a question the server sends as its own
// request, from the frame the observer saw, matched by its message and field
// names.

const maxPendingOrders = 64

// schemaPropertyOrder lists a requested schema's property names in written order.
func schemaPropertyOrder(schema json.RawMessage) []string {
	var top map[string]json.RawMessage
	if json.Unmarshal(schema, &top) != nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(top["properties"]))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	var names []string
	for decoder.More() {
		token, err := decoder.Token()
		name, ok := token.(string)
		if err != nil || !ok {
			return names
		}
		names = append(names, name)
		var skip json.RawMessage
		if decoder.Decode(&skip) != nil {
			return names
		}
	}
	return names
}

// inputRoundOrders reads each elicitation's field order from a raw tool
// result, keyed by input request id.
func inputRoundOrders(raw json.RawMessage) map[string][]string {
	var result struct {
		InputRequests map[string]struct {
			Params struct {
				RequestedSchema json.RawMessage `json:"requestedSchema"`
			} `json:"params"`
		} `json:"inputRequests"`
	}
	if json.Unmarshal(raw, &result) != nil {
		return nil
	}
	orders := make(map[string][]string, len(result.InputRequests))
	for id, request := range result.InputRequests {
		if len(request.Params.RequestedSchema) > 0 {
			orders[id] = schemaPropertyOrder(request.Params.RequestedSchema)
		}
	}
	return orders
}

func orderKey(message string, names []string) string {
	sorted := append([]string(nil), names...)
	sort.Strings(sorted)
	return message + "\x00" + strings.Join(sorted, "\x00")
}

// noteElicitation keeps the field order of a question frame the server sent.
func (o *rawObserver) noteElicitation(params json.RawMessage) {
	var request struct {
		Message         string          `json:"message"`
		RequestedSchema json.RawMessage `json:"requestedSchema"`
	}
	if json.Unmarshal(params, &request) != nil || len(request.RequestedSchema) == 0 {
		return
	}
	names := schemaPropertyOrder(request.RequestedSchema)
	if len(names) < 2 {
		return
	}
	key := orderKey(request.Message, names)
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.orders == nil {
		o.orders = map[string][]string{}
	}
	if _, exists := o.orders[key]; !exists {
		o.orderKeys = append(o.orderKeys, key)
	}
	o.orders[key] = names
	for len(o.orderKeys) > maxPendingOrders {
		delete(o.orders, o.orderKeys[0])
		o.orderKeys = o.orderKeys[1:]
	}
}

// takeElicitationOrder returns the written field order of a decoded question.
func (o *rawObserver) takeElicitationOrder(params *mcp.ElicitParams) []string {
	if o == nil || params == nil {
		return nil
	}
	schema, _ := params.RequestedSchema.(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) < 2 {
		return nil
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	key := orderKey(params.Message, names)
	o.mu.Lock()
	defer o.mu.Unlock()
	order := o.orders[key]
	delete(o.orders, key)
	for i, pending := range o.orderKeys {
		if pending == key {
			o.orderKeys = append(o.orderKeys[:i], o.orderKeys[i+1:]...)
			break
		}
	}
	return order
}
