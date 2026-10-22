package credentialauthority

// ExcludeReference removes one failed preparation before any durable apply.
// Surviving credentials keep their qualified observations and subject decisions.
// An applied or uncertain batch cannot be edited because its outcome needs the
// original complete readback evidence.
func (b *PreparedActivationBatch) ExcludeReference(referenceID string) error {
	if b == nil || referenceID == "" {
		return validationFailure("prepared_reference_missing")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != SubjectOpen && b.state != SubjectQualified {
		return conflictFailure("subject_batch_state")
	}
	kept := make([]*PreparedCredential, 0, len(b.credentials))
	found := false
	for _, p := range b.credentials {
		if p.plan.Target.ReferenceID != referenceID {
			kept = append(kept, p)
			continue
		}
		found = true
		p.mu.Lock()
		wipeFingerprintInput(p.observed.PrivateFingerprintInput)
		p.observed.PrivateFingerprintInput = nil
		p.observed.Handle = nil
		p.bindingHandle = nil
		p.state = preparedDiscarded
		p.mu.Unlock()
	}
	if !found {
		return conflictFailure("prepared_reference_absent")
	}
	b.credentials = kept
	pins := make([]subjectPin, 0, len(b.pins))
	for _, pin := range b.pins {
		entries := make([]subjectObservation, 0, len(pin.Entries))
		for _, entry := range pin.Entries {
			if entry.ReferenceID != referenceID {
				entries = append(entries, entry)
			}
		}
		if len(entries) != 0 {
			pin.Entries = entries
			pins = append(pins, pin)
		}
	}
	b.pins = pins
	return nil
}
