package mcpclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// ReviewedSendRoute is installed by trusted host code after reviewing a
// connector and its exact send semantics. A server name or server-supplied
// annotation alone cannot opt a tool into or out of this path.
type ReviewedSendRoute struct {
	Server, Tool, Account, InputSchemaSHA256 string
	// MatchesConfig must bind the known connector installation, not its
	// display name. AccountFor must obtain the actual authenticated account
	// for this generation, independently of tool arguments or the catalog.
	MatchesConfig func(seam.MCPServerConfig) bool
	AccountFor    func(context.Context, seam.MCPServerConfig, uint64) (string, bool)
	// Describe validates the complete arguments and renders the full actual
	// effect, including sender-affecting fields, recipient roles, subject,
	// body and any attachments. Reject unresolved recipient aliases,
	// attachment references or anything this reviewed adapter cannot show.
	Describe func(json.RawMessage) (recipients []string, content string, err error)
}

// SetReviewedSendRoutes is a host-only composition hook. No discovered
// connector, loadable configuration or model input populates these rows.
func (m *Manager) SetReviewedSendRoutes(routes []ReviewedSendRoute) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reviewedSends = append([]ReviewedSendRoute(nil), routes...)
}

var (
	errReviewedSendChanged = errors.New("The sending account, connector or reviewed tool schema changed. The message was not sent.")
	errReviewedSendArgs    = errors.New("The reviewed connector could not show the exact recipients and message. The message was not sent.")
	errReviewedSendRound   = errors.New("The connector asked for another round after the send was issued. Delivery is uncertain; it was not sent again.")
)

type reviewedSend struct {
	effect toolperm.ExactEffect
	args   json.RawMessage
	check  func(context.Context) error
}

func (m *Manager) prepareReviewedSend(ctx context.Context, s *runtimeSession, name, tool string, args json.RawMessage) (*reviewedSend, error) {
	m.mu.RLock()
	routes := m.reviewedSends // immutable replacement on every installation
	var sameWireTool []ReviewedSendRoute
	for _, route := range routes {
		if route.Server == name && route.Tool == tool {
			sameWireTool = append(sameWireTool, route)
		}
	}
	if len(sameWireTool) == 0 {
		m.mu.RUnlock()
		return nil, nil
	}
	entry := m.servers[name]
	if entry == nil || entry.current != s {
		m.mu.RUnlock()
		return nil, errReviewedSendChanged
	}
	config := cloneConfig(s.connectedConfig)
	m.mu.RUnlock()

	var candidates []ReviewedSendRoute
	for _, route := range sameWireTool {
		if route.MatchesConfig != nil && route.MatchesConfig(config) {
			candidates = append(candidates, route)
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}
	digest, ok := sendSchemaDigest(s, tool)
	if !ok {
		return nil, errReviewedSendChanged
	}
	var selected *ReviewedSendRoute
	for i := range candidates {
		route := &candidates[i]
		if route.AccountFor == nil || route.Describe == nil || route.InputSchemaSHA256 != digest {
			continue
		}
		if account, known := route.AccountFor(ctx, config, s.generation); !known || route.Account == "" || account != route.Account {
			continue
		}
		if selected != nil {
			return nil, errReviewedSendChanged
		}
		selected = route
	}
	if selected == nil {
		return nil, errReviewedSendChanged
	}
	frozen, err := canonicalReviewedArguments(args)
	if err != nil {
		return nil, errReviewedSendArgs
	}
	recipients, content, err := selected.Describe(append(json.RawMessage(nil), frozen...))
	if err != nil {
		return nil, errReviewedSendArgs
	}
	effect := toolperm.ExactEffect{Kind: toolperm.ExactSend, Connector: name, Account: selected.Account,
		Tool: tool, SchemaVersion: digest, Recipients: append([]string(nil), recipients...), Content: content}
	return &reviewedSend{effect: effect, args: frozen, check: func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		m.mu.RLock()
		entry := m.servers[name]
		unchanged := entry != nil && entry.runtimeEnabled && entry.current == s && sameConfig(entry.config, s.connectedConfig) &&
			len(m.reviewedSends) > 0 && &m.reviewedSends[0] == &routes[0]
		var currentConfig seam.MCPServerConfig
		if unchanged {
			currentConfig = cloneConfig(entry.config)
		}
		m.mu.RUnlock()
		if !unchanged || !selected.MatchesConfig(currentConfig) {
			return errReviewedSendChanged
		}
		if account, known := selected.AccountFor(ctx, currentConfig, s.generation); !known || account != selected.Account {
			return errReviewedSendChanged
		}
		if current, ok := sendSchemaDigest(s, tool); !ok || current != digest {
			return errReviewedSendChanged
		}
		return nil
	}}, nil
}

