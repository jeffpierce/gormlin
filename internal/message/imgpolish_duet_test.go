package message

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGeneratedImageMissingReaderReportsOneProcessErrorAcrossObjectsAndAuthorities(t *testing.T) {
	wasReported := generatedImageReaderErrorReported.Swap(false)
	t.Cleanup(func() { generatedImageReaderErrorReported.Store(wasReported) })
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, nil))
	for _, a := range []*Authority{{}, {}} {
		for i := range 4 {
			req := seam.DispatchRequest{}
			req.Command.OperationID = seam.OpaqueID(fmt.Sprintf("operation-%d", i))
			u := generatedUnread{images: []unreadImage{classifyUnread(fmt.Sprintf("image-%d", i), imageStoreUnavailable())}}
			a.logGeneratedUnread(context.Background(), logger, req, u)
		}
	}
	got := out.String()
	if strings.Count(got, "level=ERROR") != 1 || strings.Count(got, "level=INFO") != 8 ||
		!strings.Contains(got, "content object resolver unavailable") || strings.Contains(got, "level=WARN") {
		t.Fatalf("one process wiring fault is one ERROR plus per-turn INFO:\n%s", got)
	}
}

func TestGeneratedImageOutageDoesNotRetainCompletedOperationIDs(t *testing.T) {
	const tries = 100_000
	const uri = "image"
	a := &Authority{inFlight: make(map[seam.OpaqueID]*opState)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	req := seam.DispatchRequest{}
	u := generatedUnread{images: []unreadImage{{uri: uri, code: objects.CodeIO, cause: "read failed"}}}
	// One long turn may redispatch between arbitrary numbers of shorter turns.
	a.inFlight["long"] = &opState{}
	req.Command.OperationID = "long"
	a.logGeneratedUnread(context.Background(), logger, req, u)
	for i := range tries {
		operation := seam.OpaqueID(strconv.Itoa(i))
		a.inFlight[operation] = &opState{}
		req.Command.OperationID = operation
		a.logGeneratedUnread(context.Background(), logger, req, u)
		delete(a.inFlight, operation)
		req.Command.OperationID = "long"
		a.logGeneratedUnread(context.Background(), logger, req, u)
	}
	if got := len(a.generatedUnreadRecord.outages[uri].seen); got > 128 {
		t.Errorf("tracked %d operation IDs across an outage with only one turn still live", got)
	}
	var out bytes.Buffer
	a.logGeneratedUnread(context.Background(), slog.New(slog.NewTextHandler(&out, nil)), req, generatedUnread{read: []string{uri}})
	if !strings.Contains(out.String(), "failed_operations=100001") || strings.Contains(out.String(), "failed_operations_at_least") {
		t.Errorf("recovery lost the exact count or double-counted the long turn: %s", &out)
	}
}

func TestGeneratedImageOutageAllLiveIDsCapReportsLowerBound(t *testing.T) {
	const uri = "image"
	a := &Authority{inFlight: make(map[seam.OpaqueID]*opState)}
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, nil))
	req := seam.DispatchRequest{}
	u := generatedUnread{images: []unreadImage{{uri: uri, code: objects.CodeIO, cause: "read failed"}}}
	for i := range unreadOperationLimit + 10 {
		operation := seam.OpaqueID(strconv.Itoa(i))
		a.inFlight[operation] = &opState{}
		req.Command.OperationID = operation
		a.logGeneratedUnread(context.Background(), logger, req, u)
	}
	req.Command.OperationID = "0"
	a.logGeneratedUnread(context.Background(), logger, req, u)
	if got := len(a.generatedUnreadRecord.outages[uri].seen); got != unreadOperationLimit {
		t.Errorf("tracked %d live operation IDs, want cap %d", got, unreadOperationLimit)
	}
	a.logGeneratedUnread(context.Background(), logger, req, generatedUnread{read: []string{uri}})
	if got := out.String(); !strings.Contains(got, "failed_operations_at_least="+strconv.Itoa(unreadOperationLimit)) ||
		strings.Count(got, "outage operation count bounded") != 1 || strings.Count(got, "level=WARN") != 1 {
		t.Errorf("unexpected outage diagnostics:\n%s", got)
	}
}
