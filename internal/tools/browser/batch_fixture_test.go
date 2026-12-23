package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// batchPage is a page whose elements, document and script answers a test
// sets. did lists what reached it, in order.
type batchPage struct {
	fixedSnapshotDOM
	documentCaptureHost
	document seam.BrowserReadContext
	present  map[string]bool
	did      []string
	polls    int
	onPoll   func(polls int)
	onClick  func(selector string)
	target   string
	keyErr   error
	script   func(string) dom.Evaluation
}

func newBatchPage(selectors ...string) *batchPage {
	p := &batchPage{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, present: map[string]bool{}, document: pageDocument("1")}
	for _, selector := range selectors {
		p.present[selector] = true
	}
	return p
}

func pageDocument(id string) seam.BrowserReadContext {
	return seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: id}
}

func (p *batchPage) record(what string) { p.did = append(p.did, what) }

func (p *batchPage) ReadViewport(context.Context, *seam.BrowserReadContext) (dom.ViewportRead, error) {
	return dom.ViewportRead{Context: p.document}, nil
}

func (p *batchPage) ResolveTarget(_ context.Context, selector string) (Target, error) {
	if !p.present[selector] {
		return Target{}, &dom.NativeReadError{Code: "evaluation_failed"}
	}
	p.target = selector
	return Target{Context: p.document, URL: "https://example.test/"}, nil
}

func (p *batchPage) Evaluate(ctx context.Context, script string) (dom.Evaluation, error) {
	if err := ctx.Err(); err != nil {
		return dom.Evaluation{}, err
	}
	if _, rest, polled := strings.Cut(script, "document.querySelector("); polled {
		p.polls++
		if p.onPoll != nil {
			p.onPoll(p.polls)
		}
		var selector string
		_ = json.NewDecoder(strings.NewReader(rest)).Decode(&selector)
		value, _ := json.Marshal(p.present[selector])
		return dom.Evaluation{Context: p.document, Type: "boolean", Value: string(value)}, ctx.Err()
	}
	p.record("evaluate")
	if p.script != nil {
		return p.script(script), nil
	}
	return dom.Evaluation{Context: p.document, Type: "number", Value: "1"}, nil
}

func (p *batchPage) SelectOption(_ context.Context, selector, _, _, _ string) (dom.OptionSelection, error) {
	p.record("select " + selector)
	return dom.OptionSelection{Context: p.document, Matched: true, Verified: true}, nil
}

func (p *batchPage) ExtractPage(_ context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	p.record("read")
	return "tab:7", dom.Extraction{Kind: req.Kind, Text: p.text, URL: "https://example.test/", Context: p.document}, nil
}

func (p *batchPage) ConfirmsInputDelivery() bool                       { return true }
func (p *batchPage) MouseMove(context.Context, float64, float64) error { return nil }
func (p *batchPage) MouseClick(context.Context, float64, float64) error {
	p.record("click " + p.target)
	if p.onClick != nil {
		p.onClick(p.target)
	}
	return nil
}
func (p *batchPage) Key(context.Context, KeyEvent) error {
	p.record("key " + p.target)
	return p.keyErr
}

// batchAsks answers the operator's card.
type batchAsks struct {
	*toolperm.Authority
	allow bool
	asked []string
	open  func()
}

func (a *batchAsks) Ask(_ context.Context, req toolperm.Request, _ toolperm.Verdict, _ string) (toolperm.Decision, error) {
	a.asked = append(a.asked, req.Subject()+" "+req.Preview)
	if a.open != nil {
		a.open()
	}
	if a.allow {
		return toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}, nil
	}
	return toolperm.Decision{Choice: toolperm.ChoiceDeny, Reason: "no, leave it"}, nil
}

type batchRig struct {
	page     *batchPage
	family   *Family
	asks     *batchAsks
	registry *tools.Registry
	logs     bytes.Buffer
	ctx      context.Context
	parked   int
	entered  int
}

func newBatchRig(t *testing.T, page *batchPage, rules ...seam.PermissionRule) *batchRig {
	t.Helper()
	rig := &batchRig{page: page}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&rig.logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	authority, err := toolperm.New(toolperm.Deps{Config: fileRulesConfig{}, Questions: askuser.New(),
		Security: func() (seam.SecurityConfig, uint64) { return seam.SecurityConfig{Permissions: rules}, 1 }})
	if err != nil {
		t.Fatal(err)
	}
	rig.asks = &batchAsks{Authority: authority}
	rig.family = &Family{DOM: page, Host: page, Snapshots: readsnap.New(readsnap.Options{}),
		Objects:       &objects.Store{Root: filepath.Join(t.TempDir(), "objects")},
		AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}
	rig.registry = tools.NewRegistry(tools.TierPolicy{})
	rig.registry.SetPermissions(rig.asks, nil)
	rig.registry.MustMountFamily(tools.BrowserFamily, tools.Member{Def: FamilyDefinition(), Handler: rig.family.Dispatch})
	rig.ctx = tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1",
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull},
		AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "chat"}},
		EnterTool: func(_ context.Context, _ string, wait bool) (func(context.Context) error, error) {
			if wait && rig.entered > 0 {
				return nil, errors.New("a step waited for its own batch to finish")
			}
			if !wait {
				rig.entered++
			}
			return func(context.Context) error { return nil }, nil
		},
		ParkForOperator: func(context.Context, string) (func(context.Context) error, error) {
			rig.parked++
			return func(context.Context) error { return nil }, nil
		}})
	return rig
}

func rule(subject string, level seam.PermissionLevel) seam.PermissionRule {
	return seam.PermissionRule{Subject: subject, Scope: "*", Agent: "*", Level: level}
}

func (r *batchRig) run(t *testing.T, ctx context.Context, steps string) (tools.ToolResult, batchSummary) {
	t.Helper()
	result, err := r.registry.Run(ctx, tools.ToolCall{ID: "call-1", Name: "browser", Arguments: json.RawMessage(`{"action":"batch","actions":[` + steps + `]}`)})
	if err != nil {
		t.Fatal(err)
	}
	var summary batchSummary
	if len(result.Blocks) > 0 && result.Blocks[0].Type == tools.BlockTypeJSON {
		if err := json.Unmarshal(result.Blocks[0].Data, &summary); err != nil {
			t.Fatal(err)
		}
	}
	return result, summary
}

func (r *batchRig) wantDid(t *testing.T, want ...string) {
	t.Helper()
	if got := strings.Join(r.page.did, ","); got != strings.Join(want, ",") {
		t.Fatalf("page saw %q, want %q", got, want)
	}
}

func statuses(summary batchSummary) string {
	var out []string
	for _, step := range summary.Steps {
		out = append(out, step.Status)
	}
	return strings.Join(out, ",")
}

// receipt is the batch's one INFO line.
func (r *batchRig) receipt(t *testing.T) map[string]any {
	t.Helper()
	var found []map[string]any
	for _, line := range strings.Split(r.logs.String(), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "browser batch" {
			found = append(found, record)
		}
	}
	if len(found) != 1 || found[0]["level"] != "INFO" {
		t.Fatalf("batch receipts = %v, want one at INFO", found)
	}
	return found[0]
}
