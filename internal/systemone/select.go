package systemone

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
)

// Which pinned build is the decision model is decided from what Ollama itself
// declares about the processor: after a decision model is loaded, /api/ps
// lists its total size and how much of it is in GPU (or Metal) memory
// (size_vram). Fully in GPU memory means the 4B; anything less means Ollama is
// running it on the CPU, where the 0.8B is used. Gormlin does no hardware
// detection of its own. Before any decision model has been loaded nothing is
// declared yet, so the first decision runs the 4B and reads the evidence after.

// evidence is the latest /api/ps declaration for a loaded decision model.
type evidence struct {
	kind       string
	model      string
	size       int64
	sizeVRAM   int64
	observedAt time.Time
	// decision is true when the evidence is a decision model's own entry.
	decision bool
}

// selection is the active decision model and why.
type selection struct {
	err  error
	spec routing.DecisionSpec
	kind string
	why  string
}

func processorOf(r resident) string {
	if r.Bytes > 0 && r.VRAMBytes >= r.Bytes {
		return routing.ProcessorGPU
	}
	return routing.ProcessorCPU
}

// observe records the processor Ollama declares and returns the evidence to
// decide by. A loaded decision model's own /api/ps entry decides (the 4B's
// when both are loaded). Before any has loaded, any other resident model
// counts: one with size_vram > 0 shows Ollama uses a GPU; models resident
// with size_vram 0 everywhere show it runs on the CPU. Evidence from a
// decision model is never replaced by another model's.
func (c *Client) observe(ctx context.Context) (ev evidence, gpuLoaded bool, err error) {
	models, err := c.loadedModels(ctx)
	if destinationFailure(err) != nil {
		return evidence{}, false, err
	}
	rg, rc := c.residencyIn(models, routing.DecisionGPU), c.residencyIn(models, routing.DecisionCPU)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case rg.Loaded:
		c.proc = evidence{kind: processorOf(rg), model: routing.DecisionGPU.Model, size: rg.Bytes, sizeVRAM: rg.VRAMBytes, observedAt: time.Now(), decision: true}
	case rc.Loaded:
		c.proc = evidence{kind: processorOf(rc), model: routing.DecisionCPU.Model, size: rc.Bytes, sizeVRAM: rc.VRAMBytes, observedAt: time.Now(), decision: true}
	case !c.proc.decision && len(models) > 0:
		c.proc = otherEvidence(models)
	}
	return c.proc, rg.Loaded, nil
}

// otherEvidence reads the processor from resident models that are not a
// decision model: GPU when any has GPU memory (the one with the most), CPU
// when none does (the largest is named).
func otherEvidence(models []psModel) evidence {
	best := models[0]
	for _, m := range models[1:] {
		if m.SizeVRAM > best.SizeVRAM || (best.SizeVRAM == 0 && m.SizeVRAM == 0 && m.Size > best.Size) {
			best = m
		}
	}
	kind := routing.ProcessorCPU
	if best.SizeVRAM > 0 {
		kind = routing.ProcessorGPU
	}
	name := best.Name
	if name == "" {
		name = best.Model
	}
	return evidence{kind: kind, model: name, size: best.Size, sizeVRAM: best.SizeVRAM, observedAt: time.Now()}
}

