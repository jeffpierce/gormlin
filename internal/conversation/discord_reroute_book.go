package conversation

import (
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reroute reservations are process state, not another durable home. The
// transcript line remains the authority; these entries only keep an uncertain
// local append from minting a second delivery or unblocking reprojection.
type discordRerouteReservation struct {
	delivery   seam.DiscordDelivery
	line       discordRerouteLine
	projection discordProjection
	err        error
}

type discordOutcomeReservation struct {
	observed      seam.DiscordDelivery
	deliveredLine *discordDeliveredLine
	attemptLine   *discordAttemptLine
	err           error
	cursorStart   int64
	startKnown    bool
}

var discordRerouteBook = struct {
	mu           sync.Mutex
	to           map[seam.OpaqueID]seam.OpaqueID
	commands     map[seam.OpaqueID]seam.OpaqueID
	reservations map[seam.OpaqueID]*discordRerouteReservation
	pendingByOld map[seam.OpaqueID]seam.OpaqueID
	byOld        map[seam.OpaqueID]seam.OpaqueID
	starts       map[seam.OpaqueID]int64
	outcomes     map[seam.OpaqueID]*discordOutcomeReservation
	// settling: a background writer is saving outcome lines (discord_delivery_reconcile.go).
	settling bool
}{
	to:           map[seam.OpaqueID]seam.OpaqueID{},
	commands:     map[seam.OpaqueID]seam.OpaqueID{},
	reservations: map[seam.OpaqueID]*discordRerouteReservation{},
	pendingByOld: map[seam.OpaqueID]seam.OpaqueID{},
	byOld:        map[seam.OpaqueID]seam.OpaqueID{},
	starts:       map[seam.OpaqueID]int64{},
	outcomes:     map[seam.OpaqueID]*discordOutcomeReservation{},
}

func discordDeliveryCursorStart(id seam.OpaqueID) (int64, bool) {
	discordRerouteBook.mu.Lock()
	defer discordRerouteBook.mu.Unlock()
	start, ok := discordRerouteBook.starts[id]
	return start, ok
}
