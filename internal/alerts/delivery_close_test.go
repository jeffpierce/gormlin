package alerts

import (
	"testing"
	"time"
)

// The deliveries start after the page is ready, so a window closed before then
// closes deliveries that never started. Their Close used to wait 2 s for a loop
// that does not exist.
func TestCloseOfADeliveryThatNeverStartedDoesNotWait(t *testing.T) {
	toast := NewToastDelivery(nil, nil, nil)
	discord := NewDiscordDelivery(nil, nil, nil)
	started := time.Now()
	toast.Close()
	discord.Close()
	if elapsed := time.Since(started); elapsed > 500*time.Millisecond {
		t.Fatalf("closing two deliveries that never started took %v", elapsed)
	}
}
