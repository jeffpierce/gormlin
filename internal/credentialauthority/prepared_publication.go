package credentialauthority

import (
	"bytes"
	"encoding/json"
)

// Recovery context is in memory only. The settings document is the authority;
// this is not an operational ledger or a persisted transaction history.
type preparedPublication struct {
	state    *credState
	receipts []Receipt
}

// Caller holds the batch mutex. A panic can interrupt the short adoption after
// the joined file save. Read the exact durable credential projection before
// adopting that candidate; never rerun source observations or keychain effects.
func (a *Authority) reconcilePreparedPublication(b *PreparedActivationBatch, committed bool) error {
	p := b.publication
	if p == nil {
		return nil
	}
	var saved credentialsWire
	if _, err := a.state.settings.ReadStored(credentialsSection, &saved); err != nil {
		return storageFailure("prepared_publication_read")
	}
	want := p.state.d.wire()
	if !committed {
		a.state.mu.Lock()
		want = a.state.d.wire()
		a.state.mu.Unlock()
	}
	gotJSON, gotErr := json.Marshal(saved)
	wantJSON, wantErr := json.Marshal(want)
	if gotErr != nil || wantErr != nil || !bytes.Equal(gotJSON, wantJSON) {
		return conflictFailure("prepared_publication_readback")
	}
	if committed {
		a.state.mu.Lock()
		a.state.d, a.state.gens = p.state.d, p.state.gens
		a.state.mu.Unlock()
		for i, prepared := range b.credentials {
			prepared.mu.Lock()
			prepared.receipt = p.receipts[i]
			prepared.mu.Unlock()
			a.noteResolution(p.receipts[i])
		}
	}
	b.publication = nil
	return nil
}
