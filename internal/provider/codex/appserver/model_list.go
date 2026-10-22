package appserver

// The `model/list` request of the Codex app-server protocol: the provider's own
// list of the models it will accept, so nobody types a model id.
//
// Shapes below are the pinned protocol's ModelListParams / ModelListResponse /
// Model definitions, read from the schema this exact CLI generates with
// `codex app-server generate-json-schema --out <dir>`
// (codex_app_server_protocol.v2.schemas.json, definitions ModelListParams,
// ModelListResponse, Model, ReasoningEffortOption, ModelServiceTier). Only the
// fields this product consumes are decoded; an unknown field is ignored, which
// is what lets a newer catalog land without a transport change.
//
// Nothing here is a credential path: the request carries a cursor, a page size
// and a visibility flag, and the reply carries a catalog. No argument body and
// no reply body reaches a log line from this file.

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

// ModelListParams is the request. Every field is optional in the protocol, so
// each is a pointer: an absent value selects the server default instead of
// sending an empty override.
type ModelListParams struct {
	Cursor        *string `json:"cursor,omitempty"`
	IncludeHidden *bool   `json:"includeHidden,omitempty"`
	Limit         *uint32 `json:"limit,omitempty"`
}

// ReasoningEffortOption is one effort this model advertises.
type ReasoningEffortOption struct {
	ReasoningEffort string `json:"reasoningEffort"`
	Description     string `json:"description,omitempty"`
}

