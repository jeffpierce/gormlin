package systemone

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// statusFresh is how long a ready status answers reads before a read starts
// the next probe. A status that is not ready is probed again after every read
// (one probe at a time, none while a download runs), so starting Ollama or
// pressing Check again shows at once.
const statusFresh = 15 * time.Second

// probeLimit bounds one background probe; each of its calls also carries
// statusTimeout.
const probeLimit = 10 * time.Second

// heldStatus is the last probed status, without the download progress, which
// every read takes live from the client.
type heldStatus struct {
	status routing.DeciderStatus
	at     time.Time
}

// Status answers from the status the client last probed, so a page read never
// waits for the local Ollama once one is held: on 2026-11-13 each status read
// cost three /api/tags calls of 1.0-1.7 s, run once per Auto row on the one
// drainer every page read shares. A held status that is stale or not ready
// starts one probe in the background, and the page is told (state topic
// routing.auto) when the probe finds a different status. Only a read that
// finds no status for the configured Ollama URL waits, and concurrent reads
// share that one probe.
func (c *Client) Status(ctx context.Context) routing.DeciderStatus {
	if !c.bound {
		bound, err := c.capture(ctx)
		if err != nil {
			return c.withActivePull(endpointStatus(err))
		}
		return c.withActivePull(bound.Status(ctx))
	}
	base := c.endpointLabel()
	for {
		c.mu.Lock()
		held, probing := c.held, c.probing
		if held != nil && held.status.OllamaURL == base {
			// A running download ends with its own probe (pull.go), so the
			// status it fixes is not probed again on every progress read.
			downloading := c.pull != nil && c.pull.State == routing.PullRunning
			stale := !downloading && (!held.status.Ready || time.Since(held.at) >= statusFresh)
			c.mu.Unlock()
			if stale {
				c.refreshHeld("held_status_stale")
			}
			status := held.status
			status.Pull = c.pullSnapshotFor(status.Model)
			return status
		}
		if probing == nil {
			done := make(chan struct{})
			c.probing = done
			c.mu.Unlock()
			status := c.probe(ctx)
			c.finishProbe(done, status)
			return status
		}
		c.mu.Unlock()
		select {
		case <-probing:
		case <-ctx.Done():
			return c.probe(ctx)
		}
	}
}

// Prime starts the first probe at startup, so the first page read finds a
// held status (or joins that probe) instead of probing on the read path.
func (c *Client) Prime() { c.refreshHeld("startup") }

// refreshHeld starts one background probe unless one is already running.
func (c *Client) refreshHeld(trigger string) {
	if !c.bound {
		go func() {
			ctx, cancel := context.WithTimeout(c.lifetime, probeLimit)
			defer cancel()
			if bound, err := c.capture(ctx); err == nil {
				bound.refreshHeld(trigger)
			} else {
				c.log.Warn("routing: endpoint unavailable", "receipt", true, "cause", endpointDecisionError(err).Cause)
			}
		}()
		return
	}
	c.mu.Lock()
	if c.probing != nil || (c.pull != nil && c.pull.State == routing.PullRunning) {
		c.mu.Unlock()
		return
	}
	done := make(chan struct{})
	c.probing = done
	c.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(c.lifetime, probeLimit)
		defer cancel()
		started := time.Now()
		status := c.probe(ctx)
		changed := c.finishProbe(done, status)
		c.log.Debug("routing: decision model status probed", "trigger", trigger, "ready", status.Ready, "cause", status.Cause,
			"decision_model", status.Model, "resident_bytes", status.ResidentBytes, "changed", changed,
			"elapsed_ms", time.Since(started).Milliseconds())
	}()
}

// finishProbe holds a probe's status, then releases the reads waiting on it.
func (c *Client) finishProbe(done chan struct{}, status routing.DeciderStatus) bool {
	changed := c.hold(status)
	c.mu.Lock()
	if c.probing == done {
		c.probing = nil
	}
	c.mu.Unlock()
	close(done)
	return changed
}

// hold replaces the held status. A status that differs from the one the page
// may already show is pushed, so the Auto rows and Admin's setup row read it.
func (c *Client) hold(status routing.DeciderStatus) bool {
	status.Pull = nil
	c.mu.Lock()
	previous := c.held
	changed := previous == nil || previous.status != status
	c.held = &heldStatus{status: status, at: time.Now()}
	c.mu.Unlock()
	if changed && previous != nil {
		c.publishStatusChange()
	}
	return changed
}

// SetStateChangeSink gives the client the sink a changed status is pushed
// through (routing.Pools forwards the bridge's sink here).
func (c *Client) SetStateChangeSink(sink seam.StateChangeSink) {
	owner := c
	if c.owner != nil {
		owner = c.owner
	}
	owner.mu.Lock()
	owner.sink = sink
	owner.mu.Unlock()
}

func (c *Client) publishStatusChange() { c.publish(seam.StateScopeGlobal) }

// publish pushes routing.auto through the owner's sink. The scope is empty for
// a status change and a download's id for that download's progress
// (pull_push.go).
func (c *Client) publish(scope string) {
	owner := c
	if c.owner != nil {
		owner = c.owner
	}
	owner.mu.Lock()
	owner.pushes++
	sink, sequence := owner.sink, owner.pushes
	owner.mu.Unlock()
	if sink != nil {
		sink.Changed(seam.StateTopicRoutingAuto, scope, sequence)
	}
}
