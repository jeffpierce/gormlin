package usagevaluation

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type measurement struct {
	AttemptID                                                       seam.OpaqueID      `json:"attempt_id"`
	AccountID                                                       seam.OpaqueID      `json:"account_id"`
	RouteID                                                         seam.OpaqueID      `json:"route_id"`
	RouteTypeID                                                     seam.OpaqueID      `json:"route_type_id"`
	RouteGeneration                                                 int                `json:"route_generation"`
	ExecutionMode                                                   seam.ExecutionMode `json:"execution_mode"`
	ModelObservationID                                              seam.OpaqueID      `json:"model_observation_id"`
	VendorID, ModelID, BillingLaneID, IntendedClass                 string
	Kind, Tier                                                      string
	ServiceTierBasis, ObservedServiceTier                           string
	Outcome, Coverage, Reason, EvidenceClass, LastSource            string
	NoEffectQualified                                               bool
	EffectAt, DispatchedAt, FinishedAt, LastObservedAt              *string
	EvidenceCount                                                   int
	FirstEvidenceID, LatestEvidenceID, LastObservationID, ReceiptID seam.OpaqueID
	Counters                                                        seam.UsageCounters
}

func measurementFingerprint(view seam.UsageAttemptView, request seam.PricingEstimateRequest) (string, error) {
	if err := validateUsageAttempt(view); err != nil {
		return "", err
	}
	a := view.Attribution
	account, route, routeType, model, generation, mode, observation := a.SelectedBinding.AccountID, a.SelectedBinding.RouteInstanceID, a.SelectedBinding.RouteTypeID, a.SelectedBinding.VendorModelID, a.SelectedBinding.RouteGeneration, a.SelectedBinding.ExecutionMode, seam.OpaqueID("")
	if a.SelectedRouteModel != nil {
		account, route, routeType, model, generation, mode, observation = a.SelectedRouteModel.AccountID, a.SelectedRouteModel.RouteInstanceID, a.SelectedRouteModel.RouteTypeID, a.SelectedRouteModel.VendorModelID, a.SelectedRouteModel.RouteGeneration, a.SelectedRouteModel.ExecutionMode, a.SelectedRouteModel.ObservationID
	} else if a.ModelWindow != nil {
		observation = a.ModelWindow.ObservationID
	}
	item := measurement{AttemptID: a.AttemptID, AccountID: account, RouteID: route, RouteTypeID: routeType, RouteGeneration: generation, ExecutionMode: mode, ModelObservationID: observation,
		VendorID: a.Metadata.VendorID, ModelID: model, BillingLaneID: a.Metadata.BillingLaneID, IntendedClass: a.Metadata.IntendedClass,
		Kind: request.Kind, Tier: request.ServiceTier, ServiceTierBasis: request.ServiceTierBasis,
		Outcome: view.Outcome, Coverage: view.Coverage, Reason: view.Reason, EvidenceClass: view.UsageEvidenceClass,
		LastSource: view.LastSource, NoEffectQualified: view.NoEffectQualified, EvidenceCount: view.EvidenceCount,
		FirstEvidenceID: view.FirstEvidenceID, LatestEvidenceID: view.LatestEvidenceID, LastObservationID: view.LastObservationID,
		ReceiptID: view.ReceiptID, Counters: view.Counters}
	if view.LastObservation != nil {
		item.ObservedServiceTier = view.LastObservation.ObservedServiceTier
	}
	item.EffectAt, item.DispatchedAt, item.FinishedAt = timeString(view.EffectAt), timeString(view.DispatchedAt), timeString(view.FinishedAt)
	item.LastObservedAt = timeString(view.LastObservedAt)
	raw, err := json.Marshal(item)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func timeString(value *time.Time) *string {
	if value == nil {
		return nil
	}
	text := value.UTC().Format(time.RFC3339Nano)
	return &text
}
