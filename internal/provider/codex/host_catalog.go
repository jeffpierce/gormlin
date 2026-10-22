package codex

import (
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"regexp"
)

const hostToolNamespace = "gormlin"

var hostToolName = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

type dynamicToolSpec struct {
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	InputSchema json.RawMessage   `json:"inputSchema,omitempty"`
	Tools       []dynamicToolSpec `json:"tools,omitempty"`
}

// Namespace keeps host tools distinct from Codex builtins. The installed
// ThreadResumeParams cannot replace declarations; enforcement is per dispatch.
func hostToolSpecs(control *seam.HostToolControl) ([]dynamicToolSpec, error) {
	out := []dynamicToolSpec{}
	if control == nil {
		return out, nil
	}
	if control.Execute == nil {
		return nil, fmt.Errorf("codex: host tool executor missing")
	}
	defs := make([]dynamicToolSpec, 0, len(control.Definitions))
	seen := map[string]bool{}
	for _, d := range control.Definitions {
		if !hostToolName.MatchString(d.Name) || seen[d.Name] || !json.Valid(d.InputSchema) {
			return nil, fmt.Errorf("codex: host tool definition unqualified")
		}
		seen[d.Name] = true
		defs = append(defs, dynamicToolSpec{Type: "function", Name: d.Name, Description: d.Description, InputSchema: d.InputSchema})
	}
	if len(defs) > 0 {
		out = append(out, dynamicToolSpec{Type: "namespace", Name: hostToolNamespace, Description: "Gormlin host tools, executed under this conversation's accepted operation.", Tools: defs})
	}
	return out, nil
}
