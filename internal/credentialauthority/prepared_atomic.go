package credentialauthority

import "context"

// PreparedBindingCheck checks the staged, not yet published credential graph.
type PreparedBindingCheck func(context.Context, *PreparedCredential, ResolveTarget) error

// ApplyPreparedBatchJoined stages every source/reference/generation in isolation.
// publish must write the supplied credentials section with its other settings
// sections atomically; it must return an error only before that write commits.
// No external provider or credential-source work happens in this join.
func (a *Authority) ApplyPreparedBatchJoined(ctx context.Context, b *PreparedActivationBatch, validator ConfigValidator, publish func(map[string]any, PreparedBindingCheck) error) ([]Receipt, error) {
	if err := a.validateMutation(); err != nil {
		return nil, err
	}
	if err := b.validateOwner(a); err != nil {
		return nil, err
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != SubjectQualified {
		return nil, conflictFailure("subject_batch_state")
	}
	receipts, err := a.applyPreparedAtomic(ctx, b.credentials, validator, publish, b)
	if err != nil {
		return nil, err
	}
	b.state = SubjectApplied
	return receipts, nil
}

func (a *Authority) ApplyPreparedBatch(ctx context.Context, b *PreparedActivationBatch) ([]Receipt, error) {
	if err := a.validateMutation(); err != nil {
		return nil, err
	}
	return a.ApplyPreparedBatchJoined(ctx, b, a.configValidator, func(sections map[string]any, _ PreparedBindingCheck) error {
		return a.state.settings.WriteSections(sections)
	})
}

func (a *Authority) ApplyPrepared(ctx context.Context, p *PreparedCredential) (Receipt, error) {
	if err := a.validateMutation(); err != nil {
		return Receipt{}, err
	}
	if p == nil {
		return Receipt{}, validationFailure("prepared_missing")
	}
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	if b := p.subjectBatch; b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !((b.state == SubjectQualified && !b.requiresAtomicApply && p.subjectMode != PinInitial) || b.state == SubjectApplied) {
			return Receipt{}, conflictFailure("subject_batch_application_required")
		}
	}
	receipts, err := a.applyPreparedAtomic(ctx, []*PreparedCredential{p}, a.configValidator, func(sections map[string]any, _ PreparedBindingCheck) error {
		return a.state.settings.WriteSections(sections)
	})
	if err != nil {
		return Receipt{}, err
	}
	return receipts[0], nil
}

// Caller owns writeMu and any batch mutex; original preparations are only
// advanced after the single save. Readers keep seeing the prior live state.
func (a *Authority) applyPreparedAtomic(ctx context.Context, items []*PreparedCredential, validator ConfigValidator, publish func(map[string]any, PreparedBindingCheck) error, batches ...*PreparedActivationBatch) ([]Receipt, error) {
	if validator == nil || publish == nil {
		return nil, validationFailure("prepared_join_missing")
	}
	a.state.mu.Lock()
	staged := &credState{settings: a.state.settings, log: a.log, staged: true, d: a.state.d.clone(), gens: cloneGenerations(a.state.gens)}
	a.state.mu.Unlock()
	shadow := &Authority{state: staged, log: a.log, clock: a.clock, configValidator: validator}
	copies := make(map[*PreparedCredential]*PreparedCredential, len(items))
	receipts := make([]Receipt, 0, len(items))
	for _, p := range items {
		if p == nil || p.authority != a {
			return nil, conflictFailure("prepared_authority")
		}
		p.mu.Lock()
		if p.state != preparedOpen {
			err := p.failState()
			p.mu.Unlock()
			return nil, err
		}
		copy := clonePreparedForApply(p, shadow)
		p.mu.Unlock()
		if _, duplicate := copies[p]; duplicate {
			return nil, conflictFailure("prepared_duplicate")
		}
		if err := a.checkPreparedChildRead(ctx, p, false); err != nil {
			return nil, err
		}
		copies[p] = copy
		receipt, err := shadow.applyPreparedStaged(ctx, copy)
		if err != nil {
			return nil, err
		}
		receipts = append(receipts, receipt)
	}
	check := func(ctx context.Context, p *PreparedCredential, target ResolveTarget) error {
		copy := copies[p]
		if copy == nil {
			return conflictFailure("prepared_join_target")
		}
		return shadow.CheckPreparedBinding(ctx, copy, target)
	}
	if len(batches) > 0 {
		batches[0].publication = &preparedPublication{state: staged, receipts: receipts}
	}
	if err := publish(map[string]any{credentialsSection: staged.d.wire()}, check); err != nil {
		if len(batches) > 0 {
			batches[0].publication = nil
		}
		a.log.Error("credential batch not published", "cause", err.Error(), "credentials", len(items), "effect", "previous credential state retained")
		return nil, err
	}
	a.state.mu.Lock()
	a.state.d, a.state.gens = staged.d, staged.gens
	a.state.mu.Unlock()
	for i, p := range items {
		p.mu.Lock()
		p.receipt, p.state, p.subjectApplied = receipts[i], preparedApplied, true
		p.mu.Unlock()
		a.noteResolution(receipts[i])
		a.logReceipt(receipts[i])
	}
	if len(batches) > 0 {
		batches[0].publication = nil
	}
	a.log.Info("credential batch published", "credentials", len(items), "receipt", true)
	return receipts, nil
}
