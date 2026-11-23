package review

import (
	"context"
	"encoding/json"
	"fmt"
)

// admit is for mutations BEFORE an external effect. Existing observations must
// first be retained; a refused admission restores memory to its pre-call state.
// Unlike with, it must never wrap the recording of an already performed effect.
// Admissions touch one run, matching the atomic sidecar write boundary.
func (b *book) admit(fn func() error) error {
	if err := b.gate.await(context.Background(), "", innerWaitBound, b.log); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.unlock()
	if err := b.sync(); err != nil {
		return err
	}
	if err := b.flush(); err != nil {
		return err
	}
	raw, err := json.Marshal(runFile{Proposals: b.proposals, Actions: b.actions, Captures: b.captures})
	if err != nil {
		return err
	}
	var before runFile
	if err = json.Unmarshal(raw, &before); err != nil {
		return err
	}
	seq := b.seq
	err = fn()
	if err == nil && len(b.dirty) > 1 {
		err = fmt.Errorf("review: admission cannot mutate multiple runs")
	}
	if err == nil {
		err = b.flush()
	}
	if err != nil {
		b.proposals, b.actions, b.captures, b.seq = before.Proposals, before.Actions, before.Captures, seq
		b.dirty = map[string]struct{}{}
		b.log.Warn("review admission rolled back", "module", "review", "cause", err.Error(), "effect", "external effect not started; prior review state retained")
	}
	return err
}
