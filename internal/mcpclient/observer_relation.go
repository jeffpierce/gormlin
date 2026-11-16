package mcpclient

import (
	"encoding/json"
)

// A request a server makes of Gormlin on a protocol before input rounds is
// its own JSON-RPC request. Streamable HTTP sends one made while serving a
// call on that call's own response stream; that is the only relation the
// protocol gives, and the observer keeps it: the request's id -> the progress
// token of the call whose response carried it. Stdio, the older SSE transport
// and the standalone stream carry no relation.
//
// The observer also reports when Gormlin's answer to such a request has been
// handed to the transport, so a stopped call can answer first and cancel after.

const maxRelations = 256

// serverRequestMethods are the requests a server makes of Gormlin.
var serverRequestMethods = map[string]bool{"elicitation/create": true, "roots/list": true, "sampling/createMessage": true}

// progressTokenOf is the progress token of an outgoing request frame.
func progressTokenOf(frame []byte) string {
	var message struct {
		Params struct {
			Meta struct {
				ProgressToken json.RawMessage `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}
	var token string
	if json.Unmarshal(frame, &message) != nil || json.Unmarshal(message.Params.Meta.ProgressToken, &token) != nil {
		return ""
	}
	return token
}

// noteServerRequest records which call's response stream carried a server
// request; owner is empty when the stream belongs to no call.
func (o *rawObserver) noteServerRequest(id json.RawMessage, owner string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.relations == nil {
		o.relations = map[string]string{}
	}
	key := idKey(id)
	if _, exists := o.relations[key]; !exists {
		o.relationKeys = append(o.relationKeys, key)
	}
	o.relations[key] = owner
	for len(o.relationKeys) > maxRelations {
		delete(o.relations, o.relationKeys[0])
		o.relationKeys = o.relationKeys[1:]
	}
}

// relatedToken is the progress token of the call a server request was sent
// for, or "" when the transport did not say.
func (o *rawObserver) relatedToken(key string) string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.relations[key]
}

// expectDelivery returns a channel closed once Gormlin's answer to the server
// request key has been handed to the transport.
func (o *rawObserver) expectDelivery(key string) <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.deliveries == nil {
		o.deliveries = map[string]chan struct{}{}
	}
	ch, ok := o.deliveries[key]
	if !ok {
		ch = make(chan struct{})
		o.deliveries[key] = ch
	}
	return ch
}

// delivered marks an outgoing answer frame as handed to the transport.
func (o *rawObserver) delivered(frame []byte) {
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(frame, &message) != nil || len(message.ID) == 0 || message.Method != "" {
		return
	}
	key := idKey(message.ID)
	o.mu.Lock()
	defer o.mu.Unlock()
	if ch, ok := o.deliveries[key]; ok {
		close(ch)
		delete(o.deliveries, key)
	}
}

// forgetDelivery drops a waiter whose answer will never be observed.
func (o *rawObserver) forgetDelivery(key string) {
	o.mu.Lock()
	delete(o.deliveries, key)
	o.mu.Unlock()
}
