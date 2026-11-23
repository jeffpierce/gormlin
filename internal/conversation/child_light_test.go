package conversation

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type lightLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lightLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lightLog) has(s string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.b.String(), s)
}
func (l *lightLog) count(msg string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), `"msg":"`+msg+`"`)
}

// Boot makes every earlier child known (by id, parent, origin and command)
// from the head of its file and the jobs active set, without the jobs index;
// the full load that follows adds the results and leaves the same children.
func TestBootKnowsEarlierChildrenFromTheirHeadsBeforeTheFullLoad(t *testing.T) {
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	producer := p.producerIdentity("test-producer", "light-producer")
	running := p.admitChild(t, ctx, producer, "running child", false)
	finished := p.admitChild(t, ctx, producer, "finished child", true)
	p.deliver(t, ctx, &finished)
	done := p.admitChild(t, ctx, producer, "done child", false)
	// A finished child's job state is final.
	for _, c := range []restartChild{finished, done} {
		job, err := p.h.Jobs.Read(string(c.admission.WorkOriginID))
		if err != nil {
			t.Fatal(err)
		}
		job.State = jobfiles.StateDone
		if err = p.h.Jobs.Write(job); err != nil {
			t.Fatal(err)
		}
	}
	all := []restartChild{running, finished, done}
	dropProcessChildState(t, p.s)
	if _, err := p.h.Jobs.MarkInterrupted(); err != nil { // the previous boot: opens the set
		t.Fatal(err)
	}
	if err := p.h.Close(); err != nil {
		t.Fatal(err)
	}

	// This boot.
	logs := &lightLog{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(p.root, log)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err = h.Jobs.MarkInterrupted(); err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, log)
	if err = s.EnableTranscriptFiles(filepath.Join(p.root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	work.mu.Lock()
	for _, c := range all { // the registry is process-wide in tests: forget what the earlier process registered
		delete(work.origins, c.admission.WorkOriginID)
	}
	work.mu.Unlock()

	if err = s.LoadChildAdmissions(); err != nil {
		t.Fatal(err)
	}
	if n := logs.count("jobs index built"); n != 0 {
		t.Fatalf("the jobs index was built (%d) to know the earlier children", n)
	}
	if !logs.has("\"read_whole\":0") || !logs.has("\"children\":3") {
		t.Fatalf("the head load read whole files or missed children")
	}
	st, err := s.childStateEntry()
	if err != nil {
		t.Fatal(err)
	}
	if st.fullyLoaded() {
		t.Fatal("the head load marked the child books loaded")
	}
	known := map[seam.OpaqueID]childOriginRecord{}
	for _, rec := range allKnownChildAdmissions() {
		known[rec.Admission.WorkOriginID] = rec
	}
	spawned, _ := spawnedChildConversationIDs(ctx)
	for _, c := range all {
		rec, ok := known[c.admission.WorkOriginID]
		if !ok || !reflect.DeepEqual(rec.Admission, c.admission) {
			t.Fatalf("child %s not known by its head: %+v", c.admission.WorkOriginID, rec.Admission)
		}
		if isChild, err := childConversation(ctx, c.admission.Child.ConversationID); err != nil || !isChild {
			t.Fatalf("childConversation(%s) = %v, %v", c.admission.Child.ConversationID, isChild, err)
		}
		if _, ok := spawned[c.admission.Child.ConversationID]; !ok {
			t.Fatalf("child conversation %s missing from the spawned set", c.admission.Child.ConversationID)
		}
		if parent, found, err := s.ReadSpawnParent(ctx, c.admission.Child.ConversationID); err != nil || !found || parent != p.parent {
			t.Fatalf("spawn parent of %s = %+v %v %v", c.admission.Child.ConversationID, parent, found, err)
		}
		origin, err := loadOriginForIdentity(ctx, producer, c.admission.WorkOriginID)
		if err != nil || !reflect.DeepEqual(origin.input, seam.TextContent("synthetic task")) {
			t.Fatalf("work origin %s after the head load: %+v %v", c.admission.WorkOriginID, origin, err)
		}
	}

	// The full load follows after the first window is published.
	if err = s.LoadChildOrigins(); err != nil {
		t.Fatal(err)
	}
	if !st.fullyLoaded() || len(st.light) != 0 {
		t.Fatalf("after the full load: loaded %v, %d head records left", st.fullyLoaded(), len(st.light))
	}
	list, err := s.childOriginList()
	if err != nil || len(list) != len(all) {
		t.Fatalf("%d children after the full load, want %d (%v)", len(list), len(all), err)
	}
	for _, rec := range list {
		light := known[rec.Admission.WorkOriginID]
		if !reflect.DeepEqual(rec.Admission, light.Admission) || !reflect.DeepEqual(rec.Command, light.Command) {
			t.Fatalf("child %s differs between the head load and the full load", rec.Admission.WorkOriginID)
		}
	}
	if n := logs.count("conversation.child.assignments_loaded"); n != 1 {
		t.Fatalf("full load logged %d times", n)
	}
	if res := len(st.results); res == 0 {
		t.Fatal("the full load rebuilt no results")
	}
	for _, rec := range allKnownChildAdmissions() {
		delete(known, rec.Admission.WorkOriginID)
	}
	if len(known) != 0 {
		t.Fatalf("children known by their heads that vanished after the full load: %d", len(known))
	}
}
