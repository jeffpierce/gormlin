package config

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxProviderCommandIDBytes   = 256
	maxProviderCommandTextBytes = 256
	maxProviderCommandJSONBytes = 1 << 20
)

type ProviderCommand struct {
	CommandID            seam.OpaqueID            `json:"command_id"`
	ExpectedRevision     uint64                   `json:"expected_revision"`
	Source               string                   `json:"source"`
	Endpoint             *seam.SurfaceEndpoint    `json:"endpoint"`
	Desired              providerconfig.Desired   `json:"desired"`
	RequestLimits        *[]seam.RequestLimitRule `json:"request_limits,omitempty"`
	CredentialPlanDigest string                   `json:"credential_plan_digest"`
}

type ProviderRouteKey struct {
	RouteInstanceID seam.OpaqueID `json:"route_instance_id"`
	Generation      int           `json:"generation"`
}

type ProviderCredentialCoordinate struct {
	CredentialReferenceID seam.CredentialReferenceID `json:"credential_reference_id"`
	AccountID             seam.OpaqueID              `json:"account_id"`
	SourceID              seam.OpaqueID              `json:"source_id"`
	SourceRevision        int64                      `json:"source_revision"`
	ReferenceRevision     int64                      `json:"reference_revision"`
	ResolverRevision      int64                      `json:"resolver_revision"`
	Generation            int64                      `json:"generation"`
	EffectiveAuthClass    seam.AuthClass             `json:"effective_auth_class"`
	PinID                 string                     `json:"pin_id,omitempty"`
	PinRevision           int64                      `json:"pin_revision,omitempty"`
}

type ProviderCommandHandoff struct {
	AttemptID            seam.OpaqueID                      `json:"attempt_id"`
	ReservationReceiptID seam.OpaqueID                      `json:"reservation_receipt_id,omitempty"`
	PriorRoutes          []ProviderRouteKey                 `json:"prior_routes"`
	NewRoutes            []ProviderRouteKey                 `json:"new_routes"`
	Credentials          []ProviderCredentialCoordinate     `json:"credentials"`
	Unavailable          []providerruntime.RouteUnavailable `json:"unavailable_routes,omitempty"`
	Category             string                             `json:"category"`
}

type ProviderCommandReceipt struct {
	CommandID            seam.OpaqueID                      `json:"command_id"`
	AttemptID            seam.OpaqueID                      `json:"attempt_id"`
	ReceiptID            seam.OpaqueID                      `json:"receipt_id"`
	ReservationReceiptID seam.OpaqueID                      `json:"reservation_receipt_id,omitempty"`
	RequestDigest        string                             `json:"request_digest"`
	CredentialPlanDigest string                             `json:"credential_plan_digest"`
	Source               string                             `json:"source"`
	Endpoint             *seam.SurfaceEndpoint              `json:"endpoint"`
	ExpectedRevision     uint64                             `json:"expected_revision"`
	PriorRevision        uint64                             `json:"prior_revision"`
	ResultingRevision    uint64                             `json:"resulting_revision"`
	PriorRoutes          []ProviderRouteKey                 `json:"prior_routes"`
	NewRoutes            []ProviderRouteKey                 `json:"new_routes"`
	Credentials          []ProviderCredentialCoordinate     `json:"credentials"`
	Unavailable          []providerruntime.RouteUnavailable `json:"unavailable_routes,omitempty"`
	Category             string                             `json:"category"`
	Outcome              string                             `json:"outcome"`
	CreatedAt            time.Time                          `json:"created_at"`
}

type PreparedProviderCommand struct {
	authority *Authority
	command   ProviderCommand
	digest    string
	candidate *PreparedProviderChange
	receipt   ProviderCommandReceipt
	replay    bool
}

func (p *PreparedProviderCommand) Snapshot() Snapshot {
	if p == nil || p.candidate == nil {
		return Snapshot{}
	}
	return p.candidate.Snapshot()
}
func (p *PreparedProviderCommand) Receipt() ProviderCommandReceipt {
	if p == nil {
		return ProviderCommandReceipt{}
	}
	return cloneProviderReceipt(p.receipt)
}
func (p *PreparedProviderCommand) Replayed() bool { return p != nil && p.replay }
func (p *PreparedProviderCommand) RequestDigest() string {
	if p == nil {
		return ""
	}
	return p.digest
}

func cloneProviderCommand(c ProviderCommand) ProviderCommand {
	c.Desired = c.Desired.DeepCopy()
	if c.RequestLimits != nil {
		rules := append([]seam.RequestLimitRule{}, (*c.RequestLimits)...)
		c.RequestLimits = &rules
	}
	if c.Endpoint != nil {
		endpoint := *c.Endpoint
		c.Endpoint = &endpoint
	}
	return c
}
func cloneHandoff(h ProviderCommandHandoff) ProviderCommandHandoff {
	h.PriorRoutes = append([]ProviderRouteKey(nil), h.PriorRoutes...)
	h.NewRoutes = append([]ProviderRouteKey(nil), h.NewRoutes...)
	h.Credentials = append([]ProviderCredentialCoordinate(nil), h.Credentials...)
	h.Unavailable = append([]providerruntime.RouteUnavailable(nil), h.Unavailable...)
	return h
}
func cloneProviderReceipt(r ProviderCommandReceipt) ProviderCommandReceipt {
	r.PriorRoutes = append([]ProviderRouteKey(nil), r.PriorRoutes...)
	r.NewRoutes = append([]ProviderRouteKey(nil), r.NewRoutes...)
	r.Credentials = append([]ProviderCredentialCoordinate(nil), r.Credentials...)
	r.Unavailable = append([]providerruntime.RouteUnavailable(nil), r.Unavailable...)
	if r.Endpoint != nil {
		endpoint := *r.Endpoint
		r.Endpoint = &endpoint
	}
	return r
}
