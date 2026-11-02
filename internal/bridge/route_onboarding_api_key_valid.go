package bridge

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// validAPIKeyConnect is the page-input gate for one API-key Connect: every
// identity and label is non-empty, trimmed and bounded, the provider is
// registered, and the secret is non-empty, bounded and free of control
// characters. The compat block's presence and content are checked by the
// provider host, which builds the route from it. The secret is never logged.
func validAPIKeyConnect(request seam.APIKeyConnectRequest) bool {
	for _, value := range []string{string(request.CommandID), request.AccountID, request.AccountLabel,
		request.AccountPurpose, request.BillingLaneID, request.BillingLaneLabel, request.RouteInstanceID,
		request.RouteLabel, request.CredentialSourceID, request.CredentialReferenceID} {
		if value == "" || value != strings.TrimSpace(value) || !enrollmentText(value, 256, true) {
			return false
		}
	}
	return request.Provider.Valid() && request.Secret != "" && enrollmentText(request.Secret, 8192, false)
}