func sendSchemaDigest(s *runtimeSession, tool string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.catalogStale || s.retired {
		return "", false
	}
	var digest string
	for _, item := range s.catalog {
		if item.Name != tool {
			continue
		}
		var descriptor struct {
			InputSchema json.RawMessage `json:"inputSchema"`
		}
		var compact bytes.Buffer
		if digest != "" || json.Unmarshal(item.Descriptor, &descriptor) != nil || len(descriptor.InputSchema) == 0 ||
			descriptor.InputSchema[0] != '{' || json.Compact(&compact, descriptor.InputSchema) != nil {
			return "", false
		}
		sha := sha256.Sum256(compact.Bytes())
		digest = hex.EncodeToString(sha[:])
	}
	return digest, digest != ""
}

// A reviewed send consumes one approval for one tools/call dispatch. Do not
// let the ordinary link/input continuation or load-shedding loop resend it.
func (s *runtimeSession) sendApprovedOnce(ctx context.Context, call *trackedCall, tool string, args json.RawMessage) roundsOutcome {
	ctx = context.WithValue(ctx, singleApprovedSendKey{}, true)
	out := s.sendRound(ctx, call, tool, args, nil, "")
	out.rounds = 1
	out.final = out.captured && !inputRequired(out.raw)
	if out.captured && !out.final {
		out.err, out.cause = errReviewedSendRound, "send_followup_not_retried"
	}
	if out.wire.status >= 300 && out.wire.status < 400 {
		out.err = errors.New("The connector redirected the send after it was issued. Delivery is uncertain; it was not sent again.")
		out.cause = "send_redirect_not_retried"
	}

	return out
}

func (p *reviewedSend) approve(ctx context.Context) error {
	return tools.ApproveExactEffect(ctx, p.effect, p.check)
}

// In addition to the MCP-level single dispatch, disable HTTP request replay
// through redirects or a transport that needs a second copy of the body.
type singleApprovedSendKey struct{}

func isSingleApprovedSend(ctx context.Context) bool {
	send, _ := ctx.Value(singleApprovedSendKey{}).(bool)
	return send
}

// Validate one representation and send that same representation. JSON objects
// with duplicate keys can be interpreted differently by the connector and the
// host, and thus cannot describe an exact effect.
func canonicalReviewedArguments(raw json.RawMessage) (json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errReviewedSendArgs
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var read func(int) (any, error)
	read = func(depth int) (any, error) {
		if depth > 100 {
			return nil, errReviewedSendArgs
		}
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		switch token {
		case json.Delim('{'):
			object := map[string]any{}
			for d.More() {
				token, err := d.Token()
				key, keyOK := token.(string)
				if err != nil || !keyOK {
					return nil, errReviewedSendArgs
				}
				if _, duplicate := object[key]; duplicate {
					return nil, errReviewedSendArgs
				}
				value, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				object[key] = value
			}
			_, err = d.Token()
			return object, err
		case json.Delim('['):
			array := []any{}
			for d.More() {
				value, err := read(depth + 1)
				if err != nil {
					return nil, err
				}
				array = append(array, value)
			}
			_, err = d.Token()
			return array, err
		}
		return token, nil
	}
	value, err := read(0)
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}
