package provideractivation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) prepareProviderCredentials(ctx context.Context, p *providerPreparation) error {
	plans := []credentialauthority.ActivationPlan{}
	for _, plan := range p.command.Credentials {
		needed := false
		if !p.bootstrap && providerCredentialMutation(plan) {
			for _, route := range p.command.Config.Desired.Routes {
				if route.CredentialID == plan.Target.ReferenceID {
					needed = true
				}
			}
			if !needed {
				return failure("credential_mutation_target_missing")
			}
		}
		for _, route := range providerReferenceRoutes(p, plan.Target.ReferenceID) {
			if route.CredentialID == plan.Target.ReferenceID {
				if _, excluded := p.command.Excluded[route.ID]; !excluded {
					needed = true
				}
			}
		}
		if !needed {
			continue
		}
		revision := seam.ConfigRevisionInt(int64(p.next.Revision))
		plan.ConfigRevision = revision
		if plan.Enroll != nil {
			plan.Enroll.ConfigRevision = revision
		}
		if plan.Replace != nil {
			plan.Replace.ConfigRevision = revision
		}
		if plan.Register != nil {
			plan.Register.ConfigRevision = revision
		}
		plans = append(plans, plan)
	}
	intents := []credentialauthority.SubjectPinIntent{}
	for _, intent := range p.command.SubjectIntents {
		for _, plan := range plans {
			if plan.Target.AccountID == intent.AccountID {
				intents = append(intents, intent)
				break
			}
		}
	}
	batch, excluded, err := a.providers.Credentials.PrepareActivationBatchIsolated(ctx, credentialauthority.ActivationBatch{
		ConfigRevision: seam.ConfigRevisionInt(int64(p.next.Revision)), Plans: plans, SubjectIntents: intents,
	})
	p.credentialBatch = batch
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, plan := range excluded {
		stage := plan.Stage
		if stage != "subject" {
			stage = "credential_observe"
		}
		for _, route := range providerReferenceRoutes(p, plan.ReferenceID) {
			if route.CredentialID != plan.ReferenceID {
				continue
			}
			if _, recorded := p.command.Excluded[route.ID]; recorded {
				continue
			}
			if err := a.excludeProviderRoute(p, route, stage, plan.Err); err != nil {
				return err
			}
		}
	}
	failedReferences := map[string]bool{}
	for _, plan := range excluded {
		failedReferences[plan.ReferenceID] = true
	}
	survivors := []credentialauthority.ActivationPlan{}
	for _, plan := range plans {
		if !failedReferences[plan.Target.ReferenceID] {
			survivors = append(survivors, plan)
		}
	}
	prepared := batch.Credentials()
	if len(prepared) != len(survivors) {
		return failure("prepared_plan_set_mismatch")
	}
	p.byReference = map[string]*credentialauthority.PreparedCredential{}
	for i, item := range prepared {
		reference := survivors[i].Target.ReferenceID
		identity, err := item.Identity()
		if err == nil && identity.Target.ReferenceID != reference {
			err = failure("prepared_reference_identity_mismatch")
		}
		if err == nil {
			view, viewErr := item.BindingView()
			err = viewErr
			if err == nil {
				if reason := comparePreparedTarget(p.command.Config.Desired, identity, view); reason != nil {
					err = failure(reason.Error())
				}
			}
		}
		if err != nil {
			if err := a.excludePreparedReference(p, reference, "credential_observe", err); err != nil {
				return err
			}
			continue
		}
		p.byReference[reference] = item
	}
	p.credentials = batch.Credentials()
	return nil
}

func (a *Authority) excludePreparedReference(p *providerPreparation, reference, stage string, cause error) error {
	for _, route := range providerReferenceRoutes(p, reference) {
		if route.CredentialID != reference {
			continue
		}
		if _, excluded := p.command.Excluded[route.ID]; excluded {
			continue
		}
		if err := a.excludeProviderRoute(p, route, stage, cause); err != nil {
			return err
		}
	}
	if err := p.credentialBatch.ExcludeReference(reference); err != nil {
		return err
	}
	delete(p.byReference, reference)
	p.credentials = p.credentialBatch.Credentials()
	return nil
}

func providerCredentialMutation(plan credentialauthority.ActivationPlan) bool {
	return plan.Enroll != nil || plan.Replace != nil || plan.Register != nil || plan.RequalifyCurrent
}

func providerReferenceRoutes(p *providerPreparation, reference string) []providerconfig.Route {
	active := map[string]bool{}
	for _, route := range activeProviderRoutes(p.command.Config.Desired) {
		active[route.ID] = true
	}
	out := []providerconfig.Route{}
	for _, route := range p.command.Config.Desired.Routes {
		if route.CredentialID == reference && (active[route.ID] || providerRouteTarget(p.command, route.ID)) {
			out = append(out, route)
		}
	}
	return out
}
