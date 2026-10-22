package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

type hostMCPIntent struct {
	itemID string
	tool   string
	args   []byte
	active bool
}

type hostMCPIntentQueue struct {
	intents     map[string]hostMCPIntent
	claims      map[string]string
	pending     map[string][]hostMCPCall
	identities  map[string]hostMCPWireIdentity
	order       []string
	intentOrder []string
	closed      bool
}

type hostMCPWireIdentity struct {
	tool string
	args []byte
}

func newHostMCPIntentQueue() *hostMCPIntentQueue {
	return &hostMCPIntentQueue{intents: map[string]hostMCPIntent{}, claims: map[string]string{}, pending: map[string][]hostMCPCall{}, identities: map[string]hostMCPWireIdentity{}}
}

func canonicalHostMCPArgs(raw json.RawMessage) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("arguments are not JSON")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("arguments contain trailing JSON")
	}
	if _, ok := value.(map[string]any); !ok {
		return nil, fmt.Errorf("arguments are not an object")
	}
	return json.Marshal(value)
}

// offer queues early HTTP arrivals without blocking the app-server reader.
func (q *hostMCPIntentQueue) offer(call hostMCPCall) ([]hostMCPCall, bool, error) {
	q.pruneCancelled()
	if q.closed {
		return nil, false, fmt.Errorf("host turn closed")
	}
	args, err := canonicalHostMCPArgs(call.arguments)
	if err != nil {
		return nil, false, err
	}
	identityArgs, err := canonicalHostMCPWireArgs(call.arguments)
	if err != nil {
		return nil, false, err
	}
	identity, known := q.identities[call.callID]
	if known && (identity.tool != call.tool || !bytes.Equal(identity.args, identityArgs)) {
		return nil, false, fmt.Errorf("MCP request identity payload changed")
	}
	if !known {
		if len(q.identities) >= maxHostCalls {
			return nil, false, fmt.Errorf("MCP request identity capacity full")
		}
		q.identities[call.callID] = hostMCPWireIdentity{tool: call.tool, args: identityArgs}
	}
	if _, claimed := q.claims[call.callID]; claimed {
		return []hostMCPCall{call}, true, nil
	}
	if existing, pending := q.pending[call.callID]; pending {
		if q.pendingCount() >= maxHostInFlight {
			return nil, false, fmt.Errorf("pending MCP intent capacity full")
		}
		q.pending[call.callID] = append(existing, call)
		return nil, false, nil
	}
	if q.pendingCount() >= maxHostInFlight {
		return nil, false, fmt.Errorf("pending MCP intent capacity full")
	}
	for _, id := range q.intentOrder {
		intent := q.intents[id]
		if intent.active && intent.tool == call.tool && bytes.Equal(intent.args, args) {
			intent.active = false
			q.intents[id] = intent
			q.claims[call.callID] = id
			return []hostMCPCall{call}, true, nil
		}
	}
	q.pending[call.callID] = []hostMCPCall{call}
	q.order = append(q.order, call.callID)
	return nil, false, nil
}

func (q *hostMCPIntentQueue) start(itemID, tool string, raw json.RawMessage) ([]hostMCPCall, bool, error) {
	q.pruneCancelled()
	if q.closed || itemID == "" || tool == "" {
		return nil, false, fmt.Errorf("native MCP intent is unqualified")
	}
	args, err := canonicalHostMCPArgs(raw)
	if err != nil {
		return nil, false, err
	}
	if _, exists := q.intents[itemID]; exists {
		return nil, false, fmt.Errorf("native MCP item identity repeated")
	}
	intent := hostMCPIntent{itemID: itemID, tool: tool, args: args, active: true}
	q.intents[itemID] = intent
	q.intentOrder = append(q.intentOrder, itemID)
	for _, callID := range q.order {
		calls := q.pending[callID]
		if len(calls) == 0 || calls[0].tool != tool {
			continue
		}
		candidate, candidateErr := canonicalHostMCPArgs(calls[0].arguments)
		if candidateErr != nil || !bytes.Equal(candidate, args) {
			continue
		}
		intent.active = false
		q.intents[itemID] = intent
		q.claims[callID] = itemID
		delete(q.pending, callID)
		q.compactOrder()
		return calls, true, nil
	}
	return nil, false, nil
}

func (q *hostMCPIntentQueue) complete(itemID string) {
	if intent, ok := q.intents[itemID]; ok {
		intent.active = false
		q.intents[itemID] = intent
	}
}

func (q *hostMCPIntentQueue) cancelPending() []hostMCPCall {
	q.pruneCancelled()
	q.closed = true
	var calls []hostMCPCall
	for _, callID := range q.order {
		calls = append(calls, q.pending[callID]...)
	}
	q.pending = map[string][]hostMCPCall{}
	q.order = nil
	q.intents = map[string]hostMCPIntent{}
	return calls
}

func (q *hostMCPIntentQueue) pendingCount() int {
	q.pruneCancelled()
	count := 0
	for _, calls := range q.pending {
		count += len(calls)
	}
	return count
}

func (q *hostMCPIntentQueue) claimedIntentID(callID string) string { return q.claims[callID] }

func (q *hostMCPIntentQueue) compactOrder() {
	order := q.order[:0]
	for _, callID := range q.order {
		if len(q.pending[callID]) > 0 {
			order = append(order, callID)
		}
	}
	q.order = order
}

func canonicalHostMCPWireArgs(raw json.RawMessage) ([]byte, error) {
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil || args == nil {
		return nil, fmt.Errorf("arguments are not an object")
	}
	return json.Marshal(args)
}

func (q *hostMCPIntentQueue) pruneCancelled() {
	for _, callID := range q.order {
		calls := q.pending[callID]
		active := calls[:0]
		for _, call := range calls {
			if call.ctx != nil && call.ctx.Err() != nil {
				if call.reply != nil {
					call.reply(nil, call.ctx.Err())
				}
				continue
			}
			active = append(active, call)
		}
		if len(active) == 0 {
			delete(q.pending, callID)
		} else {
			q.pending[callID] = active
		}
	}
	q.compactOrder()
}
