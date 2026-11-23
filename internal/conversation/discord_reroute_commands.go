package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lookupDiscordRerouteReservation finds what this command already did. When
// another command's reroute of the same delivery is still saving its fact,
// that command and its reservation are returned as earlier, so the caller
// finishes it first and applies this reroute after it, in order.
func lookupDiscordRerouteReservation(commandID, oldID seam.OpaqueID) (seam.OpaqueID, *discordRerouteReservation, *earlierDiscordReroute, error) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	if deliveryID := discordRerouteBook.commands[commandID]; deliveryID != "" {
		if discordRerouteBook.byOld[deliveryID] != oldID {
			return "", nil, nil, catalogError(seam.CodeConversationActionConflict, "discord_reroute_command_reused", "This Discord reroute command already belongs to another delivery.")
		}
		return deliveryID, nil, nil, nil
	}
	if reservation := discordRerouteBook.reservations[commandID]; reservation != nil {
		if reservation.line.OldDeliveryID != oldID {
			return "", nil, nil, catalogError(seam.CodeConversationActionConflict, "discord_reroute_command_reused", "This Discord reroute command already belongs to another delivery.")
		}
		return "", reservation, nil, nil
	}
	if pending := discordRerouteBook.pendingByOld[oldID]; pending != "" {
		if reservation := discordRerouteBook.reservations[pending]; reservation != nil {
			return "", nil, &earlierDiscordReroute{commandID: pending, reservation: reservation}, nil
		}
	}
	return "", nil, nil, nil
}

// earlierDiscordReroute is another command's reroute of the same delivery
// whose fact is still being saved.
type earlierDiscordReroute struct {
	commandID   seam.OpaqueID
	reservation *discordRerouteReservation
}

// currentDiscordDelivery follows completed reroutes from a delivery to the one
// that now carries its output.
func currentDiscordDelivery(id seam.OpaqueID) seam.OpaqueID {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	seen := map[seam.OpaqueID]bool{}
	for next := discordRerouteBook.to[id]; next != "" && !seen[next]; next = discordRerouteBook.to[id] {
		seen[id], id = true, next
	}
	return id
}

func reserveDiscordReroute(commandID, oldID seam.OpaqueID, reservation *discordRerouteReservation) error {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	if discordRerouteBook.commands[commandID] != "" || discordRerouteBook.reservations[commandID] != nil || discordRerouteBook.pendingByOld[oldID] != "" {
		return catalogError(seam.CodeConversationActionConflict, "discord_reroute_pending", "This Discord post is already being moved by another reroute, so it is not sent a second time.")
	}
	discordRerouteBook.reservations[commandID] = reservation
	discordRerouteBook.pendingByOld[oldID] = commandID
	return nil
}

// releaseDiscordRerouteReservation drops a reservation that was not applied.
func releaseDiscordRerouteReservation(commandID seam.OpaqueID, reservation *discordRerouteReservation) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	if discordRerouteBook.reservations[commandID] != reservation {
		return
	}
	delete(discordRerouteBook.reservations, commandID)
	if discordRerouteBook.pendingByOld[reservation.line.OldDeliveryID] == commandID {
		delete(discordRerouteBook.pendingByOld, reservation.line.OldDeliveryID)
	}
}

func applyDiscordRerouteReservation(commandID seam.OpaqueID, reservation *discordRerouteReservation) (seam.DiscordDelivery, error) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	if deliveryID := discordRerouteBook.commands[commandID]; deliveryID != "" {
		return discordDeliveryByIDLocked(deliveryID)
	}
	if discordRerouteBook.reservations[commandID] != reservation {
		return seam.DiscordDelivery{}, catalogError(seam.CodeConversationActionConflict, "discord_reroute_reservation_missing", "The Discord reroute reservation is no longer current.")
	}
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	next := reservation.delivery
	old := st.deliveries[reservation.line.OldDeliveryID]
	if old == nil {
		return seam.DiscordDelivery{}, conversationMissing("discord_delivery_missing")
	}
	if old.delivery.Status == "delivered" {
		return seam.DiscordDelivery{}, catalogError(seam.CodeConversationActionConflict, "discord_reroute_state", "That Discord reply was already sent, so it is not sent again.")
	}
	old.delivery.Status, old.delivery.Cause, old.delivery.UpdatedAt = "rerouted", rerouteCause, time.Now().UTC()
	for key, cursor := range st.cursors {
		if key.endpoint == next.EndpointID && key.integration == next.Destination.IntegrationID && cursor.active {
			cursor.active = false
		}
	}
	start := reservation.line.CursorStartSequence
	oldKey := discordCursorKey{old.delivery.EndpointID, old.delivery.Destination.IntegrationID, old.delivery.ConversationID, old.delivery.Destination.BindingRev}
	if cursor := st.cursors[oldKey]; cursor == nil {
		st.cursors[oldKey] = &discordCursor{attachment: old.delivery.AttachmentID, start: start, through: start}
	} else {
		cursor.active = false
	}
	newKey := discordCursorKey{next.EndpointID, next.Destination.IntegrationID, next.ConversationID, next.Destination.BindingRev}
	if cursor := st.cursors[newKey]; cursor == nil {
		st.cursors[newKey] = &discordCursor{attachment: next.AttachmentID, start: start, through: start, active: true}
	} else {
		cursor.attachment, cursor.start, cursor.through, cursor.active = next.AttachmentID, start, start, true
	}
	projection := reservation.projection
	projection.RemoteIDs, projection.Finished = []string{}, reservation.line.Final
	projection.ThroughSequence, projection.Revision, projection.AttachmentID = next.ThroughSequence, next.ProjectionRev, next.AttachmentID
	st.projections[discordProjectionKey{next.EndpointID, next.Destination.IntegrationID, next.ConversationID, next.OperationID, next.Destination.BindingRev}] = &projection
	st.deliveries[next.DeliveryID] = &discordRecord{delivery: next, attempts: []seam.DiscordDeliveryAttemptReceipt{}, created: next.CreatedAt, final: reservation.line.Final}
	discordRerouteBook.to[old.delivery.DeliveryID], discordRerouteBook.byOld[next.DeliveryID] = next.DeliveryID, old.delivery.DeliveryID
	discordRerouteBook.commands[commandID] = next.DeliveryID
	discordRerouteBook.starts[next.DeliveryID] = start
	delete(discordRerouteBook.reservations, commandID)
	delete(discordRerouteBook.pendingByOld, old.delivery.DeliveryID)
	return next, nil
}

func discordDeliveryByID(id seam.OpaqueID) (seam.DiscordDelivery, error) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	return discordDeliveryByIDLocked(id)
}

func discordDeliveryByIDLocked(id seam.OpaqueID) (seam.DiscordDelivery, error) {
	st := discordState
	st.mu.Lock()
	defer st.mu.Unlock()
	rec := st.deliveries[id]
	if rec == nil {
		return seam.DiscordDelivery{}, conversationMissing("discord_delivery_missing")
	}
	return rec.delivery, nil
}
