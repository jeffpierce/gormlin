package credentialsource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"

	"github.com/jeffpierce/gormlin/internal/credentialauthority"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

var signInLocks sync.Map // locators never enter diagnostics

func lockSignInLocator(locator string) func() {
	v, _ := signInLocks.LoadOrStore(locator, &sync.Mutex{})
	m := v.(*sync.Mutex)
	m.Lock()
	return m.Unlock
}

type oauthRetentionContextKey struct{}

// OAuthSessionOwner is the host's profile-local retention seam. It accepts only
// explicit coordinates and private token buffers, never credential references.
type OAuthSessionOwner interface {
	Load(credentialauthority.OAuthCoordinate, [32]byte) ([]byte, error)
	Retain(credentialauthority.OAuthCoordinate, [32]byte, []byte) error
}
type oauthRetentionTarget struct {
	store      OAuthSessionOwner
	coordinate credentialauthority.OAuthCoordinate
}

func withOAuthRetention(ctx context.Context, store OAuthSessionOwner, sourceID, accountID string, discovery bool) context.Context {
	if ctx == nil {
		return nil
	}
	return context.WithValue(ctx, oauthRetentionContextKey{}, oauthRetentionTarget{store: store, coordinate: credentialauthority.OAuthCoordinate{
		SourceID: sourceID, AccountID: accountID, Discovery: discovery, Provider: "anthropic", Route: providerconfig.RouteTypeAnthropicSubscriptionMessages,
	}})
}

func oauthTarget(ctx context.Context, store signInStore) oauthRetentionTarget {
	target, _ := ctx.Value(oauthRetentionContextKey{}).(oauthRetentionTarget)
	if store != nil {
		target.coordinate.Locator = store.Locator()
	}
	return target
}

// This private comparison only selects a refreshed session versus a changed
// external login. It never fences a credential reference, startup or generation.
func signInOAuthVersion(data []byte) ([32]byte, bool) {
	var document anthropicSignInDocument
	if json.Unmarshal(data, &document) != nil || document.OAuth == nil || document.OAuth.AccessToken == "" {
		return [32]byte{}, false
	}
	version, err := json.Marshal(struct {
		Access  string
		Refresh string
		Expires int64
	}{document.OAuth.AccessToken, document.OAuth.RefreshToken, document.OAuth.ExpiresAt})
	if err != nil {
		return [32]byte{}, false
	}
	defer clear(version)
	return sha256.Sum256(version), true
}
