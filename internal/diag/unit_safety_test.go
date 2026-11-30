package diag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type panickingValuer struct{}

func (panickingValuer) LogValue() slog.Value { panic("LogValue exploded") }

type panickingJSON struct{}

func (panickingJSON) MarshalJSON() ([]byte, error) { panic("MarshalJSON exploded") }

type panickingStringer struct{}

func (panickingStringer) String() string { panic("String exploded") }

var errWork = errors.New("the work's own error")

// A field that cannot be built must not change what the work returns, and the
// event is still written.
func TestUnitFieldFailureDoesNotChangeTheReturnedError(t *testing.T) {
	var out bytes.Buffer
	h := New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace}))
	log := slog.New(h)
	work := func() (err error) {
		_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.fields", Module: seam.ModuleDiag})
		defer unit.End(&err)
		unit.Set("valuer", panickingValuer{})
		unit.Set("json", panickingJSON{})
		unit.Set("stringer", panickingStringer{})
		unit.Set("nil_any", nil)
		return errWork
	}
	if err := work(); err != errWork {
		t.Fatalf("returned error = %v, want the work's own error unchanged", err)
	}
	line := out.String()
	if !strings.Contains(line, `"msg":"unit.end"`) || !strings.Contains(line, `"outcome":"failed"`) {
		t.Fatalf("event not written intact: %s", line)
	}
	if strings.Contains(line, "MarshalJSON exploded") {
		t.Fatalf("a non-scalar field reached the JSON sink as itself: %s", line)
	}
}

// A sink that fails or panics while writing never reaches the work.
func TestUnitSinkFailureDoesNotChangeTheReturnedError(t *testing.T) {
	failures, _ := UnitStats()
	log := slog.New(New(&panicSink{}))
	work := func() (err error) {
		_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.sink"})
		defer unit.End(&err)
		return errWork
	}
	if err := work(); err != errWork {
		t.Fatalf("returned error = %v, want the work's own error", err)
	}
	if after, _ := UnitStats(); after != failures+1 {
		t.Fatalf("emit failures = %d, want %d", after, failures+1)
	}
}

type panicSink struct{ captureHandler }

func (*panicSink) Handle(context.Context, slog.Record) error { panic("sink exploded") }

func TestUnitCauseDetailIsRedactedAndBounded(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	secret := "sk-ant-" + strings.Repeat("A", 40)
	detail := "upstream said Authorization: Bearer abc.def.ghi and key " + secret + " " + strings.Repeat("é", 4000)
	chain := make([]string, 20)
	for i := range chain {
		chain[i] = "token=" + secret + strings.Repeat("x", 1000)
	}
	_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.redact"})
	unit.SetCause(seam.Cause{Code: seam.CodeProviderRejected, Detail: detail, Chain: chain})
	unit.Set("note", "password="+secret)
	err := errWork
	unit.End(&err)

	ev := onlyUnit(t, sink)
	got := ev["cause.detail"].String()
	if len(got) > maxDetailBytes {
		t.Fatalf("detail is %d bytes, bound is %d", len(got), maxDetailBytes)
	}
	if strings.Contains(got, secret) || strings.Contains(got, "abc.def.ghi") || !strings.Contains(got, redactedValue) {
		t.Fatalf("detail not redacted: %q", got)
	}
	if !strings.HasSuffix(got, "…") || !utf8.ValidString(got) {
		t.Fatalf("detail cut without a mark or mid-rune: %q", got)
	}
	links, ok := ev["cause.chain"].Any().([]string)
	if !ok || len(links) != maxChainLinks {
		t.Fatalf("chain = %#v, want %d links", ev["cause.chain"].Any(), maxChainLinks)
	}
	for _, link := range links {
		if len(link) > maxChainBytes || strings.Contains(link, secret) {
			t.Fatalf("chain link not bounded and redacted: %q", link)
		}
	}
	if note := ev["fields.note"].String(); strings.Contains(note, secret) {
		t.Fatalf("field value not redacted: %q", note)
	}
	if detail == "" || len(chain) != 20 || !strings.Contains(chain[0], secret) {
		t.Fatal("redaction must not modify the producer's cause")
	}
}

func TestUnitListenerSeesTheSameEventAndCannotBreakIt(t *testing.T) {
	defer SetUnitListener(nil)
	var seen []UnitEvent
	SetUnitListener(func(ev UnitEvent) { seen = append(seen, ev); panic("listener exploded") })
	SetUnitProcess(UnitProcess{BuildCommit: "6f7ba56", ConfigRevision: func() string { panic("no revision") }})
	defer SetUnitProcess(UnitProcess{})

	log, sink := unitLogger(LevelTrace)
	_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.listener"})
	stop := unit.Stage("dispatch")
	stop()
	stop()
	unit.Count("retries", 2)
	unit.SetEffect(seam.EffectCommitted)
	unit.End(nil)

	ev := onlyUnit(t, sink)
	if len(seen) != 1 || seen[0].UnitID != unit.UnitID() || seen[0].Outcome != seam.UnitOutcomeCompleted {
		t.Fatalf("listener saw %+v", seen)
	}
	wantField(t, ev, "build_commit", "6f7ba56")
	wantField(t, ev, "config_revision", "")
	wantField(t, ev, "counts.retries", "2")
	if _, ok := ev["stage_ms.dispatch"]; !ok || len(seen[0].Stages) != 1 {
		t.Fatalf("stage recorded %d times, want once: %v", len(seen[0].Stages), ev)
	}
	if _, ok := ev["session_id"]; ok {
		t.Fatal("session_id must be omitted while the process has none")
	}
	for _, key := range []string{"schema_version", "event_id", "trace_id", "unit_id", "parent_unit_id", "operation_id",
		"process_seq", "unit_kind", "started_at", "ended_at", "elapsed_ms", "outcome", "effect_state"} {
		if _, ok := ev[key]; !ok {
			t.Fatalf("canonical key %s missing", key)
		}
	}
}

func TestUnitFieldAndCounterBoundsAreCounted(t *testing.T) {
	log, sink := unitLogger(LevelTrace)
	_, unit := StartUnit(context.Background(), log, UnitSpec{Kind: "test.bounds"})
	for i := 0; i < maxUnitFields+5; i++ {
		unit.Set("f"+strconv.Itoa(i), i)
	}
	unit.Set("f0", "last wins")
	unit.SetOutcome("not-an-outcome")
	unit.End(nil)
	ev := onlyUnit(t, sink)
	wantField(t, ev, "dropped", "5")
	wantField(t, ev, "fields.f0", "last wins")
	wantField(t, ev, "outcome", "unknown")
	wantField(t, ev, "outcome_invalid", "not-an-outcome")
}
