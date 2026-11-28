package mcpclient

// rpcAnswer is a JSON-RPC error object as the server wrote it on the wire,
// for one of Gormlin's requests. Its presence is the provenance: the SDK also
// makes JSON-RPC errors of its own (ErrRejected -32005 and others) whose codes
// can be the same numbers a server sends, so a code alone cannot say who
// spoke.
type rpcAnswer struct {
	Code    int64  `json:"code"`
	Message string `json:"message"`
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
