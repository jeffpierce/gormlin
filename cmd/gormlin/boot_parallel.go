package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	goalstore "github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// The stores boot needs before composition are independent of each other except
// for two edges: loading child assignments needs the transcript store, and the
// settle (which changes goal state) must finish before anything builds goals.
// They run together:
//
//	T1 transcript store -> standing main
//	T2 usage store
//	T3 interrupted work (jobs, goals; from the jobs active set) -> child assignments (heads only, after T1)
//
// None of them builds the jobs index: the settle reads the saved active set and
// the unfinished goals, and the children are known from the head of each file.
// The index and the full child load start after the first window is published
// (boot_background.go).

// settleGate is released exactly once, when the interrupted-work settle has
// finished (successfully or not). The settle changes goal state
// (crash_resume_count, active -> blocked), so nothing that reads or builds goals
// may run before it succeeds.
// It is a gate, never a lazy initializer: the settle always runs, once, at boot.
type settleGate struct {
	once sync.Once
	done chan struct{}
	err  error
}

func newSettleGate() *settleGate { return &settleGate{done: make(chan struct{})} }

func (g *settleGate) release(err error) {
	g.once.Do(func() { g.err = err; close(g.done) })
}

// wait blocks until the settle is finished and returns its error.
func (g *settleGate) wait() error {
	<-g.done
	return g.err
}

// bootStoreStages are the stage bodies, as functions so the join can be tested.
type bootStoreStages struct {
	gate         *settleGate
	settle       func() (stage string, err error) // jobs and goals settle from the jobs active set (boot_interrupted.go)
	usage        func() *usage.Store
	transcripts  func() (*conversation.Store, error)
	standing     func() (conversation.Standing, error)
	childOrigins func(*conversation.Store) error
}

// bootStoresResult holds the resolved stores.
type bootStoresResult struct {
	usage       *usage.Store
	transcripts *conversation.Store
	standing    conversation.Standing
}

// bootStageError is the failure of one stage with the boot stage name failBoot reports.
type bootStageError struct {
	stage string
	err   error
}

func (e *bootStageError) Error() string { return fmt.Sprintf("%s: %v", e.stage, e.err) }
func (e *bootStageError) Unwrap() error { return e.err }

// bootChatStores is the transcript authority and standing main available to
// early chat. Usage and recovery-dependent work need the all-store result.
type bootChatStores struct {
	transcripts *conversation.Store
	standing    conversation.Standing
}

type bootStoreHandoff struct {
	chatDone chan struct{}
	chat     bootChatStores
	chatErr  *bootStageError

	allDone chan struct{}
	all     bootStoresResult
	allErr  *bootStageError
}

// waitChat returns as soon as the transcript and standing chain finishes.
// Its stage error is local to that chain. Use join for boot failure precedence.
func (h *bootStoreHandoff) waitChat(ctx context.Context) (bootChatStores, error) {
	select {
	case <-h.chatDone:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return bootChatStores{}, err
	}
	if h.chatErr != nil {
		return h.chat, h.chatErr
	}
	return h.chat, nil
}

// waitAll lets startup abandon its wait without cancelling any store stage.
func (h *bootStoreHandoff) waitAll(ctx context.Context) (bootStoresResult, error) {
	select {
	case <-h.allDone:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		return bootStoresResult{}, err
	}
	if h.allErr != nil {
		return h.all, h.allErr
	}
	return h.all, nil
}

// join is the boot owner's cleanup barrier. Cancel the boot lifetime first
// when abandoning startup, then join before stopping config or closing homes.
// Keep this wait off control paths. Usage replay and recovery can finish even
// after cancellation because their stage bodies do not take a context.
func (h *bootStoreHandoff) join() (bootStoresResult, *bootStageError) {
	<-h.allDone
	return h.all, h.allErr
}

// runBootStores keeps eager boot on the same stages and failure handling.
func runBootStores(s bootStoreStages, log *slog.Logger) (bootStoresResult, *bootStageError) {
	return startBootStores(s, log).join()
}

