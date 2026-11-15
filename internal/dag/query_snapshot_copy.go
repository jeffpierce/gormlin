package dag

import "github.com/jeffpierce/gormlin/internal/seam"

// ConfigRevision does not expose its private raw bytes: its public marshaler
// copies them and unmarshalling a copied value replaces its own slice.
func cloneDAGWorkspace(src *seam.DAGRunWorkspace) *seam.DAGRunWorkspace {
	if src == nil {
		return nil
	}
	out := *src
	return &out
}

func cloneDAGTaskSpec(src seam.DAGTaskSpec) seam.DAGTaskSpec {
	out := src
	out.RouteModel = cloneDAGRouteModel(src.RouteModel)
	if src.DependsOn != nil {
		out.DependsOn = make([]string, len(src.DependsOn))
		copy(out.DependsOn, src.DependsOn)
	}
	return out
}

// The shared helper clones nested capability data; preserve nonnil empty
// containers too, since callers can observe those Go values directly.
func cloneDAGRouteModel(src *seam.RouteModelCoordinate) *seam.RouteModelCoordinate {
	out := seam.CloneRouteModelCoordinate(src)
	if src == nil || src.Capabilities == nil {
		return out
	}
	source, target := src.Capabilities, out.Capabilities
	if source.InputModalities != nil && target.InputModalities == nil {
		target.InputModalities = []string{}
	}
	if source.Effort != nil && source.Effort.Levels != nil && target.Effort.Levels == nil {
		target.Effort.Levels = map[string]seam.ModelCapabilitySupport{}
	}
	if source.Thinking != nil {
		if source.Thinking.Types != nil && target.Thinking.Types == nil {
			target.Thinking.Types = map[string]seam.ModelCapabilitySupport{}
		}
		if source.Thinking.Values != nil && target.Thinking.Values == nil {
			target.Thinking.Values = []seam.ModelThinkingValue{}
		}
	}
	return out
}
