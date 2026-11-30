package jobfiles

import (
	"encoding/json"
	"strings"
	"testing"
)

// An owner that takes a write's facts into its own event gets them filled
// before the write returns, and the writer prints no "job file written" line
// for that write. A failed write reports nothing committed.
func TestWriteReportReplacesTheWrittenLine(t *testing.T) {
	s, logs, fail, mu := failingStore(t)
	var notify func()
	var report WriteReport
	err := s.WriteDeferredReport(Job{ID: "reported", Kind: "alpha", State: StateDone, Body: json.RawMessage(`{"a":1}`)}, &notify, &report)
	if notify != nil {
		notify()
	}
	if err != nil {
		t.Fatal(err)
	}
	if !report.Committed || report.Bytes <= 0 {
		t.Fatalf("report not filled: %+v", report)
	}
	if strings.Contains(logs.String(), "job file written") {
		t.Fatalf("the reported write was also logged:\n%s", logs.String())
	}

	mu.Lock()
	fail["broken"] = true
	mu.Unlock()
	notify, report = nil, WriteReport{Committed: true}
	created, err := s.WriteIfAbsentDeferredReport(Job{ID: "broken", Kind: "alpha", State: StateDone, Body: json.RawMessage(`{}`)}, &notify, &report)
	if notify != nil {
		notify()
	}
	if err == nil || created || report.Committed {
		t.Fatalf("failed write: created=%v err=%v report=%+v", created, err, report)
	}
	if err := s.WriteDeferredReport(Job{ID: "x", Kind: "alpha", State: StateDone}, &notify, nil); err == nil {
		t.Fatal("a nil report was accepted")
	}
}
