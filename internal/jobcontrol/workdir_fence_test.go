package jobcontrol

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// admitProbe is a job repository whose AdmitBackground can be held open, so a start can be
// "in flight" (admitted durably but not yet published) while a fence is taken.
type admitProbe struct {
	seam.JobRepository
	seam.ForegroundJobRepository
	mu      sync.Mutex
	workdir []string
	entered chan struct{}
	release chan struct{}
}

func (p *admitProbe) AdmitBackground(_ context.Context, intent seam.JobStartIntent, _ seam.JobParent) (seam.JobForegroundAdmission, error) {
	p.mu.Lock()
	p.workdir = append(p.workdir, intent.Command.ResolvedWorkdir)
	p.mu.Unlock()
	if p.entered != nil {
		p.entered <- struct{}{}
		<-p.release
	}
	return seam.JobForegroundAdmission{}, errors.New("probe: admission stops here")
}

func fenceTestAuthority(p *admitProbe) *Authority {
	return &Authority{Options: Options{Store: p, Sources: testSources{}, Logger: slog.Default()}, live: make(map[seam.JobTarget]*execution), closed: make(chan struct{})}
}

func fenceTestStart(a *Authority, workdir string) error {
	_, err := a.Start(context.Background(), seam.JobStartIntent{Producer: seam.JobProducer{Kind: "chat", ConversationID: "c", StandingAgentID: "s", OperationID: "o", ToolCallID: "t", ConfigRevision: seam.ConfigRevisionInt(1)}},
		seam.JobProcessSpec{Executable: "x", Workdir: workdir})
	return err
}

func TestFencedWorkdirRefusesCommandStartAndNothingElse(t *testing.T) {
	probe := &admitProbe{}
	a := fenceTestAuthority(probe)
	root := t.TempDir()
	checkout := filepath.Join(root, "run", "attempt")
	snapshot, release, err := a.FenceCommandWorkdir(context.Background(), checkout)
	if err != nil || !snapshot.Available {
		t.Fatalf("fence: available=%v err=%v", snapshot.Available, err)
	}
	if err := fenceTestStart(a, filepath.Join(checkout, "sub")); err == nil || errorCode(err) != seam.CodeJobDenied {
		t.Fatalf("start inside the fenced checkout was not denied: %v", err)
	}
	if len(probe.workdir) != 0 {
		t.Fatalf("a start inside the fence reached durable admission: %v", probe.workdir)
	}
	if err := fenceTestStart(a, filepath.Join(root, "run", "other-attempt")); err == nil || errorCode(err) == seam.CodeJobDenied || len(probe.workdir) != 1 {
		t.Fatalf("a start outside the fence was delayed or denied: err=%v admitted=%v", err, probe.workdir)
	}
	release()
	if err := fenceTestStart(a, checkout); errorCode(err) == seam.CodeJobDenied || len(probe.workdir) != 2 {
		t.Fatalf("released fence still denied: err=%v admitted=%v", err, probe.workdir)
	}
}

// A start that passed the fence check before the fence existed must be visible
// to (or finished before) the snapshot the fence returns.
func TestFenceWaitsForStartsAlreadyInFlight(t *testing.T) {
	probe := &admitProbe{entered: make(chan struct{}), release: make(chan struct{})}
	a := fenceTestAuthority(probe)
	checkout := filepath.Join(t.TempDir(), "run", "attempt")
	started := make(chan error, 1)
	go func() { started <- fenceTestStart(a, checkout) }()
	<-probe.entered
	fenced := make(chan struct{})
	go func() {
		_, release, err := a.FenceCommandWorkdir(context.Background(), checkout)
		if err != nil {
			t.Error(err)
		}
		release()
		close(fenced)
	}()
	select {
	case <-fenced:
		t.Fatal("fence returned while a command start inside the folder was still being admitted")
	case <-time.After(150 * time.Millisecond):
	}
	probe.release <- struct{}{}
	<-started
	select {
	case <-fenced:
	case <-time.After(5 * time.Second):
		t.Fatal("fence never returned after the in-flight start finished")
	}
}
