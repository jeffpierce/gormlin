package systemone

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pullIdle fails a download that reports no progress for this long.
const pullIdle = 2 * time.Minute

type pullLine struct {
	Status    string `json:"status"`
	Digest    string `json:"digest"`
	Total     int64  `json:"total"`
	Completed int64  `json:"completed"`
	Error     string `json:"error"`
}

// StartPull is the operator's Download action. Ollama cannot pull by digest,
// so it pulls the tag and then checks that the tag now has the pinned digest;
// any other digest is reported and the model is still not asked. One download
// runs at a time; a second press reports the running one.
func (c *Client) StartPull(ctx context.Context) routing.DeciderStatus {
	if !c.bound {
		bound, err := c.capture(ctx)
		if err != nil {
			return endpointStatus(err)
		}
		return bound.StartPull(ctx)
	}
	if active := c.beginPull(); active != nil {
		return active.Status(ctx)
	}
	sel := c.selectSpec(ctx, false, &tagsOnce{})
	if sel.err != nil {
		c.endPull()
		return c.statusFor(ctx, sel, &tagsOnce{})
	}
	spec := sel.spec
	c.mu.Lock()
	if c.pull != nil && c.pull.State == routing.PullRunning {
		c.mu.Unlock()
		return c.Status(ctx)
	}
	id := string(seam.NewOpaqueID())
	c.pull = &routing.DeciderPull{PullID: id, ConfigRevision: c.revision, OllamaURL: c.endpointLabel(), Model: spec.Model, State: routing.PullRunning, Status: "starting"}
	c.mu.Unlock()
	c.log.Info("routing: decision model download started", "receipt", true, "pull_id", id, "decision_model", spec.Model,
		"model_digest", c.digestOf(spec), "download_bytes", spec.Bytes, "ollama_url", c.endpointLabel(), "actor", "operator",
		"processor", sel.kind, "why", sel.why)
	c.pullMoved()
	go c.runPull(id, spec)
	return c.Status(ctx)
}

func (c *Client) runPull(id string, spec routing.DecisionSpec) {
	defer c.endPull()
	started := time.Now()
	ctx, cancel := context.WithCancel(c.lifetime)
	defer cancel()
	cause := c.streamPull(ctx, cancel, id, spec)
	if cause == "" {
		switch found, err := c.tagDigest(ctx, spec); {
		case destinationFailure(err) != nil:
			cause = destinationFailure(err).Cause
		case err != nil:
			cause = "pulled_model_list_unreadable: " + netCause(err)
		case found != c.digestOf(spec):
			cause = fmt.Sprintf("pulled_digest_mismatch: Ollama's %s is %s, not the pinned %s", spec.Model, found, c.digestOf(spec))
		}
	}
	c.mu.Lock()
	state := routing.PullSuccess
	if cause != "" {
		state = routing.PullFailed
	}
	c.pull.State, c.pull.Cause = state, cause
	snapshot := *c.pull
	c.mu.Unlock()
	// The download ended either way: the page reads it now, and again when the
	// probe below finds the model present (or still absent) and its status moves.
	c.pullMoved()
	c.refreshHeld("download_ended")
	if cause != "" {
		c.log.Warn("routing: decision model download failed", "receipt", true, "pull_id", id, "decision_model", spec.Model,
			"model_digest", c.digestOf(spec), "last_status", snapshot.Status, "cause", cause, "elapsed_ms", time.Since(started).Milliseconds(),
			"effect", "Auto stays off; the Auto row offers Download again")
		return
	}
	c.log.Info("routing: decision model download finished", "receipt", true, "pull_id", id, "decision_model", spec.Model,
		"model_digest", c.digestOf(spec), "last_status", snapshot.Status, "completed_bytes", snapshot.CompletedBytes,
		"elapsed_ms", time.Since(started).Milliseconds())
}

// streamPull reads Ollama's progress lines into the pull state; "" means
// Ollama reported success.
func (c *Client) streamPull(ctx context.Context, cancel context.CancelFunc, id string, spec routing.DecisionSpec) string {
	body, _ := json.Marshal(map[string]any{"model": spec.Model, "stream": true})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.requestURL("/api/pull"), bytes.NewReader(body))
	if err != nil {
		return "pull_request_unbuildable"
	}
	idle := time.AfterFunc(pullIdle, cancel)
	defer idle.Stop()
	resp, err := c.http.Do(req)
	if err != nil {
		if failure := destinationFailure(err); failure != nil {
			return failure.Cause
		}
		return "ollama_unreachable: " + netCause(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("ollama_http_%d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 4096), 1<<16)
	last := ""
	for scanner.Scan() {
		idle.Reset(pullIdle)
		var line pullLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		if line.Error != "" {
			return "ollama_pull_error: " + bounded(line.Error)
		}
		c.mu.Lock()
		c.pull.Status = line.Status
		if line.Total > 0 {
			c.pull.TotalBytes, c.pull.CompletedBytes = line.Total, line.Completed
		}
		c.mu.Unlock()
		c.pullProgressed(id)
		if line.Status != last {
			last = line.Status
			c.log.Debug("routing: decision model download progress", "pull_id", id, "status", line.Status,
				"layer_digest", line.Digest, "completed_bytes", line.Completed, "total_bytes", line.Total)
		}
	}
	switch {
	case scanner.Err() != nil && ctx.Err() != nil && c.lifetime.Err() == nil:
		return fmt.Sprintf("no_progress_for_%ds", int(pullIdle.Seconds()))
	case scanner.Err() != nil:
		return "pull_stream_broken: " + netCause(scanner.Err())
	case last != "success":
		return "pull_ended_without_success: last status " + fmt.Sprintf("%q", last)
	}
	return ""
}

// pullSnapshotFor is a copy of the latest download of model, or nil.
func (c *Client) pullSnapshotFor(model string) *routing.DeciderPull {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pull == nil || c.pull.Model != model {
		return nil
	}
	copied := *c.pull
	return &copied
}
