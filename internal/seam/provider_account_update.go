package seam

import "context"

// ProviderAccountUpdateSchema is the one Admin command that changes an
// already-enrolled provider account as a whole: switch it off and on, remove
// it, or put a different key on it. Enrollment (route-enroll.v2, onboarding
// api-key) still owns creating accounts; this never creates one.
const ProviderAccountUpdateSchema = "gormlin.provider.account.update.v1"

// ProviderAccountAction is the closed action vocabulary of the account update.
type ProviderAccountAction string

const (
	// ProviderAccountDisable keeps the account, its routes, models and payer
	// lane, and stops publishing its routes. Nothing bills it while disabled.
	ProviderAccountDisable ProviderAccountAction = "disable"
	// ProviderAccountEnable publishes a disabled account's routes again.
	ProviderAccountEnable ProviderAccountAction = "enable"
	// ProviderAccountRemove deletes the account, its routes, models, credential
	// references and unused payer lanes from the provider graph, and erases any
	// key material Gormlin stored for it.
	ProviderAccountRemove ProviderAccountAction = "remove"
	// ProviderAccountReplaceKey puts a different API key on the account's
	// existing source (or replaces an already-pasted token). The account,
	// payer lane, routes and models keep their identities.
	ProviderAccountReplaceKey ProviderAccountAction = "replace_key"
)

// Valid reports whether the action is in the closed vocabulary.
func (a ProviderAccountAction) Valid() bool {
	switch a {
	case ProviderAccountDisable, ProviderAccountEnable, ProviderAccountRemove, ProviderAccountReplaceKey:
		return true
	}
	return false
}

// ProviderAccountUpdate is one operator Save on one account. Secret is present
// only for replace_key; the host zeroes its copy after use and it never reaches
// a log, a receipt, a reply or a topology.
type ProviderAccountUpdate struct {
	CommandID        OpaqueID              `json:"command_id"`
	ExpectedRevision uint64                `json:"expected_revision"`
	AccountID        string                `json:"account_id"`
	Action           ProviderAccountAction `json:"action"`
	Secret           string                `json:"secret,omitempty"`
}

// ProviderAccountUpdateReply is the applied receipt plus the current topology.
// Notices name every side effect the operator should know about, in the
// closed vocabulary below, so a surface never has to infer one.
type ProviderAccountUpdateReply struct {
	SchemaVersion     string                `json:"schema_version"`
	CommandID         OpaqueID              `json:"command_id"`
	AccountID         string                `json:"account_id"`
	Action            ProviderAccountAction `json:"action"`
	ReceiptID         OpaqueID              `json:"receipt_id"`
	ResultingRevision uint64                `json:"resulting_revision"`
	// KeyVerified is true when replace_key listed the provider's models with
	// the new key before it was saved. False with a KeyCause means the key was
	// saved without that proof (the provider could not be reached); a rejected
	// key is never saved.
	KeyVerified bool     `json:"key_verified,omitempty"`
	KeyCause    string   `json:"key_cause,omitempty"`
	ModelCount  int      `json:"model_count,omitempty"`
	Notices     []string `json:"notices"`
	// RouteNotices names each of the account's routes an Enable left switched
	// off, and why, so "Account enabled" is never the whole story.
	RouteNotices []ProviderAccountRouteNotice `json:"route_notices,omitempty"`
	// SignInLocation is the Codex sign-in folder a Remove erased or, for the
	// Codex CLI's own home, deliberately kept (see the sign-in notices).
	SignInLocation string           `json:"sign_in_location,omitempty"`
	Topology       ProviderTopology `json:"topology"`
}

// ProviderAccountRouteNotice is one route an Enable could not switch back on.
// Cause is closed: route_type_not_registered | route_settings_missing.
type ProviderAccountRouteNotice struct {
	RouteInstanceID string `json:"route_instance_id"`
	Label           string `json:"label"`
	Cause           string `json:"cause"`
}

// Closed notice vocabulary for ProviderAccountUpdateReply.Notices.
const (
	// AccountNoticeDefaultCleared: the account held the conversation default
	// model; the default was cleared rather than moved to another payer.
	AccountNoticeDefaultCleared = "conversation_default_cleared"
	// AccountNoticeFallbacksRemoved: fallback steps that pointed at the removed
	// account's models were removed.
	AccountNoticeFallbacksRemoved = "fallback_steps_removed"
	// AccountNoticeSourceConverted: the account read its key from an
	// environment variable and now reads the pasted key Gormlin stores for it.
	AccountNoticeSourceConverted = "source_converted_to_pasted_key"
	// AccountNoticeMaterialErased: stored key material was erased on removal.
	AccountNoticeMaterialErased = "stored_key_erased"
	// AccountNoticeMaterialNotErased: the removed account's stored key could
	// not be erased; the host log names the source.
	AccountNoticeMaterialNotErased = "stored_key_not_erased"
	// AccountNoticeSignInErased: the Codex sign-in Gormlin created for the
	// removed account (its ChatGPT login) was erased (SignInLocation).
	AccountNoticeSignInErased = "codex_sign_in_erased"
	// AccountNoticeSignInNotErased: that sign-in folder could not be erased
	// and still holds the login (SignInLocation).
	AccountNoticeSignInNotErased = "codex_sign_in_not_erased"
	// AccountNoticeSignInKept: the removed account read the Codex CLI's own
	// sign-in, which Codex itself still uses, so it was left in place.
	AccountNoticeSignInKept = "codex_cli_sign_in_kept"
	// AccountNoticeRoutesLeftDisabled: Enable left routes off (RouteNotices).
	AccountNoticeRoutesLeftDisabled = "routes_left_disabled"
)

// ProviderAccountAdmin owns provider account updates.
type ProviderAccountAdmin interface {
	UpdateProviderAccount(context.Context, ProviderAccountUpdate, SurfaceEndpoint) (ProviderAccountUpdateReply, error)
}
