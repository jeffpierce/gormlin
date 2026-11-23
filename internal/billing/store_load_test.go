package billing

import (
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// Making the book no longer replays the usage log (277 ms of the boot on the
// lead's data, after the usage store's own replay); the first read or write
// does, and a report saved afterwards is neither lost nor counted twice.
func TestBookLoadsUsageLogOnFirstUseNotAtConstruction(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := usagelog.New(files, nil)
	writer := newBook(log, slog.Default())
	if err := seedReportReadRows(writer); err != nil {
		t.Fatal(err)
	}

	reloaded := newBook(log, slog.Default())
	if reloaded.loaded || len(reloaded.byID) != 0 {
		t.Fatalf("construction replayed the usage log: loaded=%v reports=%d", reloaded.loaded, len(reloaded.byID))
	}
	if _, ok := reloaded.report("report-1"); !ok || !reloaded.loaded {
		t.Fatalf("first use did not load the report written by an earlier book: loaded=%v", reloaded.loaded)
	}
	if len(reloaded.byID) != 1 || len(reloaded.order) != 1 {
		t.Fatalf("loaded %d reports (order %d), want exactly one", len(reloaded.byID), len(reloaded.order))
	}
}
