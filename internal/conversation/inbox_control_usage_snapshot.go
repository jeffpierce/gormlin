package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// inboxRecordSnapshot includes host-only fields omitted from public inbox and
// send JSON. It is encoded while flight.mu is held, not retained by reference.
type inboxRecordSnapshot struct {
	Item               seam.InboxItem
	Send               *seam.SendCommand
	SendOrigin         *seam.AcceptedOrigin
	SendOriginEndpoint *seam.SurfaceEndpoint
	SendCredential     seam.CredentialReferenceID
	SendPool           *seam.RouteModelIntent
	SendInboxItems     []seam.OpaqueID
	SendInboxBatch     []seam.InboxItem
	Principal          seam.OpaqueID
	Mode               string
	RequestIdentity    []byte
	Attempt            seam.OpaqueID
	Durable            bool
}

func snapshotInboxRecord(r *inboxRecord) *inboxRecordSnapshot {
	if r == nil {
		return nil
	}
	out := &inboxRecordSnapshot{Item: r.item, Send: r.item.Send, Principal: r.principal, Mode: r.mode, RequestIdentity: r.requestIdentity, Attempt: r.attempt, Durable: r.durable}
	if r.item.Send != nil {
		out.SendOrigin = r.item.Send.Origin
		if r.item.Send.Origin != nil {
			out.SendOriginEndpoint = &r.item.Send.Origin.Endpoint
		}
		out.SendCredential = r.item.Send.ExpectedCredentialReference
		out.SendPool = r.item.Send.ChosenFromPool
		out.SendInboxItems = r.item.Send.InboxItems
		out.SendInboxBatch = r.item.Send.InboxBatch
	}
	return out
}

// controlUsageSnapshot is read under flight.mu. JSON freezes nested item and
// command values before the usage owner can reenter and mutate either record.
func controlUsageSnapshot(r *inboxRecord, control *liveRecord) ([]byte, error) {
	var resultOriginEndpoint *seam.SurfaceEndpoint
	if control.cmd.Result != nil {
		resultOriginEndpoint = &control.cmd.Result.Target.Origin.Endpoint
	}
	return json.Marshal(struct {
		Inbox                       *inboxRecordSnapshot
		Command                     seam.LiveControlCommand
		ActorDAG                    *seam.DAGWorkerIdentity
		OriginalActorDAG            *seam.DAGWorkerIdentity
		ActorOriginEndpoint         seam.SurfaceEndpoint
		OriginalActorOriginEndpoint seam.SurfaceEndpoint
		TargetOriginEndpoint        seam.SurfaceEndpoint
		ResultOriginEndpoint        *seam.SurfaceEndpoint
		ControlPrincipal            seam.OpaqueID
		Transitions                 []liveTransition
	}{snapshotInboxRecord(r), control.cmd, control.cmd.Actor.DAG, control.cmd.OriginalActor.DAG,
		control.cmd.Actor.Origin.Endpoint, control.cmd.OriginalActor.Origin.Endpoint,
		control.cmd.Target.Origin.Endpoint, resultOriginEndpoint, control.principal, control.transitions})
}

func controlNeedsUsageTime(r *inboxRecord, control *liveRecord, state seam.InboxState) bool {
	if state != "delivered" || r == nil || control == nil || r.attempt == "" {
		return false
	}
	return control.cmd.Result == nil || control.cmd.Result.SteerDelivery == nil || control.cmd.Result.SteerDelivery.HandedAt.IsZero()
}
