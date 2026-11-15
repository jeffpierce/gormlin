package workexecution

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// boundedError preserves independent joined causes without dumping provider
// bodies or paths. Redaction precedes truncation so a cut token is not exposed.
func boundedError(err error) string {
	var parts []string
	var visit func(error, int)
	visit = func(current error, depth int) {
		if current == nil || depth > 12 || len(parts) >= 6 {
			return
		}
		switch e := current.(type) {
		case stageError:
			parts = append(parts, "stage="+e.stage)
			visit(e.err, depth+1)
		case seam.TypedError:
			parts = append(parts, fmt.Sprintf("code=%s cause=%s source=%s", e.Code, e.UnderlyingCause.Type, e.UnderlyingCause.Source))
		case *seam.TypedError:
			if e != nil {
				visit(*e, depth+1)
			}
		case *os.PathError:
			parts = append(parts, "filesystem_operation="+e.Op)
			visit(e.Err, depth+1)
		case *os.LinkError:
			parts = append(parts, "filesystem_operation="+e.Op)
			visit(e.Err, depth+1)
		case *json.SyntaxError:
			parts = append(parts, fmt.Sprintf("json_syntax offset=%d cause=%s", e.Offset, e.Error()))
		case *json.UnmarshalTypeError:
			parts = append(parts, fmt.Sprintf("json_type offset=%d expected=%v", e.Offset, e.Type))
		case interface{ Unwrap() []error }:
			for _, child := range e.Unwrap() {
				visit(child, depth+1)
			}
		case interface{ Unwrap() error }:
			visit(e.Unwrap(), depth+1)
		case interface{ Code() int }:
			parts = append(parts, fmt.Sprintf("type=%T code=%d", e, e.Code()))
		default:
			parts = append(parts, fmt.Sprintf("type=%T cause=%s", current, current.Error()))
		}
	}
	visit(err, 0)
	for i, part := range parts {
		safe, _ := diag.RedactOperatorSummary(part)
		parts[i] = trim(strings.Join(strings.Fields(safe), " "), 160)
	}
	return trim(strings.Join(parts, "; "), 768)
}
