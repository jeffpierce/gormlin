package dagcontrol

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:633: the 4,097th response threw away every one the sweep had not recorded.
func TestStopResponsesInFlightAreNotLost(t *testing.T) {
	var flight cancelFlight
	const stops = 5000
	id := func(i int) seam.OpaqueID { return seam.OpaqueID(fmt.Sprintf("attempt-%d", i)) }
	for i := range stops {
		flight.begin(id(i))
		flight.end(id(i), fmt.Sprintf("response-%d", i))
	}
	for i := range stops {
		if got := flight.response(id(i)); got != fmt.Sprintf("response-%d", i) {
			t.Fatalf("stop %d of %d lost its response: %q", i, stops, got)
		}
	}
}
