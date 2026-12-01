package tools

import "context"

type tierAdmissionKey struct{}
type tierAdmission struct{ callID, family, action string }

func withTierAdmission(ctx context.Context, callID, family, action string) context.Context {
	return context.WithValue(ctx, tierAdmissionKey{}, tierAdmission{callID, family, action})
}

func tierAdmissionMatches(ctx context.Context, callID, family, action string) bool {
	value, _ := ctx.Value(tierAdmissionKey{}).(tierAdmission)
	return value.callID == callID && value.family == family && value.action == action
}