// selectSpec chooses the active decision model. It reads Ollama (/api/ps, and
// tags' one /api/tags read only while nothing is known), logs a receipt when
// the choice changes and, when unload is set, unloads the 4B once Ollama runs
// it on the CPU.
// Only Decide sets it, at the start and after its own receipts: a status poll
// that unloaded the 4B mid-decision made the load receipt report 0 bytes.
func (c *Client) selectSpec(ctx context.Context, unload bool, tags *tagsOnce) selection {
	ev, gpuLoaded, err := c.observe(ctx)
	if err != nil {
		return selection{spec: routing.DecisionGPU, kind: routing.ProcessorUnknown, err: err}
	}
	var sel selection
	switch ev.kind {
	case routing.ProcessorGPU:
		sel = selection{spec: routing.DecisionGPU, kind: ev.kind, why: fmt.Sprintf(
			"Ollama runs %s on the GPU (%s of its %s are in GPU memory), so Auto decides with %s.",
			ev.model, sizeText(ev.sizeVRAM), sizeText(ev.size), routing.DecisionGPU.Model)}
	case routing.ProcessorCPU:
		held := fmt.Sprintf("Ollama runs %s on the CPU (%s of its %s are in GPU memory)", ev.model, sizeText(ev.sizeVRAM), sizeText(ev.size))
		why := held + fmt.Sprintf(", so Auto decides with the smaller %s.", routing.DecisionCPU.Model)
		if ev.model == routing.DecisionCPU.Model {
			why = held + ", so Auto keeps it as the decision model."
		}
		sel = selection{spec: routing.DecisionCPU, kind: ev.kind, why: why}
	default:
		sel = selection{spec: routing.DecisionGPU, kind: routing.ProcessorUnknown, why: fmt.Sprintf(
			"Ollama has not loaded a decision model yet, so it is not known whether it runs on a GPU. Auto starts with %s and reads where Ollama runs it after it loads; a CPU-only Ollama switches to %s.",
			routing.DecisionGPU.Model, routing.DecisionCPU.Model)}
		big, bigErr := tags.digest(ctx, c, routing.DecisionGPU)
		small, smallErr := tags.digest(ctx, c, routing.DecisionCPU)
		if bigErr == nil && smallErr == nil && big == "" && small != "" {
			sel = selection{spec: routing.DecisionCPU, kind: routing.ProcessorUnknown, why: fmt.Sprintf(
				"Ollama has not loaded a decision model yet, so it is not known whether it runs on a GPU. %s is not installed and %s is, so Auto starts with %s and reads where Ollama runs it after it loads.",
				routing.DecisionGPU.Model, routing.DecisionCPU.Model, routing.DecisionCPU.Model)}
		}
	}
	c.noteSelection(ctx, sel, ev)
	if unload && sel.kind == routing.ProcessorCPU && gpuLoaded {
		c.unloadGPUBuild(ctx, ev)
	}
	return sel
}

// noteSelection writes the receipt when the active model changes.
func (c *Client) noteSelection(ctx context.Context, sel selection, ev evidence) {
	c.mu.Lock()
	changed := c.lastModel != sel.spec.Model || c.lastKind != sel.kind
	previous := c.lastModel
	c.lastModel, c.lastKind = sel.spec.Model, sel.kind
	c.mu.Unlock()
	if changed {
		c.log.Info("routing: decision model selected", "receipt", true, "decision_model", sel.spec.Model,
			"model_digest", c.digestOf(sel.spec), "previous_model", previous, "processor", sel.kind,
			"evidence_model", ev.model, "evidence_size", ev.size, "evidence_size_vram", ev.sizeVRAM,
			"why", sel.why, "ollama_url", c.endpointLabel())
	}
}

// unloadGPUBuild frees the 4B's memory once Ollama has declared it runs on
// the CPU: the 0.8B decides from then on.
func (c *Client) unloadGPUBuild(ctx context.Context, ev evidence) {
	err := c.postJSON(ctx, "/api/generate", map[string]any{"model": routing.DecisionGPU.Model, "keep_alive": 0})
	cause := ""
	if err != nil {
		cause = netCause(err)
		if failure := destinationFailure(err); failure != nil {
			cause = failure.Cause
		}
	}
	c.log.Info("routing: decision model unloaded", "receipt", true, "decision_model", routing.DecisionGPU.Model,
		"reason", "ollama_runs_it_on_cpu", "evidence_size", ev.size, "evidence_size_vram", ev.sizeVRAM, "ok", err == nil, "cause", cause)
}

// postJSON sends one small local control request (an unload) and reads no body.
func (c *Client) postJSON(ctx context.Context, path string, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.requestURL(path), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return &localHTTPStatus{code: resp.StatusCode}
	}
	return nil
}
