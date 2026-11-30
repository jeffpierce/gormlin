package openaicompat

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/provider/compatdialect"
	"github.com/jeffpierce/gormlin/internal/provider/openai"
)

// noteRoute records the route choice on the attempt: which host, and each
// dialect field as name=state:value, where an unknown field reads
// "unknown:assumed" so assumptions are visible in the event.
func noteRoute(u *diag.Unit, a *Adapter) {
	u.Set("display_name", a.settings.DisplayName)
	u.Set("host_kind", a.settings.HostKind)
	u.Set("base_url_host", a.host)
	u.Set("host_routed", isHostRouted(a.binding.VendorModelID))
	for _, nf := range a.settings.Dialect.Fields() {
		v := string(nf.Field.State) + ":" + nf.Field.Value
		if !nf.Field.Known() {
			v = "unknown:assumed"
		}
		u.Set("dialect."+nf.Name, v)
	}
}

// requestOptions maps the dialect onto the shared Chat Completions encoder.
func requestOptions(u *diag.Unit, d compatdialect.Dialect) openai.ChatRequestOptions {
	opts := openai.ChatRequestOptions{Compat: true, TokenLimitParam: compatdialect.MaxTokens}
	if d.TokenLimitParam.Known() {
		opts.TokenLimitParam = d.TokenLimitParam.Value
	} else {
		u.Set("assumed."+compatdialect.FieldTokenLimitParam, opts.TokenLimitParam)
	}
	switch {
	// Historical probe observations of "always" came from requested usage.
	// Only an explicit declaration qualifies omission on that basis.
	case d.StreamUsage.State == compatdialect.Declared && d.StreamUsage.Is(compatdialect.UsageAlways), d.StreamUsage.Is(compatdialect.UsageAbsent):
		opts.OmitStreamUsage = true
	case !d.StreamUsage.Known():
		u.Set("assumed."+compatdialect.FieldStreamUsage, "send stream_options.include_usage")
	}
	if d.RequireParameters.Is(compatdialect.True) {
		opts.Extra = map[string]any{"provider": map[string]any{"require_parameters": true}}
		u.Set("control.provider.require_parameters", true)
	}
	return opts
}

// checkTools fails at the point of cause when the request carries tools and the
// operator explicitly declares the host cannot call them. An observed rejection
// from one probed model is not a host-wide veto. Unknown never blocks.
func checkTools(u *diag.Unit, a *Adapter, body []byte) error {
	var probe struct {
		Tools []json.RawMessage `json:"tools"`
	}
	_ = json.Unmarshal(body, &probe)
	if len(probe.Tools) == 0 {
		return nil
	}
	d := a.settings.Dialect
	u.Set("tool_count", len(probe.Tools))
	if d.ToolCalling.State == compatdialect.Declared && d.ToolCalling.Is(compatdialect.Unsupported) {
		u.Set("tool_calling_state", string(d.ToolCalling.State))
		refusal := provider.Refuse("openaicompat", "tool_calling_unsupported_by_host").(*provider.RequestRefusal)
		refusal.Detail = a.name() + " is recorded as unable to call tools; the request carries " + strconv.Itoa(len(probe.Tools)) + " tool(s)"
		return refusal
	}
	if !d.ToolCalling.Known() {
		u.Set("assumed."+compatdialect.FieldToolCalling, "supported")
	} else if d.ToolCalling.State == compatdialect.Observed {
		// A model's observed tool support does not constrain host dispatch.
		u.Set("observed."+compatdialect.FieldToolCalling, d.ToolCalling.Value)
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

// noteServedModel records which model the host actually served, and whether
// that differs from the one requested (expected for a host-routed id).
func noteServedModel(u *diag.Unit, requested, served string) {
	u.Set("served_model", served)
	u.Set("served_reported", served != "")
	u.Set("served_differs", served != "" && served != requested)
}
