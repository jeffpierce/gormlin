package palacerecall

// request.go — strict decoding and the per-action field partition for
// palace_recall's two actions. Same header as family.go; a named split at a
// function boundary for CLAUDE.md's 300-line bound.
//
// W-native; no quarry provenance.
//
// ★ THE REQUEST SHAPE IS NOT DECLARED HERE. Ruling 34 is explicit:
// "RecallOptions lives in internal/seam/palace_recall.go, owned by the recall
// leaf ... This is the sole declaration; no other file may declare a second
// RecallOptions." So each action embeds the seam's own request struct and adds
// only `action`, which the seam struct has no field for because the bridge query
// carries it in the schema name instead. Every wire field a caller may send is
// therefore promoted from the one authoritative declaration, and this file
// cannot drift from it: adding a field to seam.RecallOptions adds it here with
// no edit.
//
// ★ ABSENT AND ZERO ARE THE SAME THING HERE, ON PURPOSE. Nothing in this file is
// a pointer, unlike internal/tools/palaceindex and palacegraph, because for
// recall the seam's ZERO VALUE IS the contract's documented default and stage 0
// applies it: "a caller sending 0 gets the default, never an empty page"
// (seam.RecallOptions, limit); an empty archive "is not a fourth option: an empty
// string defaults to PalaceRecallArchiveActive"; both graph gates are "off by
// default"; and GraphTopN "defaults to 5 at depth 1 when zero". A pointer here
// would let this leaf see a distinction the stage does not have, and the only use
// for it would be to fill a default the stage already owns.
//
// ★ THE PARTITION IS THE DECODER'S, NOT A LIST OF EXCLUSIONS. Each action
// decodes into its own struct with DisallowUnknownFields, so `databases` is an
// unknown field on a `single` call and `database` is an unknown field on a
// `many` call. That is what "no implicit default database" costs at the edge: a
// caller who sent the wrong one is told, rather than served a page against a
// database it never named.

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	actionSingle = "single"
	actionMany   = "many"
)

// singleRequest is action `single`: one explicitly named database, scope
// database_local_single_call.
type singleRequest struct {
	Action string `json:"action"`
	seam.PalaceRecallSingleRequest
}

// manyRequest is action `many`: an explicitly named set, scope
// database_global_multi_call.
type manyRequest struct {
	Action string `json:"action"`
	seam.PalaceRecallManyRequest
}

// actionProbe reads ONLY the action, so the handler can route to the right
// strict decode. It tolerates the other fields deliberately: a `single` call's
// `database` must not be reported as an unknown field by the probe that has not
// yet chosen a shape. The chosen shape then rejects everything that is not its
// own.
type actionProbe struct {
	Action string `json:"action"`
}

// decodeAction applies the request bound and reads the action. The bound is
// checked here so an oversized payload is refused once, before either shape is
// attempted.
func decodeAction(raw []byte) (string, error) {
	if len(raw) > maxArguments {
		return "", invalid("Palace recall arguments exceed the request bound")
	}
	var probe actionProbe
	if err := json.Unmarshal(raw, &probe); err != nil {
		return "", invalid("Palace recall arguments are invalid JSON")
	}
	if probe.Action != actionSingle && probe.Action != actionMany {
		return "", invalid("action must be single or many")
	}
	return probe.Action, nil
}

func decodeSingle(raw []byte) (singleRequest, error) {
	var p singleRequest
	if err := strictDecode(raw, &p, actionSingle,
		"single takes action, database, query and the recall options only"); err != nil {
		return singleRequest{}, err
	}
	if p.Action != actionSingle {
		return singleRequest{}, invalid("action must be single")
	}
	return p, nil
}

func decodeMany(raw []byte) (manyRequest, error) {
	var p manyRequest
	if err := strictDecode(raw, &p, actionMany,
		"many takes action, databases, query and the recall options only"); err != nil {
		return manyRequest{}, err
	}
	if p.Action != actionMany {
		return manyRequest{}, invalid("action must be many")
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
		return invalid("Palace recall " + action + " arguments are invalid; " + shape)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return invalid("trailing Palace recall " + action + " arguments")
	}
	return nil
}

// request hands the seam struct to the service unchanged: the promoted fields
// ARE the seam request, so there is no conversion step in which a value could be
// altered.
func (p singleRequest) request() seam.PalaceRecallSingleRequest {
	return p.PalaceRecallSingleRequest
}

// request copies the name set so the service never holds the decoder's slice. An
// absent `databases` stays nil rather than becoming an empty slice, so the
// stage's own "at most 16, explicitly named" refusal sees absence as absence.
func (p manyRequest) request() seam.PalaceRecallManyRequest {
	out := p.PalaceRecallManyRequest
	if p.Databases != nil {
		out.Databases = append([]string(nil), p.Databases...)
	}
	return out
}
