package singleinstance

import (
	"errors"
	"fmt"
	"log/slog"
)

// HoldWriter retains a subordinate store claim for this host's entire lifetime.
// A Palace composition can stop before browser callbacks or message authority
// finish, so only the boot owner releases these claims. Retries reuse them.
func (h *Holder) HoldWriter(root string, log *slog.Logger) (*Holder, bool, error) {
	if h == nil {
		return nil, false, errors.New("singleinstance: store writer has no host owner")
	}
	root, err := ResolveRoot(root)
	if err != nil {
		return nil, false, err
	}
	h.childrenMu.Lock()
	defer h.childrenMu.Unlock()
	if !h.Primary() || h.closed.Load() {
		return nil, false, errors.New("singleinstance: host writer ownership is not live")
	}
	if h.OwnsRoot(root) {
		return h, true, nil
	}
	key := NamesFor(root).Key
	if child := h.children[key]; child != nil && child.OwnsRoot(root) {
		return child, true, nil
	}
	child, err := AcquireWriter(root, log)
	if err != nil {
		return nil, false, err
	}
	if !child.Primary() {
		_ = child.Close()
		return nil, false, fmt.Errorf("singleinstance: store writer refused (root_key %s, role %s); stop the other owner first", key, child.Role())
	}
	if err := child.PrepareRoot(root); err != nil {
		return nil, false, errors.Join(err, child.Close())
	}
	if h.closed.Load() {
		return nil, false, errors.Join(errors.New("singleinstance: host stopped during store claim"), child.Close())
	}
	if h.children == nil {
		h.children = make(map[string]*Holder)
	}
	h.children[key] = child
	return child, false, nil
}

func (h *Holder) closeChildren() error {
	h.childrenMu.Lock()
	defer h.childrenMu.Unlock()
	var result error
	for key, child := range h.children {
		err := child.Close()
		result = errors.Join(result, err)
		child.log.Info("subordinate writer released", "module", "singleinstance", "receipt", true,
			"root_key", key, "released", err == nil)
	}
	h.children = nil
	return result
}
