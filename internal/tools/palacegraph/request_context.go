package palacegraph

// request_context.go — strict decoding and the per-action field partition for the
// two read-only actions ruling 23 adds to palace_graph. Same header as family.go;
// split at a function boundary for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// Two rules are enforced here and nothing else is:
//
//   - Strict decoding. Unknown and trailing fields are refused, and each action
//     decodes into its OWN struct, so the field partition is enforced by the
//     decoder rather than by a list of exclusions: `memory_id`, `direction`,
//     `offset`, `limit` and every mutation field are unknown fields to a context
//     or expand request, and `seed_ids`, `depth`, `mode`, `intent` and the two
//     caps are unknown fields to query, link and unlink. An accepted field that
//     does nothing is an unobserved state.
//   - Nothing semantic. The database name, the seed set, depth, mode, intent and
//     the two required caps have exactly one authority —
//     internal/palace/graph_context_wire.go, under
//     contracts/catalog/palace-crosslink.v1.md — and its typed cause is what a
//     caller gets. Restating any of those rules here would create a second
//     definition that can drift, and a refusal whose cause is this leaf's guess
//     rather than the stage's fact.
//
// The caps are pointers on purpose: a zero cap is a valid instruction ("take
// nothing") and an absent cap is a refusal, so the two must stay distinguishable
// all the way to the service.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type contextRequest struct {
	Action   string  `json:"action"`
	Database string  `json:"database"`
	SeedIDs  []int64 `json:"seed_ids"`
	Depth    int     `json:"depth"`
	Mode     string  `json:"mode"`
}

type expandRequest struct {
	Action         string  `json:"action"`
	Database       string  `json:"database"`
	SeedIDs        []int64 `json:"seed_ids"`
	Intent         string  `json:"intent"`
	FanoutCap      *int    `json:"fanout_cap"`
	VisitedNodeCap *int    `json:"visited_node_cap"`
}

func decodeContext(raw []byte) (contextRequest, error) {
	var p contextRequest
	if err := strictDecode(raw, &p, "context"); err != nil {
		return contextRequest{}, err
	}
	if p.Action != "context" {
		return contextRequest{}, invalid("action must be context")
	}
	return p, nil
}

func decodeExpand(raw []byte) (expandRequest, error) {
	var p expandRequest
	if err := strictDecode(raw, &p, "expand"); err != nil {
		return expandRequest{}, err
	}
	if p.Action != "expand" {
		return expandRequest{}, invalid("action must be expand")
	}
	return p, nil
}

// strictDecode is the one decode both actions share: the request bound first, then
// unknown-field and trailing-JSON refusal. action names the caller in the refusal
// so the message says which shape was rejected.
func strictDecode(raw []byte, target any, action string) error {
	if len(raw) > maxArguments {
		return invalid("Palace graph " + action + " arguments exceed the request bound")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("Palace graph " + action + " arguments are invalid; " + action +
			" takes action, database, seed_ids and its own options only")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace graph " + action + " arguments")
	}
	return nil
}

// query copies the seed list so the service never holds the decoder's slice.
func (p contextRequest) query() seam.PalaceGraphContextQuery {
	return seam.PalaceGraphContextQuery{Database: p.Database,
		SeedIDs: append([]int64(nil), p.SeedIDs...), Depth: p.Depth, Mode: p.Mode}
}

func (p expandRequest) query() seam.PalaceGraphExpandQuery {
	out := seam.PalaceGraphExpandQuery{Database: p.Database,
		SeedIDs: append([]int64(nil), p.SeedIDs...), Intent: p.Intent}
	if p.FanoutCap != nil {
		fanout := *p.FanoutCap
		out.FanoutCap = &fanout
	}
	if p.VisitedNodeCap != nil {
		visited := *p.VisitedNodeCap
		out.VisitedNodeCap = &visited
	}
	return out
}
