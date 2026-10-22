package providerhost

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func validRemoveModelRequest(r seam.ProviderModelRemove, endpoint seam.SurfaceEndpoint) bool {
	b := r.TargetBinding
	for _, value := range []string{string(r.CommandID), string(b.ModelBindingID), string(b.AccountID), string(b.RouteInstanceID),
		string(b.RouteTypeID), b.VendorModelID, r.CredentialReferenceID, r.BillingLaneID,
		string(endpoint.EndpointID), string(endpoint.PrincipalID), string(endpoint.HostID)} {
		if !modelText(value) {
			return false
		}
	}
	return endpoint.Generation > 0 && r.ExpectedRevision > 0 && r.ExpectedRevision < math.MaxInt64 &&
		b.RouteGeneration > 0 && b.ExecutionMode.Valid()
}

func removeModelRequestDigest(r seam.ProviderModelRemove, principal seam.OpaqueID) string {
	encoded, _ := json.Marshal(struct {
		Operation string
		Request   seam.ProviderModelRemove
		Principal seam.OpaqueID
	}{"remove", r, principal})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

func removeTargetMatches(topology seam.ProviderTopology, r seam.ProviderModelRemove) bool {
	b := r.TargetBinding
	for _, row := range topology.Bindings {
		if row.ID == string(b.ModelBindingID) && row.Status == seam.TopologyBindingActivated && row.Enabled &&
			row.AccountID == string(b.AccountID) && row.RouteID == string(b.RouteInstanceID) &&
			row.RouteTypeID == string(b.RouteTypeID) && row.RouteGeneration == b.RouteGeneration && row.VendorModelID == b.VendorModelID &&
			row.Mode == b.ExecutionMode && row.CredentialReferenceID == r.CredentialReferenceID && row.BillingLaneID == r.BillingLaneID {
			return true
		}
	}
	return false
}
