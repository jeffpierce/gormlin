package bridge

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StartupOwner names the part of the host a request needs before it can run.
// A request that cannot run yet waits on its owner's list and is released when
// that owner is ready, so one slow owner never holds up another's requests.
type StartupOwner string

const (
	// OwnerNormal is the composed host. Publish releases it; every schema that is
	// not listed in startupSchemaOwner belongs to it.
	OwnerNormal StartupOwner = "normal"
	// OwnerReview is the review and run-artifact stores. It is released with
	// Publish unless the composition holds it (HoldOwner) because it loads later.
	OwnerReview StartupOwner = "review"
	// OwnerCommandJobs serves Cancel independently of normal publication.
	OwnerCommandJobs StartupOwner = "command_jobs"
)

// startupSchemaOwner is the schema -> owner table. A schema that is absent is
// served by OwnerNormal.
var startupSchemaOwner = map[string]StartupOwner{
	seam.SchemaReviewQuery:       OwnerReview,
	seam.SchemaReviewCommand:     OwnerReview,
	seam.SchemaRunReviewCapture:  OwnerReview,
	seam.RunArtifactsQuerySchema: OwnerReview,
	seam.RunArtifactsOpenSchema:  OwnerReview,
}

func startupOwnerFor(schema string) StartupOwner {
	if owner, ok := startupSchemaOwner[schema]; ok {
		return owner
	}
	return OwnerNormal
}

// startupDecision is what the startup session does with a request it cannot
// hand to the normal router yet.
type startupDecision int

const (
	// startupQueue waits on the schema's owner.
	startupQueue startupDecision = iota
	// startupNothingRunning answers a stop-type control at once: before Publish
	// the live-turn owner is absent, so there is no turn to stop.
	startupNothingRunning
	// startupUnavailable answers at once that the host is starting. It is for
	// requests that carry the person's text or start paid work: holding them and
	// firing them later would send something the person may have given up on.
	startupUnavailable
)

// startupClass says how a request is handled before the normal router exists.
// control marks stops, cancels and rulings; held controls are released ahead of
// everything else because they act on durable state that exists already (a goal,
// a DAG run, a job), so answering "nothing is running" would lose the stop.
type startupClass struct {
	decision startupDecision
	control  bool
	reason   string
}

// classifyStartup reads the schema (and, for the few shared schemas, the action)
// of env. It reads only what it needs to choose; the handler validates the rest.
func classifyStartup(env Envelope) startupClass {
	switch env.SchemaVersion {
	case SchemaMessageCancel, SchemaConversationStop:
		return startupClass{decision: startupNothingRunning, control: true, reason: "control_nothing_running"}
	case SchemaMessageSend, SchemaInboxSubmit:
		// Send, and send now (an inbox submit in interrupt mode), carry text.
		return startupClass{decision: startupUnavailable, reason: "chat_send_before_publish"}
	case SchemaBrowserControl:
		var cmd BrowserControlEvent
		if json.Unmarshal(env.Payload, &cmd) == nil && cmd.Action == BrowserActionStop {
			return startupClass{decision: startupNothingRunning, control: true, reason: "browser_load_nothing_running"}
		}
	case SchemaLiveControlCommand:
		p, err := decodeLiveControl(env)
		switch {
		case err != nil:
		case p.Action == seam.LiveControlSteer:
			return startupClass{decision: startupUnavailable, reason: "chat_send_before_publish"}
		default:
			return startupClass{decision: startupNothingRunning, control: true, reason: "control_nothing_running"}
		}
	case seam.WorkerRosterSchema:
		var p seam.WorkerRosterRequest
		if json.Unmarshal(env.Payload, &p) == nil && p.Action == seam.WorkerRosterActionStop {
			return startupClass{decision: startupNothingRunning, control: true, reason: "control_nothing_running"}
		}
	case seam.DAGControlSchema, seam.DAGHoldRulingSchema:
		return startupClass{decision: startupQueue, control: true, reason: "control_needs_owner"}
	case SchemaGoalsApply:
		var p seam.GoalsRequest
		if json.Unmarshal(env.Payload, &p) == nil && p.Command != nil && isGoalControl(p.Command.Action) {
			return startupClass{decision: startupQueue, control: true, reason: "control_needs_owner"}
		}
	}
	return startupClass{decision: startupQueue, reason: "owner_not_ready"}
}
