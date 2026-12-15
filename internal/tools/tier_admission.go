package tools

import "context"

type tierAdmissionKey struct{}
type tierAdmission struct{ callID, family, action, boundApproval string }

func withTierAdmission(ctx context.Context, callID, family, action, boundApproval string) context.Context {
	return context.WithValue(ctx, tierAdmissionKey{}, tierAdmission{callID, family, action, boundApproval})
}

func matchingTierAdmission(ctx context.Context, callID, family, action string) (tierAdmission, bool) {
	value, _ := ctx.Value(tierAdmissionKey{}).(tierAdmission)
	if value.callID == callID && value.family == family && value.action == action {
		return value, true
	}
	return tierAdmission{}, false
}
