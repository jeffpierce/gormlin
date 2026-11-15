package ollama

import (
	"encoding/json"
	"strings"

	"github.com/jeffpierce/gormlin/internal/ollamatags"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// showWire is the part of /api/show dispatch reads for the exact model.
type showWire struct {
	RemoteModel  string                     `json:"remote_model"`
	RemoteHost   string                     `json:"remote_host"`
	Size         int64                      `json:"size"`
	Modelfile    string                     `json:"modelfile"`
	Capabilities []string                   `json:"capabilities"`
	Parameters   string                     `json:"parameters"`
	ModelInfo    map[string]json.RawMessage `json:"model_info"`
	Details      struct {
		ContextLength *int64 `json:"context_length"`
	} `json:"details"`
}

// dispatchFacts are what dispatch observed about the exact model before
// sending. Zero values mean "not observed", never "absent".
type dispatchFacts struct {
	tools        toolsDecision
	showObserved bool
	// trainedContext is the model's trained maximum (model_info
	// *.context_length). The daemon may run the model with less.
	trainedContext  int64
	modelSize       int64
	modelSizeSource string
	kvProfile       kvCacheProfile
	parameters      ollamatags.Parameters
	// destination is where the daemon reported the model runs; it rides on
	// the usage effect so valuation prices a local run at no cost.
	destination seam.ObservedDestination
}

func (s showWire) facts() dispatchFacts {
	f := dispatchFacts{tools: toolsDecisionFor(s.Capabilities), showObserved: true,
		modelSize: s.Size, kvProfile: parseKVCacheProfile(s.ModelInfo), parameters: ollamatags.ShowParameters(s.Parameters)}
	if s.Size > 0 {
		f.modelSizeSource = "api_show"
	}
	if s.Details.ContextLength != nil && *s.Details.ContextLength > 0 {
		f.trainedContext = *s.Details.ContextLength
	}
	// Use the same architecture precedence as the KV facts. Ambiguous suffixes
	// cannot replace the details fallback with an arbitrary map-iteration value.
	if raw, ok := modelInfoValue(s.ModelInfo, "context_length"); ok {
		var value int64
		if json.Unmarshal(raw, &value) == nil && value > 0 {
			f.trainedContext = value
		}
	}
	return f
}

// localBlobSource recognizes a positive local-weight fact in Ollama's current
// show response. An absent Modelfile or an unrecognized FROM value is unknown.
func localBlobSource(modelfile string) bool {
	for _, line := range strings.Split(modelfile, "\n") {
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		source := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		if len(source) >= 2 && ((source[0] == '"' && source[len(source)-1] == '"') || (source[0] == '\'' && source[len(source)-1] == '\'')) {
			source = source[1 : len(source)-1]
		}
		normalized := strings.ToLower(strings.ReplaceAll(source, `\`, "/"))
		absolute := strings.HasPrefix(normalized, "/") || (len(normalized) >= 3 && normalized[1] == ':' && normalized[2] == '/')
		parts := strings.Split(normalized, "/")
		if !absolute || len(parts) < 3 || parts[len(parts)-3] != "models" || parts[len(parts)-2] != "blobs" {
			return false
		}
		leaf := parts[len(parts)-1]
		if len(leaf) != len("sha256:")+64 || (!strings.HasPrefix(leaf, "sha256:") && !strings.HasPrefix(leaf, "sha256-")) {
			return false
		}
		for _, r := range leaf[len("sha256:"):] {
			if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') {
				return false
			}
		}
		return true
	}
	return false
}
