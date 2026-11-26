package joblifecycle

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestArchivedPageFiltersBeforeCountAndCursor(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 512; i++ {
		id := fmt.Sprintf("job-%03d", i)
		principal := "mine"
		if i >= 502 {
			principal = "foreign"
		}
		body, _ := json.Marshal(map[string]string{"principal": principal})
		// Ties and subsecond stamps must be compared as time, not strings.
		created := base.Add(time.Duration(i/2) * 100 * time.Nanosecond)
		job := jobfiles.Job{ID: id, Kind: "synthetic", State: jobfiles.StateDone, CreatedAt: created, Body: body}
		if err = files.WriteJSON(jobfiles.KindArchiveFolder("synthetic")+"/"+id+".json", job); err != nil {
			t.Fatal(err)
		}
	}
	foreignZero := jobfiles.Job{ID: "foreign-zero", Kind: "synthetic", State: jobfiles.StateDone, Body: []byte(`{"principal":"foreign"}`)}
	if err = files.WriteJSON(jobfiles.KindArchiveFolder("synthetic")+"/foreign-zero.json", foreignZero); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.RegisterArchivePrincipal("synthetic", func(job jobfiles.Job) (seam.OpaqueID, error) {
		var body struct {
			Principal seam.OpaqueID `json:"principal"`
		}
		if json.Unmarshal(job.Body, &body) != nil || body.Principal == "" {
			return "", fmt.Errorf("unknown")
		}
		return body.Principal, nil
	}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	cursor := ""
	for {
		page, err := svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Cursor: cursor, Limit: 100})
		if err != nil || !page.TotalExact || page.Total != 502 {
			t.Fatalf("qualified page: %+v %v", page, err)
		}
		for _, row := range page.Jobs {
			ids = append(ids, row.ID)
		}
		if !page.HasMore {
			break
		}
		if page.NextCursor == "" {
			t.Fatal("missing continuation")
		}
		if _, err = svc.ListArchivedPage(ctx, "foreign", seam.ArchivedJobPageRequest{Cursor: page.NextCursor}); err == nil {
			t.Fatal("cross-principal cursor accepted")
		}
		cursor = page.NextCursor
	}
	if len(ids) != 502 {
		t.Fatalf("lost or duplicated rows: %d", len(ids))
	}
	for i, id := range ids {
		if id != fmt.Sprintf("job-%03d", 501-i) {
			t.Fatalf("wrong ordered row %d: %s", i, id)
		}
	}
	first, err := svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	changed, _, err := jobs.ReadRetained("job-501")
	if err != nil {
		t.Fatal(err)
	}
	changed.Title = "changed"
	if err = jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Cursor: first.NextCursor}); err == nil {
		t.Fatal("stale cursor accepted after archived replacement")
	}
	if restarted, err := New(jobs, nil).ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Cursor: first.NextCursor}); err != nil || !restarted.CursorReset {
		t.Fatalf("archive did not restart from the first page: reset=%v err=%v", restarted.CursorReset, err)
	}
	first, err = svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterArchivePrincipal("later-kind", func(jobfiles.Job) (seam.OpaqueID, error) { return "mine", nil }); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Cursor: first.NextCursor}); err == nil {
		t.Fatal("cursor survived owner registration")
	}
	unknown := jobfiles.Job{ID: "unknown", Kind: "synthetic", State: jobfiles.StateDone, CreatedAt: base, Body: []byte(`{}`)}
	if err = files.WriteJSON(jobfiles.KindArchiveFolder("synthetic")+"/unknown.json", unknown); err != nil {
		t.Fatal(err)
	}
	page, err := svc.ListArchivedPage(ctx, "mine", seam.ArchivedJobPageRequest{Limit: 1})
	if err != nil || page.TotalExact || page.Total != 502 {
		t.Fatalf("unknown ownership hidden: %+v %v", page, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = svc.ListArchivedPage(cancelled, "mine", seam.ArchivedJobPageRequest{}); err == nil {
		t.Fatal("cancelled scan succeeded")
	}
}