// startBootStores starts each chain once for this boot. Each completion channel
// closes after its result is written, allowing multiple readers of the same
// stores. The stage bodies retain the boot lifetime set by realBootStoreStages.
func startBootStores(s bootStoreStages, log *slog.Logger) *bootStoreHandoff {
	h := &bootStoreHandoff{chatDone: make(chan struct{}), allDone: make(chan struct{})}
	chatSpan, allSpan := beginBootSpan("chat-stores-ready"), beginBootSpan("boot-stores-joined")
	var usageStore *usage.Store
	var errSettle, errChildren *bootStageError
	var wg sync.WaitGroup
	wg.Add(3)

	go func() { // T1
		defer wg.Done()
		defer close(h.chatDone)
		h.chat, h.chatErr = runBootChatStores(s, log)
		var err error
		if h.chatErr != nil {
			err = h.chatErr
		}
		chatSpan.end(log, err)
	}()
	go func() { // T2
		defer wg.Done()
		span := beginBootSpan("usage-store")
		usageStore = s.usage()
		span.end(log, nil)
	}()
	go func() { // T3
		defer wg.Done()
		span := beginBootSpan("interrupted-work")
		stage, err := s.settle()
		span.end(log, err)
		s.gate.release(err)
		if err != nil {
			errSettle = &bootStageError{stage, err}
			return
		}
		<-h.chatDone // child assignments are read into the transcript store
		if h.chatErr != nil {
			log.Warn("boot stage skipped", "module", "cli", "receipt", true, "stage", "child-origins",
				"cause", "transcript stage failed", "effect", "boot stops with that stage's error")
			return
		}
		span = beginBootSpan("child-origins")
		err = s.childOrigins(h.chat.transcripts)
		span.end(log, err)
		if err != nil {
			errChildren = &bootStageError{"transcript-authority", fmt.Errorf("load child assignments: %w", err)}
		}
	}()
	go func() {
		defer close(h.allDone)
		wg.Wait()
		h.all = bootStoresResult{usage: usageStore, transcripts: h.chat.transcripts, standing: h.chat.standing}
		// Child origins only run after both chat stages succeed, so a
		// child failure can never compete with a transcript or standing one.
		for _, failed := range []*bootStageError{errSettle, h.chatErr, errChildren} {
			if failed == nil {
				continue
			}
			if h.allErr == nil {
				h.allErr = failed
				continue
			}
			log.Error("boot stage failed", "module", "cli", "receipt", true, "stage", failed.stage,
				"error_type", fmt.Sprintf("%T", failed.err), "error", failed.err.Error(),
				"effect", "gormlin_did_not_start", "reported_stage", h.allErr.stage)
		}
		var err error
		if h.allErr != nil {
			err = h.allErr
		}
		allSpan.end(log, err)
	}()
	return h
}

func runBootChatStores(s bootStoreStages, log *slog.Logger) (bootChatStores, *bootStageError) {
	span := beginBootSpan("transcripts")
	store, err := s.transcripts()
	span.end(log, err)
	if err != nil {
		return bootChatStores{}, &bootStageError{"transcript-authority", err}
	}
	span = beginBootSpan("standing-main")
	st, err := s.standing()
	span.end(log, err)
	if err != nil {
		return bootChatStores{transcripts: store}, &bootStageError{"standing-main", err}
	}
	return bootChatStores{transcripts: store, standing: st}, nil
}

// bootSpan times one stage that runs beside others. Its line carries the stage's
// own duration (elapsed_ms, also stage_ms) and where on the process clock it
// started and ended, so overlap can be read from the log.
type bootSpan struct {
	stage     string
	started   time.Time
	startedAt time.Duration
}

func beginBootSpan(stage string) bootSpan {
	return bootSpan{stage: stage, started: time.Now(), startedAt: bootClock.sinceProcessStart()}
}

func (b bootSpan) end(log *slog.Logger, err error) {
	logBootSpan(log, b.stage, b.startedAt, b.started, err)
}

func logBootSpan(log *slog.Logger, stage string, startedAt time.Duration, started time.Time, err error, extra ...any) {
	took := time.Since(started).Milliseconds()
	attrs := []any{"module", "cli", "receipt", true, "stage", stage, "stage_ms", took, "elapsed_ms", took,
		"started_ms_since_process_start", startedAt.Milliseconds(),
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds(), "ok", err == nil}
	if err != nil {
		attrs = append(attrs, "cause", err.Error())
		attrs = append(attrs, extra...)
	}
	log.Info("boot stage timing", attrs...)
}

// realBootStoreStages binds the stage bodies to this boot's homes and authority.
func realBootStoreStages(ctx context.Context, l *homes.Homes, authority *config.Authority, profile bootProfile,
	windowOwner bool, previous goalstore.PreviousExit, log *slog.Logger) bootStoreStages {
	return bootStoreStages{
		gate:   newSettleGate(),
		settle: func() (string, error) { return settleInterruptedWork(l, windowOwner, previous, log) },
		usage:  func() *usage.Store { return buildUsageStore(l, authority, log) },
		transcripts: func() (*conversation.Store, error) {
			return openBootTranscriptStore(l, authority.Current().Config, profile, log)
		},
		standing: func() (conversation.Standing, error) {
			st, err := conversation.EnsureStandingMain(ctx, l, log)
			if err == nil {
				log.Info("boot receipt", "module", "cli", "receipt", true, "stage", "standing-main",
					"conversation_id", st.ConversationID, "head_id", st.HeadID, "generation", st.Generation)
			}
			return st, err
		},
		childOrigins: loadBootChildOrigins,
	}
}
