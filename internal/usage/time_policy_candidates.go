package usage

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// timePolicyCandidates keeps the SQL bound focused on rows that can match the
// exact lane. Unknown historical coordinates remain candidates only when every
// known coordinate is consistent with the requested scope.
func timePolicyCandidates(q seam.TimePolicyQuery, effectiveEnd time.Time) (string, []any) {
	s := q.Scope
	fields := []any{s.AccountID, s.RouteInstanceID, s.BillingLaneID}
	ordinary := []string{"account_id=?", "route_instance_id=?", "billing_lane_id=?"}
	if s.ModelBindingID != "" {
		ordinary = append(ordinary, "model_binding_id=?")
		fields = append(fields, s.ModelBindingID)
	}
	validJSON := "json_valid(projection_json)=1"
	json := func(path string) string {
		return "CASE WHEN " + validJSON + " THEN json_extract(projection_json,'" + path + "') END"
	}
	jsonType := func(path string) string {
		return "CASE WHEN " + validJSON + " THEN json_type(projection_json,'" + path + "') END"
	}
	known := func(expr string, value any) string {
		fields = append(fields, value)
		return "(" + expr + " IS NULL OR " + expr + "='' OR " + expr + "=?)"
	}

	class := json("$.attribution.metadata.intended_class")
	ordinary = append(ordinary, "(json_valid(projection_json)=0 OR "+known(class, s.IntendedClass)+")")
	if s.ModelBindingID == "" {
		routeID := json("$.attribution.selected_route_model.vendor_model_id")
		routeMode := json("$.attribution.selected_route_model.execution_mode")
		bindingModel := json("$.attribution.selected_binding.vendor_model_id")
		bindingMode := json("$.attribution.selected_binding.execution_mode")
		modelValue := "CASE WHEN " + jsonType("$.attribution.selected_route_model") + "='object' THEN " + routeID + " ELSE " + bindingModel + " END"
		modeValue := "CASE WHEN " + jsonType("$.attribution.selected_route_model") + "='object' THEN " + routeMode + " ELSE " + bindingMode + " END"
		ordinary = append(ordinary, "(json_valid(projection_json)=0 OR ("+known(modelValue, s.VendorModelID)+" AND "+known(modeValue, s.ExecutionMode)+"))")
	}

	historical := []string{validJSON, "json_extract(projection_json,'$.attribution.historical')=1"}
	for _, pair := range []struct {
		dbCol, path string
		value       any
	}{
		{"account_id", "$.attribution.selected_binding.account_id", s.AccountID},
		{"route_instance_id", "$.attribution.selected_binding.route_instance_id", s.RouteInstanceID},
		{"billing_lane_id", "$.attribution.metadata.billing_lane_id", s.BillingLaneID},
		{"", "$.attribution.metadata.intended_class", s.IntendedClass},
	} {
		if pair.dbCol != "" {
			historical = append(historical, known(pair.dbCol, pair.value))
		}
		historical = append(historical, known(json(pair.path), pair.value))
	}
	if s.ModelBindingID != "" {
		historical = append(historical, "("+jsonType("$.attribution.selected_route_model")+" IS NULL OR "+jsonType("$.attribution.selected_route_model")+"='null')")
		historical = append(historical, known("model_binding_id", s.ModelBindingID))
		historical = append(historical, known(json("$.attribution.selected_binding.model_binding_id"), s.ModelBindingID))
	} else {
		routeModel := jsonType("$.attribution.selected_route_model") + "='object'"
		model := "CASE WHEN " + routeModel + " THEN " + json("$.attribution.selected_route_model.vendor_model_id") + " ELSE " + json("$.attribution.selected_binding.vendor_model_id") + " END"
		mode := "CASE WHEN " + routeModel + " THEN " + json("$.attribution.selected_route_model.execution_mode") + " ELSE " + json("$.attribution.selected_binding.execution_mode") + " END"
		historical = append(historical, known(model, s.VendorModelID), known(mode, s.ExecutionMode))
	}

	finished, dispatched := json("$.finished_at"), json("$.dispatched_at")
	// unixepoch avoids lexically comparing RFC3339Nano strings. The one-second
	// finish slack and coarse dispatch bound preserve fractional timestamps.
	timePrefilter := "((json_valid(projection_json)=0 OR " + finished + " IS NULL OR unixepoch(" + finished + ") IS NULL OR unixepoch(" + finished + ")>=unixepoch(?) - 1) AND (json_valid(projection_json)=0 OR " + dispatched + " IS NULL OR unixepoch(" + dispatched + ") IS NULL OR unixepoch(" + dispatched + ")<=unixepoch(?)))"
	// modernc SQLite binds time.Time with time.Time.String(), which
	// unixepoch() does not parse (for example, "... +0000 UTC"). Pass an
	// explicit SQLite-readable RFC3339 value instead.
	fields = append(fields, q.WindowStart.UTC().Format(time.RFC3339Nano))
	fields = append(fields, effectiveEnd.UTC().Format(time.RFC3339Nano))
	query := "SELECT attempt_id,projection_json FROM usage_attempts WHERE ((" + joinSQL(ordinary, " AND ") + ") OR (" + joinSQL(historical, " AND ") + ")) AND " + timePrefilter + " ORDER BY admitted_ns DESC,attempt_id DESC LIMIT ?"
	fields = append(fields, timePolicyCandidateLimit+1)
	return query, fields
}

func joinSQL(parts []string, separator string) string {
	result := ""
	for i, part := range parts {
		if i != 0 {
			result += separator
		}
		result += part
	}
	return result
}
