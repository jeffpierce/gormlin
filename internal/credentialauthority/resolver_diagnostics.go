package credentialauthority

import (
	"context"
	"sort"
)

// noteResolution keeps the latest resolution outcome per reference for this
// process. It is a diagnostic view only; nothing is stored.
func (a *Authority) noteResolution(receipt Receipt) {
	if receipt.ReferenceID == "" {
		return
	}
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	if a.state.last == nil {
		a.state.last = map[string]Receipt{}
	}
	a.state.last[receipt.ReferenceID] = receipt
}

// ReadResolverDiagnostics returns each reference's last resolution outcome
// since this process started. It observes no source, performs no refresh and
// writes nothing. Receipt is a closed metadata type with no locator,
// fingerprint or material.
func (a *Authority) ReadResolverDiagnostics(_ context.Context) ([]Receipt, error) {
	if err := a.open(); err != nil {
		return nil, err
	}
	a.state.mu.Lock()
	defer a.state.mu.Unlock()
	out := make([]Receipt, 0, len(a.state.last))
	for _, receipt := range a.state.last {
		out = append(out, receipt)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ReferenceID < out[j].ReferenceID })
	return out, nil
}
