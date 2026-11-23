package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/usage"
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func testBootLog() (*slog.Logger, *lockedBuffer) {
	buf := &lockedBuffer{}
	return slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

// okStages returns stages that all succeed and record what ran.
func okStages() (bootStoreStages, *atomic.Int32) {
	var childCalls atomic.Int32
	return bootStoreStages{
		gate:         newSettleGate(),
		settle:       func() (string, error) { return "", nil },
		usage:        func() *usage.Store { return new(usage.Store) },
		transcripts:  func() (*conversation.Store, error) { return new(conversation.Store), nil },
		standing:     func() (conversation.Standing, error) { return conversation.Standing{ConversationID: "main"}, nil },
		childOrigins: func(*conversation.Store) error { childCalls.Add(1); return nil },
	}, &childCalls
}

func TestRunBootStoresResolvesEveryStore(t *testing.T) {
	log, buf := testBootLog()
	stages, children := okStages()
	res, failure := runBootStores(stages, log)
	if failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
	if res.usage == nil || res.transcripts == nil || res.standing.ConversationID != "main" {
		t.Fatalf("stores not resolved: %+v", res)
	}
	if children.Load() != 1 {
		t.Fatalf("child origins loaded %d times, want 1", children.Load())
	}
	for _, stage := range []string{"interrupted-work", "usage-store", "transcripts", "standing-main", "child-origins"} {
		if !strings.Contains(buf.String(), "stage="+stage) {
			t.Errorf("no boot stage timing line for %s:\n%s", stage, buf.String())
		}
	}
}

// The three chains must really overlap: each waits until the others have started.
func TestRunBootStoresStagesRunTogether(t *testing.T) {
	log, _ := testBootLog()
	stages, _ := okStages()
	var started sync.WaitGroup
	started.Add(3)
	allStarted := make(chan struct{})
	go func() { started.Wait(); close(allStarted) }()
	barrier := func() {
		started.Done()
		select {
		case <-allStarted:
		case <-time.After(5 * time.Second):
			t.Error("stages did not run concurrently")
		}
	}
	stages.settle = func() (string, error) { barrier(); return "", nil }
	stages.usage = func() *usage.Store { barrier(); return new(usage.Store) }
	stages.transcripts = func() (*conversation.Store, error) { barrier(); return new(conversation.Store), nil }
	if _, failure := runBootStores(stages, log); failure != nil {
		t.Fatalf("unexpected failure: %v", failure)
	}
}

func TestRunBootStoresFailureSurfacesItsOwnError(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*bootStoreStages, error)
		wantStage string
	}{
		{"settle", func(s *bootStoreStages, e error) { s.settle = func() (string, error) { return "goals-interrupted", e } }, "goals-interrupted"},
		{"transcripts", func(s *bootStoreStages, e error) {
			s.transcripts = func() (*conversation.Store, error) { return nil, e }
		}, "transcript-authority"},
		{"standing", func(s *bootStoreStages, e error) {
			s.standing = func() (conversation.Standing, error) { return conversation.Standing{}, e }
		}, "standing-main"},
		{"child origins", func(s *bootStoreStages, e error) { s.childOrigins = func(*conversation.Store) error { return e } }, "transcript-authority"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			log, _ := testBootLog()
			cause := errors.New("real cause for " + tc.name)
			stages, _ := okStages()
			var usageDone atomic.Bool
			stages.usage = func() *usage.Store { time.Sleep(50 * time.Millisecond); usageDone.Store(true); return new(usage.Store) }
			tc.mutate(&stages, cause)
			_, failure := runBootStores(stages, log)
			if failure == nil {
				t.Fatal("a failed stage did not stop boot")
			}
			if failure.stage != tc.wantStage || !errors.Is(failure, cause) {
				t.Fatalf("stage %q err %v; want stage %q wrapping %v", failure.stage, failure.err, tc.wantStage, cause)
			}
			if !usageDone.Load() {
				t.Fatal("the join returned while another stage was still running")
			}
		})
	}
}

func TestRunBootStoresLogsEveryFailureNotJustTheFirst(t *testing.T) {
	log, buf := testBootLog()
	stages, children := okStages()
	settleErr, transcriptErr := errors.New("settle broke"), errors.New("transcripts broke")
	stages.settle = func() (string, error) { return "jobs-interrupted", settleErr }
	stages.transcripts = func() (*conversation.Store, error) { return nil, transcriptErr }
	_, failure := runBootStores(stages, log)
	if failure == nil || failure.stage != "jobs-interrupted" || !errors.Is(failure, settleErr) {
		t.Fatalf("first failure = %v, want the settle error", failure)
	}
	if !strings.Contains(buf.String(), "boot stage failed") || !strings.Contains(buf.String(), "transcripts broke") {
		t.Fatalf("second failure was swallowed:\n%s", buf.String())
	}
	if children.Load() != 0 {
		t.Fatal("child assignments loaded although the settle failed")
	}
}

// Nothing that builds or reads goals may run before the settle finished: the
// join (which runWindow follows) waits on the gate, and the gate opens once.
func TestSettleGateBlocksGoalConstructionUntilSettled(t *testing.T) {
	log, _ := testBootLog()
	stages, _ := okStages()
	releaseSettle := make(chan struct{})
	var settles atomic.Int32
	var settledWhenChildrenLoaded atomic.Bool
	stages.settle = func() (string, error) {
		settles.Add(1)
		<-releaseSettle
		return "", nil
	}
	stages.childOrigins = func(*conversation.Store) error {
		select {
		case <-stages.gate.done:
			settledWhenChildrenLoaded.Store(true)
		default:
		}
		return nil
	}
	var goalsBuilt atomic.Bool
	go func() { // stands for the goal runtime constructor
		if err := stages.gate.wait(); err == nil {
			goalsBuilt.Store(true)
		}
	}()
	joined := make(chan struct{})
	go func() { runBootStores(stages, log); close(joined) }()

	time.Sleep(100 * time.Millisecond)
	if goalsBuilt.Load() {
		t.Fatal("goal construction ran before the settle finished")
	}
	select {
	case <-joined:
		t.Fatal("the join returned before the settle finished")
	default:
	}
	close(releaseSettle)
	select {
	case <-joined:
	case <-time.After(5 * time.Second):
		t.Fatal("the join never returned after the settle finished")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !goalsBuilt.Load() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if !goalsBuilt.Load() {
		t.Fatal("goal construction never ran after the settle finished")
	}
	if settles.Load() != 1 {
		t.Fatalf("settle ran %d times, want exactly once", settles.Load())
	}
	if !settledWhenChildrenLoaded.Load() {
		t.Fatal("child assignments loaded before the settle finished")
	}
}

func TestSettleGateReleasesOnce(t *testing.T) {
	g := newSettleGate()
	first := errors.New("first")
	g.release(first)
	g.release(nil)
	if err := g.wait(); !errors.Is(err, first) {
		t.Fatalf("gate error = %v, want the first release's", err)
	}
}
