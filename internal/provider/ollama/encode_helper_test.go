package ollama

import "github.com/jeffpierce/gormlin/internal/seam"

// encode is the test view of one request body with no observation or
// foreign-reasoning report; production calls encodeWithPlan with its own plan.
func (a *Adapter) encode(req seam.DispatchRequest) ([]byte, error) {
	plan := &requestPlan{temperature: decideTemperature(req, dispatchFacts{})}
	raw, _, err := a.encodeWithPlan(req, false, plan, nil)
	return raw, err
}
