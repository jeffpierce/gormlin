package seam

import "context"

// NativeApprovalRequest is an approval a provider asks Gormlin to answer (a
// command to run, a patch to apply). Subject is "exec.run" or "fs.write".
type NativeApprovalRequest struct {
	CallID  string
	Subject string
	// Paths are the targets: the command folder or the changed files.
	Paths []string
	// Args are bounded call fields for the Ask card.
	Args map[string]any
}

// NativeApprovalDecision is the permission authority's answer. Refused carries
// the cause for the provider and the receipt; otherwise the tier decides.
type NativeApprovalDecision struct {
	Refused bool
	Reason  string
}

// NativeApprovalHandler consults the operator's permission authority.
type NativeApprovalHandler func(ctx context.Context, req NativeApprovalRequest) NativeApprovalDecision
