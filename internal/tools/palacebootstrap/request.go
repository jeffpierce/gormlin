package palacebootstrap

// request.go — strict decoding for palace_bootstrap's one action. Same header as
// family.go; a named split at a function boundary for the 300-line file limit.
//
// Gormlin-native; nothing ported.
//
// ★ THE REQUEST SHAPE IS NOT DECLARED HERE. internal/seam/palace_bootstrap.go is
// the canonical wire type, so this file's request struct embeds
// seam.PalaceBootstrapRequest and adds only `action`, which the seam struct has
// no field for because the bridge query carries it in the schema name instead.
// Every wire field a caller may send is therefore promoted from the one
// authoritative declaration, and this file cannot drift from it: adding a field to
// the seam request adds it here with no edit.
//
// ★ THE UNKNOWN-ROLE REFUSAL IS THIS DECODE, AND IT IS A CONTRACT REQUIREMENT
// RATHER THAN HYGIENE. "An unknown scope role key refuses rather than being
// ignored, so one typo cannot read the wrong database forever while every
// response looks healthy." encoding/json's DisallowUnknownFields applies to every
// object the decoder walks, including the nested `scope`, so `{"scope":{"personl":
// "sandy"}}` is refused here by name instead of arriving as an empty scope that
// composes with nothing. internal/palace/bootstrap_scope.go's header records the
// same division: the earlier implementation refused unknown keys by walking a raw map, and Gormlin
// refuses them by strict decoding at the wire boundary, which is this file and the
// bridge route.
//
// ★ THE FOUR LIMITS STAY POINTERS, because absent and zero are DIFFERENT requests
// here — the opposite of the sibling similarity leaf, and for a stated reason. The
// seam declares them as pointers so "an explicit 0 (meaning 'no entries from this
// arm') is distinguishable from 'not supplied' (meaning 'use the contract
// default')", and internal/palace's resolveBootstrapLimit reads exactly that
// distinction: a nil takes the default, an explicit 0 is a valid request for an
// empty arm. Flattening them to ints here would silently turn "give me no session
// stubs" into "give me the default three".

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const actionBootstrap = "bootstrap"

// bootstrapRequest is action `bootstrap`, the family's only action: the seam
// request plus the action discriminator.
type bootstrapRequest struct {
	Action string `json:"action"`
	seam.PalaceBootstrapRequest
}

// decodeBootstrap applies the request bound, then the strict shape. The bound is
// checked first so an oversized payload is refused before it is parsed.
func decodeBootstrap(raw []byte) (bootstrapRequest, error) {
	if len(raw) > maxArguments {
		return bootstrapRequest{}, invalid("Palace bootstrap arguments exceed the request bound")
	}
	var p bootstrapRequest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&p); err != nil {
		return bootstrapRequest{}, invalid("Palace bootstrap arguments are invalid; bootstrap takes action, " +
			"profile, scope (personal, shared, about, project, sessions, handoff), session_limit, " +
			"project_limit, recent_limit and context_limit only")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return bootstrapRequest{}, invalid("trailing Palace bootstrap arguments")
	}
	if p.Action != actionBootstrap {
		return bootstrapRequest{}, invalid("action must be bootstrap")
	}
	return p, nil
}

// request hands the seam request to the service unchanged: the promoted fields ARE
// the seam request, so there is no conversion step in which a value could be
// altered — in particular the four limit pointers keep the absent-versus-zero
// distinction the service reads, and a nil Scope stays nil so the service's
// "neither profile nor scope" refusal sees absence as absence.
func (p bootstrapRequest) request() seam.PalaceBootstrapRequest {
	return p.PalaceBootstrapRequest
}
