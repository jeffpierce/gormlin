package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

// Inbox sends and endpoints are host-owned and deliberately omitted from the
// wire JSON. Freeze them separately so exact same-process retry keeps them.
func snapshotWorkSend(cmd seam.SendCommand, seen map[*seam.SendCommand]bool, depth int) (workSendSnapshot, error) {
	if depth > 64 {
		return workSendSnapshot{}, admissionProtocol("work_send_snapshot", "The work admission request has excessive nested input.")
	}
	out := workSendSnapshot{Command: cmd, Origin: cmd.Origin, InboxItems: cmd.InboxItems, InboxBatch: cmd.InboxBatch,
		ExpectedCredential: cmd.ExpectedCredentialReference, ChosenFromPool: cmd.ChosenFromPool, OperatorGrant: cmd.OperatorGrant}
	if cmd.Origin != nil {
		out.OriginEndpoint = cmd.Origin.Endpoint
	}
	if len(cmd.InboxBatch) != 0 {
		out.InboxSends = make([]*workSendSnapshot, len(cmd.InboxBatch))
	}
	for i := range cmd.InboxBatch {
		child := cmd.InboxBatch[i].Send
		if child == nil {
			continue
		}
		if seen[child] {
			return workSendSnapshot{}, admissionProtocol("work_send_snapshot", "The work admission request contains cyclic input.")
		}
		seen[child] = true
		frozen, err := snapshotWorkSend(*child, seen, depth+1)
		delete(seen, child)
		if err != nil {
			return workSendSnapshot{}, err
		}
		out.InboxSends[i] = &frozen
	}
	return out, nil
}

func restoreWorkSend(snapshot workSendSnapshot) seam.SendCommand {
	cmd := snapshot.Command
	cmd.Origin = snapshot.Origin
	cmd.OperatorGrant = snapshot.OperatorGrant
	if cmd.Origin != nil {
		cmd.Origin.Endpoint = snapshot.OriginEndpoint
	}
	cmd.InboxItems, cmd.InboxBatch = snapshot.InboxItems, snapshot.InboxBatch
	for i, child := range snapshot.InboxSends {
		if child != nil && i < len(cmd.InboxBatch) {
			restored := restoreWorkSend(*child)
			cmd.InboxBatch[i].Send = &restored
		}
	}
	cmd.ExpectedCredentialReference, cmd.ChosenFromPool = snapshot.ExpectedCredential, snapshot.ChosenFromPool
	return cmd
}
