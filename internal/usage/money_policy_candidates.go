package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const moneyPolicyCandidateLimit = 10000

// moneyPolicyCandidates narrows the bound to rows whose known coordinates are
// compatible with this exact lane and whose admission lies in the rule window.
// Unknown legacy projection fields stay candidates so capture can report them.
func moneyPolicyCandidates(q seam.MoneyPolicyQuery, effectiveEnd time.Time) (string, []any) {
	s := q.Scope
	args := []any{q.WindowStart.UnixNano(), effectiveEnd.UnixNano()}
	where := []string{"admitted_ns>=?", "admitted_ns<?"}
	for _, pair := range []struct{ column, value string }{
		{"account_id", s.AccountID}, {"route_instance_id", s.RouteInstanceID}, {"billing_lane_id", s.BillingLaneID},
	} {
		where = append(where, "("+pair.column+"='' OR "+pair.column+"=? )")
		args = append(args, pair.value)
	}
	validJSON := "json_valid(projection_json)=1"
	json := func(path string) string {
		return "CASE WHEN " + validJSON + " THEN json_extract(projection_json,'" + path + "') END"
	}
	jsonType := func(path string) string {
		return "CASE WHEN " + validJSON + " THEN json_type(projection_json,'" + path + "') END"
	}
	known := func(expr string, value any) string {
		args = append(args, value)
		return "(" + expr + " IS NULL OR " + expr + "='' OR " + expr + "=?)"
	}
	account := json("$.attribution.selected_binding.account_id")
	route := json("$.attribution.selected_binding.route_instance_id")
	lane := json("$.attribution.metadata.billing_lane_id")
	where = append(where, "(NOT "+validJSON+" OR ("+known(account, s.AccountID)+" AND "+known(route, s.RouteInstanceID)+" AND "+known(lane, s.BillingLaneID)+"))")
	class := json("$.attribution.metadata.intended_class")
	where = append(where, "(NOT "+validJSON+" OR "+known(class, s.IntendedClass)+")")
	if s.ModelBindingID != "" {
		where = append(where, "(model_binding_id='' OR model_binding_id=?)")
		args = append(args, s.ModelBindingID)
		where = append(where, "(NOT "+validJSON+" OR "+known(json("$.attribution.selected_binding.model_binding_id"), s.ModelBindingID)+")")
	} else {
		routeModel := jsonType("$.attribution.selected_route_model") + "='object'"
		model := "CASE WHEN " + routeModel + " THEN " + json("$.attribution.selected_route_model.vendor_model_id") + " ELSE " + json("$.attribution.selected_binding.vendor_model_id") + " END"
		mode := "CASE WHEN " + routeModel + " THEN " + json("$.attribution.selected_route_model.execution_mode") + " ELSE " + json("$.attribution.selected_binding.execution_mode") + " END"
		where = append(where, "(NOT "+validJSON+" OR ("+known(model, s.VendorModelID)+" AND "+known(mode, s.ExecutionMode)+"))")
	}
	query := "SELECT attempt_id,projection_json,admitted_ns FROM usage_attempts WHERE " + joinSQL(where, " AND ") + " ORDER BY admitted_ns DESC,attempt_id DESC LIMIT ?"
	args = append(args, moneyPolicyCandidateLimit+1)
	return query, args
}

func validMoneyPolicyQuery(q seam.MoneyPolicyQuery) bool {
	s := q.Scope
	legacy := s.ModelBindingID != "" && s.VendorModelID == "" && s.ExecutionMode == ""
	routeModel := s.ModelBindingID == "" && s.VendorModelID != "" && s.ExecutionMode.Valid()
	_, startOffset := q.WindowStart.Zone()
	_, endOffset := q.WindowEnd.Zone()
	return s.AccountID != "" && s.RouteInstanceID != "" && s.BillingLaneID != "" && s.IntendedClass != "" &&
		(legacy || routeModel) && q.WindowStart.UTC().Equal(q.WindowStart) && q.WindowEnd.UTC().Equal(q.WindowEnd) &&
		startOffset == 0 && endOffset == 0 && q.WindowStart.Before(q.WindowEnd) && seam.ValidMoneyCurrency(q.Currency)
}
