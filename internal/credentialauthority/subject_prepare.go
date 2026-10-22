package credentialauthority

import (
	"context"
	"database/sql"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

type storedSubjectPin struct {
	SubjectPinCoordinate
	AccountID                 string
	Namespace                 SubjectNamespace
	Subject                   ObservedSubject
	ConfigRevision, CommandID string
}

func readSubjectPin(ctx context.Context, tx interface {
	QueryRow(context.Context, string, ...any) *sql.Row
}, account string, namespace SubjectNamespace) (storedSubjectPin, bool, error) {
	var p storedSubjectPin
	var value string
	err := tx.QueryRow(ctx, "SELECT pin_id,account_id,namespace,subject_value,revision,config_revision,command_id FROM credential_subject_pins WHERE account_id=? AND namespace=?", account, string(namespace)).Scan(&p.PinID, &p.AccountID, &p.Namespace, &value, &p.PinRevision, &p.ConfigRevision, &p.CommandID)
	if err == sql.ErrNoRows {
		return storedSubjectPin{}, false, nil
	}
	if err != nil {
		return storedSubjectPin{}, false, storageFailure("subject_pin_lookup")
	}
	subject, err := NewObservedSubject(namespace, value)
	if err != nil {
		return storedSubjectPin{}, false, storageFailure("subject_pin_shape")
	}
	p.Subject = subject
	return p, true, nil
}

func (a *Authority) PrepareActivation(ctx context.Context, plan ActivationPlan) (*PreparedCredential, error) {
	b, err := a.PrepareActivationBatch(ctx, ActivationBatch{ConfigRevision: plan.ConfigRevision, Plans: []ActivationPlan{plan}})
	if err != nil {
		return nil, err
	}
	creds := b.Credentials()
	if len(creds) != 1 {
		return nil, validationFailure("subject_batch_cardinality")
	}
	return creds[0], nil
}

// PrepareActivationBatch preserves the atomic preparation API for callers
// that explicitly need one outcome. Runtime activation uses the isolated API.
func (a *Authority) PrepareActivationBatch(ctx context.Context, batch ActivationBatch) (*PreparedActivationBatch, error) {
	prepared, _, err := a.prepareActivationBatch(ctx, batch, false)
	return prepared, err
}

func (a *Authority) prepareActivationBatch(ctx context.Context, batch ActivationBatch, isolated bool) (*PreparedActivationBatch, []ExcludedPlan, error) {
	var excluded []ExcludedPlan
	if a == nil {
		return nil, excluded, validationFailure("authority_missing")
	}
	if err := validateRevision(batch.ConfigRevision); err != nil {
		return nil, excluded, err
	}
	intents, err := NormalizeSubjectPinIntents(batch.SubjectIntents)
	if err != nil {
		return nil, excluded, err
	}
	intentMap := make(map[string]SubjectPinIntent, len(intents))
	for _, in := range intents {
		intentMap[subjectKey(in.AccountID, in.Namespace)] = in
	}
	plans := append([]ActivationPlan(nil), batch.Plans...)
	seenReferences := make(map[string]bool, len(plans))
	for _, candidate := range plans {
		if candidate.Target.ReferenceID != "" {
			if seenReferences[candidate.Target.ReferenceID] {
				return nil, excluded, conflictFailure("subject_batch_duplicate_reference")
			}
			seenReferences[candidate.Target.ReferenceID] = true
		}
	}
	a.mu.RLock()
	qualifications := make(map[string]CredentialQualification, len(a.qualifications))
	for k, v := range a.qualifications {
		qualifications[k] = v
	}
	a.mu.RUnlock()
	for i := range plans {
		plans[i] = cloneActivationPlan(plans[i])
		if plans[i].ConfigRevision.String() != batch.ConfigRevision.String() {
			return nil, excluded, conflictFailure("subject_batch_config_revision")
		}
		if _, ok := qualifications[plans[i].Target.ExpectedCredentialClass]; !ok && !isolated {
			return nil, excluded, prepareUnavailable("credential_class_unavailable")
		}
	}
	result := &PreparedActivationBatch{authority: a, state: SubjectOpen, requiresAtomicApply: len(plans) > 1 || len(intents) > 0}
	for _, plan := range plans {
		prepared, e := a.prepareActivationOne(ctx, plan)
		if e != nil {
			if isolated {
				excluded = append(excluded, excludedActivationPlan(plan, e, "credential_observe"))
				continue
			}
			result.Discard()
			return nil, excluded, e
		}
		prepared.subjectBatch = result
		if prepared.qualification.RequiredSubjectNamespace == "" {
			prepared.subjectQualified = true
		}
		result.credentials = append(result.credentials, prepared)
	}
	if len(plans) == 0 && len(intents) == 0 {
		result.state = SubjectQualified
		return result, excluded, nil
	}
	used := make(map[string]bool, len(intents))
	survivors := make([]*PreparedCredential, 0, len(result.credentials))
	for _, p := range result.credentials {
		if e := a.qualifyPreparedSubject(result, p, intentMap, used); e != nil {
			if !isolated {
				result.Discard()
				return nil, excluded, e
			}
			p.Discard()
			excluded = append(excluded, excludedActivationPlan(p.plan, e, "subject"))
			continue
		}
		survivors = append(survivors, p)
	}
	result.credentials = survivors

	result.state = SubjectQualified
	return result, excluded, nil
}

func (a *Authority) requirePreparedBatch(b *PreparedActivationBatch) error {
	if err := b.validateOwner(a); err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state != SubjectQualified {
		return conflictFailure("subject_batch_state")
	}
	return nil
}

// Compatibility port: selected credential state is checked by the owner below;
// retired subject pin rows are never read or written as qualification.
func (a *Authority) checkPreparedSubjectTx(_ context.Context, _ *ledger.WriteTx, _ *PreparedCredential) error {
	return nil
}
