package main

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/usage"
)

func configureUsageActivity(store *conversation.Store, usageStore *usage.Store, authority *message.Authority) {
	store.SetAgentActivityReader(authority)
	store.SetDispatchActivityReader(authority)
	usageStore.SetTimeActivityQualifier(authority)
	usageStore.SetPolicyParkWriter(store.CreatePolicyParkTx)
}

// configureWindowUsage installs, once per process, the conversation-owned
// guards the windowed usage store requires before any request is admitted. It
// runs in runWindow, not in the retryable composeNormal: the admission
// authority is install-once and the store outlives a failed composition.
func configureWindowUsage(store *conversation.Store, usageStore *usage.Store) error {
	if usageStore == nil {
		return errors.New("boot usage store is not initialized")
	}
	usageStore.SetDispatchGuard(conversation.GuardDispatchEffectTx)
	usageStore.RequirePolicy()
	return configureUsagePolicyAdmission(store, usageStore)
}

func configureUsagePolicyAdmission(store *conversation.Store, usageStore *usage.Store) error {
	usageStore.SetPolicyParkWriter(store.CreatePolicyParkTx)
	return usageStore.SetPolicyAdmissionAuthority(usage.PolicyAdmissionAuthority{
		Preview: store.PreviewPolicyAdmissionTx,
		Prepare: store.PreparePolicyAdmissionTx, Finalize: store.FinalizePolicyAdmissionTx,
		GuardEffect: store.GuardPolicyEffectTx, ObserveDispatch: store.ObservePolicyDispatchTx,
	})
}
