package mcpclient

import "encoding/json"

// rpcAnswer is a JSON-RPC error object as the server wrote it on the wire,
// for one of Gormlin's requests. Its presence is the provenance: the SDK also
// makes JSON-RPC errors of its own (ErrRejected -32005 and others) whose codes
// can be the same numbers a server sends, so a code alone cannot say who
// spoke.
type rpcAnswer struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
	// uncorrelated: the answer named no request (id null). It is still the
	// server's answer to the HTTP request it came on, but it does not say
	// which call it refused, so nothing is done on its strength.
	uncorrelated bool
}

// noteAnswer keeps the server's error answer to a call's request, matched by
// request id to the call's progress token. An answer to no call of Gormlin's
// is not kept.
func (o *rawObserver) noteAnswer(key string, answer rpcAnswer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	token, ok := o.requestTokens[key]
	if !ok {
		return
	}
	delete(o.requestTokens, key)
	o.answers[token] = answer
}

// takeAnswer returns and forgets the server's error answer for a call round.
func (o *rawObserver) takeAnswer(token string) *rpcAnswer {
	o.mu.Lock()
	defer o.mu.Unlock()
	answer, ok := o.answers[token]
	if !ok {
		return nil
	}
	delete(o.answers, token)
	return &answer
}

// statusAnswer reads the body of a non-2xx HTTP answer to the request with id
// sentID. Only a JSON-RPC error in it counts, and only as that request's
// answer: one naming the request is kept, one naming no request (id null) is
// kept marked uncorrelated, and one naming another id is ignored, so it can
// neither stand in for another call's answer nor clear that call's place.
func (o *rawObserver) statusAnswer(body []byte, sentID string) {
	if sentID == "" {
		return
	}
	var message struct {
		ID    json.RawMessage `json:"id"`
		Error *rpcAnswer      `json:"error"`
	}
	if json.Unmarshal(body, &message) != nil {
		return
	}
	answered := "null"
	if len(message.ID) > 0 {
		answered = idKey(message.ID)
	}
	if message.Error == nil {
		// A refused request has no result: a result in a non-2xx body is
		// never taken as the call's, whatever id it names.
		return
	}
	switch answered {
	case sentID:
		o.noteAnswer(sentID, *message.Error)
	case "null":
		answer := *message.Error
		answer.uncorrelated = true
		o.noteAnswer(sentID, answer)
	}
}
