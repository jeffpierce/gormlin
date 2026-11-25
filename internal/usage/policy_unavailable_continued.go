package usage

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// warnPolicyUnavailableContinued records, at the admission decision, every
// ceiling that could not be checked for a request that is sent anyway. A
// ceiling that cannot be measured never holds the request (Jeff's ruling,
// gormlin:189); the person sees it here, with the real cause, instead of a
// hold they cannot fix.
func (s *Store) warnPolicyUnavailableContinued(a seam.UsageAttribution, request seam.RequestPolicyDecision, requestReason string, requestErr error,
	elapsed *seam.TimePolicyDecision, money *seam.MoneyPolicyDecision) {
	var ceilings, causes []string
	if request.Outcome == policyUnavailable {
		cause := "request_count: " + requestReason
		if requestErr != nil && requestErr.Error() != requestReason {
			cause += " (" + requestErr.Error() + ")"
		}
		ceilings, causes = append(ceilings, "request_count"), append(causes, cause)
	}
	if elapsed != nil && elapsed.Outcome == timePolicyUnavailable {
		ceilings, causes = append(ceilings, "elapsed_time"), append(causes, "elapsed_time: "+elapsed.Reason)
	}
	if money != nil && money.Outcome == "unavailable" {
		ceilings, causes = append(ceilings, "estimated_money"), append(causes, "estimated_money: "+money.Reason)
	}
	if len(ceilings) == 0 {
		return
	}
	s.log.Warn("usage.policy.unavailable_continued", "module", "usage",
		"effect", "a ceiling could not be checked; the request is sent anyway",
		"cause", strings.Join(causes, "; "), "ceilings", ceilings,
		"conversation_id", a.ConversationID, "operation_id", a.OperationID, "attempt_id", a.AttemptID,
		"config_revision", a.ConfigRevision, "account_id", a.SelectedBinding.AccountID,
		"route_instance_id", a.SelectedBinding.RouteInstanceID, "vendor_model_id", a.SelectedBinding.VendorModelID)
}
