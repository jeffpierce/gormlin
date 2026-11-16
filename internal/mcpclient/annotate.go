package mcpclient

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The SDK hands a client's handlers a server request's parameters but not its
// JSON-RPC id, nor the call it was sent for. Before the SDK decodes such a
// request, Gormlin writes both into its _meta under Gormlin's own keys
// (stdio: observedConnection.Read; HTTP: eventStreamBody). The copy stays in
// this process and is never sent. Values a server put under those keys are
// removed first, so a server cannot name another call.
const (
	metaRequestID    = "gormlin/server-request-id"
	metaRelatedToken = "gormlin/related-progress-token"
)

// annotateFrame annotates a raw message frame that is a request the server
// makes of Gormlin; ok is false for any other frame.
func annotateFrame(frame []byte, observer *rawObserver) ([]byte, bool) {
	var message map[string]json.RawMessage
	if json.Unmarshal(frame, &message) != nil {
		return nil, false
	}
	var method string
	if json.Unmarshal(message["method"], &method) != nil || !serverRequestMethods[method] || len(message["id"]) == 0 {
		return nil, false
	}
	key := idKey(message["id"])
	params, ok := annotateParams(message["params"], key, observer.relatedToken(key))
	if !ok {
		return nil, false
	}
	message["params"] = params
	encoded, err := json.Marshal(message)
	return encoded, err == nil
}

// annotateMessage is annotateFrame for a decoded message (stdio).
func annotateMessage(message jsonrpc.Message, observer *rawObserver) jsonrpc.Message {
	request, ok := message.(*jsonrpc.Request)
	if !ok || !request.ID.IsValid() || !serverRequestMethods[request.Method] {
		return message
	}
	encodedID, err := json.Marshal(request.ID.Raw())
	if err != nil {
		return message
	}
	key := idKey(encodedID)
	params, ok := annotateParams(request.Params, key, observer.relatedToken(key))
	if !ok {
		return message
	}
	copied := *request
	copied.Params = params
	return &copied
}

func annotateParams(raw json.RawMessage, key, related string) (json.RawMessage, bool) {
	params := map[string]json.RawMessage{}
	if len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &params) != nil {
		return nil, false
	}
	meta := map[string]json.RawMessage{}
	if existing, ok := params["_meta"]; ok && string(existing) != "null" && json.Unmarshal(existing, &meta) != nil {
		return nil, false
	}
	delete(meta, metaRequestID)
	delete(meta, metaRelatedToken)
	meta[metaRequestID], _ = json.Marshal(key)
	if related != "" {
		meta[metaRelatedToken], _ = json.Marshal(related)
	}
	encodedMeta, err := json.Marshal(meta)
	if err != nil {
		return nil, false
	}
	params["_meta"] = encodedMeta
	encoded, err := json.Marshal(params)
	return encoded, err == nil
}

// requestAnnotation reads back what was written.
func requestAnnotation(meta mcp.Meta) (key, related string) {
	key, _ = meta[metaRequestID].(string)
	related, _ = meta[metaRelatedToken].(string)
	return key, related
}
