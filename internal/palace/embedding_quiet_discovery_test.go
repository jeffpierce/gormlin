package palace

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// The outage's one WARN names the previous-turn query only when that query's
// own request saw the outage. An own-query failure relayed to it (the
// previous-turn query waits on the own query and makes no request of its own)
// can reach the shared episode first, and must not be credited to it
// (review d25b00e1: 14 wrong marks in 1500 runs at -cpu 2 and 8).
func TestOutageDiscoveryMarksOnlyThePreviousTurnQuerysOwnFailure(t *testing.T) {
	own := context.Background()
	supplement := WithSupplementEmbedding(own)
	failure := errors.New("dial tcp 127.0.0.1:9: connection refused")
	relayed := RelayedEmbeddingFailure(fmt.Errorf("segment: %w", failure))

	if attrs := outageDiscoveryAttrs(own, failure); attrs != nil {
		t.Errorf("own query marked: %v", attrs)
	}
	if attrs := outageDiscoveryAttrs(supplement, failure); len(attrs) != 2 || attrs[1] != "previous_turn_query" {
		t.Errorf("previous-turn query's own failure not marked: %v", attrs)
	}
	if attrs := outageDiscoveryAttrs(supplement, fmt.Errorf("embed batch: %w", relayed)); attrs != nil {
		t.Errorf("relayed own-query failure credited to the previous-turn query: %v", attrs)
	}
	if !errors.Is(relayed, failure) {
		t.Error("the relay hides the original error from errors.Is")
	}
	if RelayedEmbeddingFailure(nil) != nil {
		t.Error("a nil outcome became a non-nil error")
	}
}
