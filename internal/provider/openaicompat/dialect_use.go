package openaicompat

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Adapter) dispatchLog(req seam.DispatchRequest) *slog.Logger {
	return a.log.With("operation_id", req.Command.OperationID, "trace_id", req.Command.TraceID,
		"account_id", a.binding.AccountID, "route_instance_id", a.binding.RouteInstanceID,
		"route_generation", a.binding.RouteGeneration, "model", a.binding.VendorModelID,
		"config_revision", req.Command.ConfigRevision)
}

// dialectGroup lists every dialect field as name=state:value; an unknown field
// reads "unknown:assumed" so assumptions are visible in the receipt.
func dialectGroup(d compatdialect.Dialect) slog.Attr {
	attrs := make([]any, 0, 6)
	for _, nf := range d.Fields() {
		v := string(nf.Field.State) + ":" + nf.Field.Value
		if !nf.Field.Known() {
			v = "unknown:assumed"
		}
		attrs = append(attrs, slog.String(nf.Name, v))
	}
	return slog.Group("dialect", attrs...)
}

// logRoute is the INFO receipt for one route choice.
func logRoute(ctx context.Context, l *slog.Logger, a *Adapter) {
	l.LogAttrs(ctx, slog.LevelInfo, "openaicompat route chosen",
		slog.Bool("receipt", true), slog.String("display_name", a.settings.DisplayName),
		slog.String("host_kind", a.settings.HostKind), slog.String("base_url_host", a.host),
		slog.Bool("host_routed", isHostRouted(a.binding.VendorModelID)), dialectGroup(a.settings.Dialect))
}

// requestOptions maps the dialect onto the shared Chat Completions encoder.
func requestOptions(ctx context.Context, l *slog.Logger, d compatdialect.Dialect) openai.ChatRequestOptions {
	opts := openai.ChatRequestOptions{Compat: true, TokenLimitParam: compatdialect.MaxTokens}
	if d.TokenLimitParam.Known() {
		opts.TokenLimitParam = d.TokenLimitParam.Value
	} else {
		l.DebugContext(ctx, "dialect assumed", "field", compatdialect.FieldTokenLimitParam, "assumed", opts.TokenLimitParam)
	}
	switch {
	// Historical probe observations of "always" came from requested usage.
	// Only an explicit declaration qualifies omission on that basis.
	case d.StreamUsage.State == compatdialect.Declared && d.StreamUsage.Is(compatdialect.UsageAlways), d.StreamUsage.Is(compatdialect.UsageAbsent):
		opts.OmitStreamUsage = true
	case !d.StreamUsage.Known():
		l.DebugContext(ctx, "dialect assumed", "field", compatdialect.FieldStreamUsage, "assumed", "send stream_options.include_usage")
	}
	if d.RequireParameters.Is(compatdialect.True) {
		opts.Extra = map[string]any{"provider": map[string]any{"require_parameters": true}}
		l.DebugContext(ctx, "request control mapped", "control", "provider.require_parameters", "sent", true)
	}
	return opts
}

// checkTools fails at the point of cause when the request carries tools and the
// operator explicitly declares the host cannot call them. An observed rejection
// from one probed model is not a host-wide veto. Unknown never blocks.
func checkTools(ctx context.Context, l *slog.Logger, a *Adapter, body []byte) error {
	var probe struct {
		Tools []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(body, &probe)
	if len(probe.Tools) == 0 {
		return nil
	}
	d := a.settings.Dialect
	if d.ToolCalling.State == compatdialect.Declared && d.ToolCalling.Is(compatdialect.Unsupported) {
		l.InfoContext(ctx, "openaicompat tools refused before sending", "receipt", true, "tool_count", len(probe.Tools),
			"field", compatdialect.FieldToolCalling, "state", d.ToolCalling.State, "request_sent", false)
		refusal := provider.Refuse("openaicompat", "tool_calling_unsupported_by_host").(*provider.RequestRefusal)
		refusal.Detail = a.name() + " is recorded as unable to call tools; the request carries " + strconv.Itoa(len(probe.Tools)) + " tool(s)"
		return refusal
	}
	if !d.ToolCalling.Known() {
		l.DebugContext(ctx, "dialect assumed", "field", compatdialect.FieldToolCalling, "assumed", "supported", "tool_count", len(probe.Tools))
	} else if d.ToolCalling.State == compatdialect.Observed {
		l.DebugContext(ctx, "model tool observation does not constrain host dispatch", "field", compatdialect.FieldToolCalling,
			"observed", d.ToolCalling.Value, "selected_model", a.binding.VendorModelID, "tool_count", len(probe.Tools))
	}
	return nil
}

// isHostRouted reports a model id the host itself resolves to a served model:
// openrouter/auto, a final segment of "auto", policy/ and dynamic/ names, and
// the :fastest / :cheapest suffixes.
func isHostRouted(model string) bool {
	m := strings.ToLower(model)
	last := m
	if i := strings.LastIndex(m, "/"); i >= 0 {
		last = m[i+1:]
	}
	return last == "auto" || strings.HasPrefix(m, "policy/") || strings.HasPrefix(m, "dynamic/") ||
		strings.Contains(m, ":fastest") || strings.Contains(m, ":cheapest")
}

// logServedModel records which model the host actually served. A host-routed id
// is logged at INFO; an ordinary id that came back different is noted at DEBUG.
func logServedModel(ctx context.Context, l *slog.Logger, requested, served string) {
	switch {
	case isHostRouted(requested):
		l.InfoContext(ctx, "host-routed model", "requested_model", requested, "served_model", served, "served_reported", served != "")
	case served != "" && served != requested:
		l.DebugContext(ctx, "served model differs from requested", "requested_model", requested, "served_model", served)
	}
}
