package palacesimilarity

// request.go — strict decoding and the per-action field partition for
// palace_similarity's two actions. Same header as family.go; a named split at a
// function boundary for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// ★ THE REQUEST SHAPE IS NOT DECLARED HERE. internal/seam/palace_similarity.go is
// "the sole authoritative wire definition for
// gormlin.palace.similarity.neighbors.v1 and .stats.v1, and the palace_similarity
// agent tool's neighbors/stats actions", so each action embeds the seam's own
// request struct and adds only `action`, which the seam struct has no field for
// because the bridge query carries it in the schema name instead. Every wire field
// a caller may send is therefore promoted from the one authoritative declaration,
// and this file cannot drift from it: adding a field to a seam request adds it
// here with no edit.
//
// ★ ABSENT AND ZERO ARE THE SAME THING HERE, ON PURPOSE. Nothing in this file is
// a pointer. For similarity the seam's ZERO VALUE IS the contract's documented
// default and the service applies it: `limit` 0 means the default of 20 (the
// service's own `if limit <= 0 { limit = 20 }`), an empty `freshness` "defaults to
// stamped" (similarityNormalizeFreshness), and `include_archived`,
// `reciprocal_only` and `min_score` are documented as off/unfiltered at zero. A
// pointer here would let this leaf see a distinction the service does not have,
// and the only use for it would be to fill a default the service already owns.
//
// ★ THE PARTITION IS THE DECODER'S, NOT A LIST OF EXCLUSIONS. Each action decodes
// into its own struct with DisallowUnknownFields, so `memory_id`, `limit`,
// `include_archived`, `min_score` and `reciprocal_only` are unknown fields on a
// `stats` call. An accepted field that does nothing is an unobserved state: a
// caller who sent `min_score` to `stats` is told, rather than reading counts that
// ignored it.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	actionNeighbors = "neighbors"
	actionStats     = "stats"
)

// neighborsRequest is action `neighbors`: one source memory's derived
// neighborhood inside one explicitly named database.
type neighborsRequest struct {
	Action string `json:"action"`
	seam.PalaceSimilarityNeighborsRequest
}

// statsRequest is action `stats`: one database's built counts. It carries exactly
// database and freshness, so every neighbors-only field is refused here.
type statsRequest struct {
	Action string `json:"action"`
	seam.PalaceSimilarityStatsRequest
}

// actionProbe reads ONLY the action, so the handler can route to the right strict
// decode without the probe rejecting a field that belongs to the shape it has not
// chosen yet.
type actionProbe struct {
	Action string `json:"action"`
}

// decodeAction applies the request bound and reads the action, so an oversized
// payload is refused once before either shape is attempted.
func decodeAction(raw []byte) (string, error) {
	if len(raw) > maxArguments {
		return "", invalid("Palace similarity arguments exceed the request bound")
	}
	var probe actionProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", invalid("Palace similarity arguments are invalid JSON")
	}
	if probe.Action != actionNeighbors && probe.Action != actionStats {
		return "", invalid("action must be neighbors or stats")
	}
	return probe.Action, nil
}

func decodeNeighbors(raw []byte) (neighborsRequest, error) {
	var p neighborsRequest
	if err := strictDecode(raw, &p, actionNeighbors,
		"neighbors takes action, database, memory_id, limit, include_archived, min_score, reciprocal_only and freshness only"); err != nil {
		return neighborsRequest{}, err
	}
	if p.Action != actionNeighbors {
		return neighborsRequest{}, invalid("action must be neighbors")
	}
	return p, nil
}

func decodeStats(raw []byte) (statsRequest, error) {
	var p statsRequest
	if err := strictDecode(raw, &p, actionStats,
		"stats takes action, database and freshness only"); err != nil {
		return statsRequest{}, err
	}
	if p.Action != actionStats {
		return statsRequest{}, invalid("action must be stats")
	}
	return p, nil
}

// strictDecode is the one decode both actions share: unknown-field and
// trailing-JSON refusal. action names the caller in the refusal so the message
// says which shape was rejected, and shape says what that shape accepts.
func strictDecode(raw []byte, target any, action, shape string) error {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return invalid("Palace similarity " + action + " arguments are invalid; " + shape)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace similarity " + action + " arguments")
	}
	return nil
}

// request hands the seam request to the service unchanged: the promoted fields
// ARE the seam request, so there is no conversion step in which a value could be
// altered.
func (p neighborsRequest) request() seam.PalaceSimilarityNeighborsRequest {
	return p.PalaceSimilarityNeighborsRequest
}

func (p statsRequest) request() seam.PalaceSimilarityStatsRequest {
	return p.PalaceSimilarityStatsRequest
}
