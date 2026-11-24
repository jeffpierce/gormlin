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
	usageStore.SetPolicyParkWriter(store.CreatePolicyPark)
}

// configureWindowUsage installs, once per process, the conversation-owned
// guards the windowed usage store requires before any request is admitted. It
// runs before provider startup and full publication: the install-once
// admission authority belongs to the single boot usage store.
func configureWindowUsage(store *conversation.Store, usageStore *usage.Store) error {
	if usageStore == nil {
		return errors.New("boot usage store is not initialized")
	}
	usageStore.SetDispatchGuard(conversation.GuardDispatchEffect)
	usageStore.RequirePolicy()
	return configureUsagePolicyAdmission(store, usageStore)
}

func configureUsagePolicyAdmission(store *conversation.Store, usageStore *usage.Store) error {
	usageStore.SetPolicyParkWriter(store.CreatePolicyPark)
	return usageStore.SetPolicyAdmissionAuthority(usage.PolicyAdmissionAuthority{
		Preview: store.PreviewPolicyAdmission,
		Prepare: store.PreparePolicyAdmission, Finalize: store.FinalizePolicyAdmission,
		GuardEffect: store.GuardPolicyEffect, ObserveDispatch: store.ObservePolicyDispatch,
	})
}
