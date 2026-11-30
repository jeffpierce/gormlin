package dag

import (
	"context"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
)

type readNoticeProbe struct {
	store *Store
	seen  chan bool
}

func (*readNoticeProbe) Enabled(context.Context, slog.Level) bool { return true }
func (p *readNoticeProbe) WithAttrs([]slog.Attr) slog.Handler     { return p }
func (p *readNoticeProbe) WithGroup(string) slog.Handler          { return p }
func (p *readNoticeProbe) Handle(_ context.Context, r slog.Record) error {
	if r.Message == "dag runs loaded" {
		unlocked := p.store.admit.TryLock()
		if unlocked {
			p.store.admit.Unlock()
		}
		p.seen <- unlocked
	}
	return nil
}

func TestReadNoticesWaitForAdmissionOwner(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	if err = s.persist(&runDoc{RunID: "run", State: "running", CreatedAt: now()}); err != nil {
		t.Fatal(err)
	}
	probe := &readNoticeProbe{store: s, seen: make(chan bool, 1)}
	s.log = slog.New(probe)
	var notices []func()
	s.admit.Lock()
	err = s.readWithNotices("run", func(*runDoc) error { return nil }, &notices)
	if err != nil {
		s.admit.Unlock()
		t.Fatal(err)
	}
	select {
	case <-probe.seen:
		s.admit.Unlock()
		t.Fatal("read diagnostic ran under admission ownership")
	default:
	}
	s.admit.Unlock()
	flushRunNotices(&notices)
	if !<-probe.seen {
		t.Fatal("diagnostic could not reenter admission ownership")
	}
}

func TestReadNoticesRetainedOnOwnerPanic(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	if err = s.persist(&runDoc{RunID: "run", State: "running", CreatedAt: now()}); err != nil {
		t.Fatal(err)
	}
	probe := &readNoticeProbe{store: s, seen: make(chan bool, 1)}
	s.log = slog.New(probe)
	var notices []func()
	s.admit.Lock()
	func() {
		defer func() {
			if got := recover(); got != "original" {
				t.Fatalf("read panic changed: %v", got)
			}
		}()
		_ = s.readWithNotices("run", func(*runDoc) error { panic("original") }, &notices)
	}()
	s.admit.Unlock()
	flushRunNotices(&notices)
	if !<-probe.seen {
		t.Fatal("panic lost the deferred load diagnostic")
	}
}
