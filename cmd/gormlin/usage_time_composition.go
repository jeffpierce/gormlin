package main

import (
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

func configureUsagePolicyAdmission(store *conversation.Store, usageStore *usage.Store) error {
	usageStore.SetPolicyParkWriter(store.CreatePolicyParkTx)
	return usageStore.SetPolicyAdmissionAuthority(usage.PolicyAdmissionAuthority{
		Preview: store.PreviewPolicyAdmissionTx,
		Prepare: store.PreparePolicyAdmissionTx, Finalize: store.FinalizePolicyAdmissionTx,
		GuardEffect: store.GuardPolicyEffectTx, ObserveDispatch: store.ObservePolicyDispatchTx,
	})
}
