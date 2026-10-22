package heartbeatruntime

import (
	"fmt"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func heartbeatInboxSourceRef(occurrence seam.HeartbeatOccurrence) string {
	return "heartbeat schedule " + string(occurrence.ScheduleID) + " occurrence " + string(occurrence.OccurrenceID)
}

func validateHeartbeatInboxItem(occurrence seam.HeartbeatOccurrence, delivery seam.InboxDelivery) error {
	item := delivery.Item
	if item.ItemID != occurrence.WakeOriginID || item.ConversationID != occurrence.Destination.ConversationID || item.Origin != "wake" || item.SourceRef != heartbeatInboxSourceRef(occurrence) ||
		(item.EditedBy != "" && item.EditedBy != occurrence.PrincipalID) || (item.EditedBy == "" && !reflect.DeepEqual(item.Content, occurrence.Prompt)) {
		return fmt.Errorf("heartbeat: inbox item identity disagrees with occurrence provenance")
	}
	if accepted := delivery.Accepted; accepted != nil && (accepted.OperationID == "" || accepted.StandingAgentID != occurrence.Destination.StandingAgentID || accepted.ConversationID != occurrence.Destination.ConversationID) {
		return fmt.Errorf("heartbeat: shared inbox acceptance identity disagrees")
	}
	if result := delivery.Result; result != nil {
		if delivery.Accepted == nil || delivery.Accepted.State != seam.AcceptanceAccepted || result.OperationID != delivery.Accepted.OperationID || result.ReceiptID == "" || result.ReceiptID != delivery.Accepted.ReceiptID || result.StandingAgentID != occurrence.Destination.StandingAgentID || result.ConversationID != occurrence.Destination.ConversationID {
			return fmt.Errorf("heartbeat: shared inbox result identity disagrees")
		}
	}
	return nil
}
