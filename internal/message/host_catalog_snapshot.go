package message

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
)

func copiedHostDefinitions(registry *tools.Registry) []seam.ToolDefinition {
	if registry == nil {
		return nil
	}
	registered := palace.ModelFacingDefinitions(registry.Definitions())
	out := make([]seam.ToolDefinition, 0, len(registered))
	for _, d := range registered {
		out = append(out, seam.ToolDefinition{Name: d.Name, Description: d.Description, InputSchema: append(json.RawMessage(nil), d.InputSchema...)})
	}
	return out
}

func hostCatalogFingerprint(definitions []seam.ToolDefinition) (seam.ToolCatalogFingerprint, error) {
	canonical := make([]seam.ToolDefinition, len(definitions))
	copy(canonical, definitions)
	sort.Slice(canonical, func(i, j int) bool { return canonical[i].Name < canonical[j].Name })
	for i := range canonical {
		var schema map[string]json.RawMessage
		if err := json.Unmarshal(canonical[i].InputSchema, &schema); err != nil || schema == nil {
			return seam.ToolCatalogFingerprint{}, fmt.Errorf("host tool schema is not an object")
		}
		// Canonicalize all object keys, including nested schema properties, without
		// changing the number tokens in schemas.
		var value any
		decoder := json.NewDecoder(bytes.NewReader(canonical[i].InputSchema))
		decoder.UseNumber()
		if err := decoder.Decode(&value); err != nil {
			return seam.ToolCatalogFingerprint{}, err
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return seam.ToolCatalogFingerprint{}, err
		}
		canonical[i].InputSchema = raw
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return seam.ToolCatalogFingerprint{}, err
	}
	sum := sha256.Sum256(raw)
	return seam.ToolCatalogFingerprint{Digest: hex.EncodeToString(sum[:]), Count: len(canonical)}, nil
}
