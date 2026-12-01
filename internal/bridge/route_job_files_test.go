package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archiveChangeReader struct {
	cursors []string
	changes int
}

func (*archiveChangeReader) Archive(string, string) error   { return nil }
func (*archiveChangeReader) Unarchive(string, string) error { return nil }
func (*archiveChangeReader) Delete(string, string) error    { return nil }
func (*archiveChangeReader) ListArchived() (joblifecycle.ArchivedPage, error) {
	return joblifecycle.ArchivedPage{}, nil
}
func (r *archiveChangeReader) ListArchivedPage(_ context.Context, _ seam.OpaqueID, q seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error) {
	r.cursors = append(r.cursors, q.Cursor)
	if r.changes > 0 {
		r.changes--
		return seam.ArchivedJobPage{}, jobfiles.ErrArchiveChanged
	}
	return seam.ArchivedJobPage{Jobs: []seam.ArchivedJob{{ID: "current"}}, TotalExact: true}, nil
}

func TestArchivePageRestartsAndSecondChangeIsLogOnly(t *testing.T) {
	first := &archiveChangeReader{changes: 1}
	firstReply, firstLogs := routeArchivePage(t, first, "older", "archive-restart")
	firstJobs, ok := firstReply.Payload["jobs"].([]any)
	if !ok || len(firstJobs) != 1 || firstReply.Payload["cursor_reset"] != true || len(first.cursors) != 2 || first.cursors[0] != "older" || first.cursors[1] != "" {
		t.Fatalf("archive restart reply=%#v cursors=%v", firstReply, first.cursors)
	}
	if !strings.Contains(firstLogs, "archive changed during page read; restarting at top") || !strings.Contains(firstLogs, "receipt=true") || !strings.Contains(firstLogs, "cause=") {
		t.Fatalf("archive restart cause missing from route log: %s", firstLogs)
	}

	second := &archiveChangeReader{changes: 2}
	secondReply, secondLogs := routeArchivePage(t, second, "", "archive-restart-error")
	if secondReply.Payload["code"] != string(seam.CodeGenerationStale) || !strings.Contains(secondReply.Payload["message"].(string), "The archive changed. Refresh it to see what remains.") ||
		len(second.cursors) != 2 || !strings.Contains(secondLogs, "archive changed during restart") || !strings.Contains(secondLogs, "receipt=true") || !strings.Contains(secondLogs, "cause=") {
		t.Fatalf("repeated archive change reply=%#v cursors=%v log=%q", secondReply, second.cursors, secondLogs)
	}
}

func routeArchivePage(t *testing.T, reader *archiveChangeReader, cursor, correlation string) (replyView, string) {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	lanes := NewLanes(log)
	defer lanes.Close(context.Background())
	page := &startupPage{}
	deps := Deps{JobFiles: reader, Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}, Lanes: lanes, Log: log}
	raw, err := json.Marshal(seam.ArchivedJobPageRequest{Cursor: cursor, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	r := &Router{ch: page, log: log}
	r.routeJobFiles(Envelope{Kind: KindQuery, SchemaVersion: SchemaJobsArchivedPage, CorrelationID: correlation, Payload: raw}, deps, log)
	return waitReply(t, page, correlation), logs.String()
}