// ModelServiceTier is one service tier this model advertises.
type ModelServiceTier struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Model is one catalog row. Model is the slug a turn names (ThreadStartParams
// and TurnStartParams both carry `model`), and ID is the catalog identity;
// on the measured CLI they are equal, and the consumer pins Model.
type Model struct {
	ID                        string                  `json:"id"`
	Model                     string                  `json:"model"`
	DisplayName               string                  `json:"displayName"`
	Description               string                  `json:"description,omitempty"`
	Hidden                    bool                    `json:"hidden"`
	IsDefault                 bool                    `json:"isDefault"`
	DefaultReasoningEffort    string                  `json:"defaultReasoningEffort,omitempty"`
	SupportedReasoningEfforts []ReasoningEffortOption `json:"supportedReasoningEfforts,omitempty"`
	InputModalities           []string                `json:"inputModalities,omitempty"`
	ServiceTiers              []ModelServiceTier      `json:"serviceTiers,omitempty"`
}

// modelListPage decodes one reply. Data is a pointer so an absent `data` key is
// distinguishable from an observed empty catalog: the protocol requires the key,
// so its absence is drift and never an authoritative empty list.
type modelListPage struct {
	Data       *[]Model `json:"data"`
	NextCursor *string  `json:"nextCursor"`
}

// ModelListCause is the closed vocabulary this listing reports. It is a cause
// name, never provider text: the caller maps it onto its own reply vocabulary.
type ModelListCause string

const (
	// ModelListMethodAbsent means this executable's protocol has no model/list.
	ModelListMethodAbsent ModelListCause = "model_list_method_absent"
	// ModelListNotSignedIn means the server refused for want of a sign-in.
	ModelListNotSignedIn ModelListCause = "model_list_not_signed_in"
	// ModelListRefused is any other typed refusal from the server.
	ModelListRefused ModelListCause = "model_list_refused"
	// ModelListProtocolDrift means the reply did not match the pinned protocol.
	ModelListProtocolDrift ModelListCause = "model_list_protocol_drift"
	// ModelListUnbounded means paging did not terminate inside its bounds, so no
	// authoritative inventory was observed. A short list is never returned.
	ModelListUnbounded ModelListCause = "model_list_unbounded"
)

// ModelListError carries one closed cause out of a listing attempt.
type ModelListError struct{ Cause ModelListCause }

func (e *ModelListError) Error() string { return string(e.Cause) }

func modelListFailure(cause ModelListCause) error { return &ModelListError{Cause: cause} }

// ModelListOptions bounds one listing. Zero values select the defaults below.
type ModelListOptions struct {
	IncludeHidden bool
	PageSize      uint32
	MaxPages      int
	MaxModels     int
}

const (
	defaultModelListPageSize  = uint32(100)
	defaultModelListMaxPages  = 16
	defaultModelListMaxModels = 512
)

func (o ModelListOptions) resolved() ModelListOptions {
	if o.PageSize == 0 {
		o.PageSize = defaultModelListPageSize
	}
	if o.MaxPages <= 0 {
		o.MaxPages = defaultModelListMaxPages
	}
	if o.MaxModels <= 0 {
		o.MaxModels = defaultModelListMaxModels
	}
	return o
}

// ModelListRequester is the one transport capability this listing needs. *Conn
// satisfies it, so the listing never forks a second client or a second process.
type ModelListRequester interface {
	Do(ctx context.Context, method string, params, out any) error
}

// ModelListResult is what one bounded listing observed.
type ModelListResult struct {
	Models []Model
	Pages  int
}

// ListModels pages model/list to exhaustion inside its bounds and returns the
// whole catalog or an error. It never returns a partial page set as an
// inventory: running out of pages, rows, or cursor progress is ModelListUnbounded.
// A context deadline or cancellation is returned unwrapped, so the caller can
// tell "we stopped waiting" from "the server answered something unusable".
func ListModels(ctx context.Context, conn ModelListRequester, options ModelListOptions) (ModelListResult, error) {
	if conn == nil {
		return ModelListResult{}, modelListFailure(ModelListRefused)
	}
	opts := options.resolved()
	includeHidden := opts.IncludeHidden
	limit := opts.PageSize
	var cursor *string
	seen := map[string]struct{}{}
	result := ModelListResult{Models: make([]Model, 0, opts.PageSize)}
	for {
		if ctx != nil && ctx.Err() != nil {
			return ModelListResult{}, ctx.Err()
		}
		params := ModelListParams{Cursor: cursor, IncludeHidden: &includeHidden, Limit: &limit}
		var raw json.RawMessage
		if err := conn.Do(ctx, MethodModelList, params, &raw); err != nil {
			return ModelListResult{}, classifyModelListError(ctx, err)
		}
		page, err := decodeModelListPage(raw)
		if err != nil {
			return ModelListResult{}, err
		}
		result.Pages++
		result.Models = append(result.Models, *page.Data...)
		if len(result.Models) > opts.MaxModels {
			return ModelListResult{}, modelListFailure(ModelListUnbounded)
		}
		next := trimmedCursor(page.NextCursor)
		if next == "" {
			return result, nil
		}
		if _, repeated := seen[next]; repeated || result.Pages >= opts.MaxPages {
			return ModelListResult{}, modelListFailure(ModelListUnbounded)
		}
		seen[next] = struct{}{}
		cursor = &next
	}
}

// decodeModelListPage owns this reply's decode, so a malformed body is drift
// here instead of an opaque transport error string somewhere else. A row that
// names no model at all is drift: it could not be pinned by any consumer.
func decodeModelListPage(raw json.RawMessage) (modelListPage, error) {
	if len(raw) == 0 {
		return modelListPage{}, modelListFailure(ModelListProtocolDrift)
	}
	var page modelListPage
	if err := json.Unmarshal(raw, &page); err != nil || page.Data == nil {
		return modelListPage{}, modelListFailure(ModelListProtocolDrift)
	}
	for _, model := range *page.Data {
		if strings.TrimSpace(model.Model) == "" && strings.TrimSpace(model.ID) == "" {
			return modelListPage{}, modelListFailure(ModelListProtocolDrift)
		}
	}
	return page, nil
}

func trimmedCursor(cursor *string) string {
	if cursor == nil {
		return ""
	}
	return strings.TrimSpace(*cursor)
}

// classifyModelListError maps one transport or server failure onto the closed
// vocabulary. The server's message is read only to decide a cause name; no
// provider text is carried out of this function.
func classifyModelListError(ctx context.Context, err error) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var rpc rpcError
	if errors.As(err, &rpc) {
		if rpc.Code == codeMethodNotFound {
			return modelListFailure(ModelListMethodAbsent)
		}
		if signInRefusal(rpc.Message) {
			return modelListFailure(ModelListNotSignedIn)
		}
		return modelListFailure(ModelListRefused)
	}
	return modelListFailure(ModelListRefused)
}

// signInRefusalPhrases are the shapes a Codex refusal-for-want-of-sign-in takes.
// MEASURED (2026-09-22, codex-cli 0.155.0-alpha.16): model/list answers with a
// catalog and no error against a codex home holding no auth at all, so this
// classification is defensive and was not reproduced on that CLI. It exists so a
// version that does gate the catalog is named, not reported as merely refused.
var signInRefusalPhrases = []string{"not logged in", "not signed in", "sign in", "log in", "login required", "unauthorized", "unauthenticated"}

func signInRefusal(message string) bool {
	lowered := strings.ToLower(message)
	for _, phrase := range signInRefusalPhrases {
		if strings.Contains(lowered, phrase) {
			return true
		}
	}
	return false
}

var _ ModelListRequester = (*Conn)(nil)
