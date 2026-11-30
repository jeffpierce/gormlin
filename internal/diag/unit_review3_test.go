package diag

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type synthLink struct {
	Name string
	Next *synthLink
}

type synthStringer struct {
	Label  string
	Secret string
}

func (s synthStringer) String() string { return s.Label + " " + s.Secret }

// A structured field is projected by key at every depth, also when JSON cannot
// render it, and the projection is bounded in depth and size.
func TestUnitStructuredFieldsAreProjectedByKeyAndBounded(t *testing.T) {
	type unrenderable struct {
		Model    string
		Password string
		Wake     chan int
		Inner    map[string]any
	}
	deep := &synthLink{Name: "head"}
	for i, at := 0, deep; i < 200; i, at = i+1, at.Next {
		at.Next = &synthLink{Name: "link"}
		if i >= 10 {
			at.Next.Name = "SYNTH-DEEP-TAIL" // beyond the depth bound
		}
	}
	huge := make(map[string]string, 10000)
	for i := range 10000 {
		huge[strings.Repeat("k", 1+i%40)+string(rune('a'+i%26))+strings.Repeat("z", i/1000)] = "v"
	}
	line := jsonUnit(t, func(u *Unit) error {
		u.Set("request", unrenderable{Model: "synth-model", Password: "SYNTH-PW-51", Wake: make(chan int),
			Inner: map[string]any{"api_key": "SYNTH-KEY-52", "fn": func() {}}})
		u.Set("printable", synthStringer{Label: "synth-label", Secret: "SYNTH-SECRET-53"})
		u.Set("chain", deep)
		u.Set("wide", huge)
		u.Set("raw", struct{ Payload []byte }{Payload: []byte("SYNTH-BYTES-54")})
		u.Set("attempt", slog.GroupValue(slog.Any("req", unrenderable{Password: "SYNTH-PW-55", Wake: make(chan int)})))
		return errWork
	})
	mustNotLeak(t, line, "SYNTH-PW", "SYNTH-KEY", "SYNTH-SECRET", "SYNTH-BYTES", "SYNTH-DEEP-TAIL")
	for _, want := range []string{`synth-model`, `synth-label`, `\"Password\":\"<redacted>\"`, `\"Secret\":\"<redacted>\"`,
		`\"Payload\":\"<14 bytes>\"`, `<unrenderable>`, `<truncated>`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
	if len(line) > 16<<10 {
		t.Fatalf("event is %d bytes", len(line))
	}
}

// A supplied trace ID that is not used is reported as a conflict, but only a
// W3C-shaped one is kept as text: anything else leaves a fixed marker.
func TestUnitInvalidSuppliedTraceKeepsOnlyAMarker(t *testing.T) {
	const valid = "4bf92f3577b34da6a3ce929d0e0e4736"
	for name, run := range map[string]func(log *slog.Logger){
		"root": func(log *slog.Logger) {
			_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.trace", Module: seam.ModuleDiag, TraceID: "SYNTH-CALLER-TEXT-61 password=x"})
			u.End(nil)
		},
		"child": func(log *slog.Logger) {
			ctx, parent := StartUnit(context.Background(), log, UnitSpec{Kind: "test.parent", Module: seam.ModuleDiag})
			_, u := StartUnit(ctx, log, UnitSpec{Kind: "test.trace", Module: seam.ModuleDiag, TraceID: "SYNTH-CALLER-TEXT-62"})
			u.End(nil)
			parent.End(nil)
		},
		"child-valid": func(log *slog.Logger) {
			ctx, parent := StartUnit(context.Background(), log, UnitSpec{Kind: "test.parent", Module: seam.ModuleDiag})
			_, u := StartUnit(ctx, log, UnitSpec{Kind: "test.trace", Module: seam.ModuleDiag, TraceID: valid})
			u.End(nil)
			parent.End(nil)
		},
	} {
		var out bytes.Buffer
		dh := New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace}))
		dh.SetLevel(LevelTrace)
		run(slog.New(dh))
		mustNotLeak(t, out.String(), "SYNTH-CALLER")
		want := `"trace_id_conflict":"` + invalidTraceMarker + `"`
		if name == "child-valid" {
			want = `"trace_id_conflict":"` + valid + `"`
		}
		if !strings.Contains(out.String(), want) {
			t.Fatalf("%s: event lacks %s: %s", name, want, out.String())
		}
	}
}

// A derived logger's group named like a canonical key is renamed, so the
// event's own key appears once in both sink formats.
func TestUnitDerivedLoggerGroupDoesNotCollideWithCanonicalKeys(t *testing.T) {
	var js, txt bytes.Buffer
	opts := &slog.HandlerOptions{Level: LevelTrace}
	for _, c := range []struct {
		out   *bytes.Buffer
		h     slog.Handler
		count string
	}{{&js, slog.NewJSONHandler(&js, opts), `"cause":`}, {&txt, slog.NewTextHandler(&txt, opts), `cause.detail=`}} {
		log := slog.New(New(c.h)).With("cause.code", "SYNTH-FLAT-63").WithGroup("cause").With("detail", "synthetic logger detail")
		func() (err error) {
			_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.collide", Module: seam.ModuleDiag})
			defer u.End(&err)
			return errWork
		}()
		line := c.out.String()
		if got := strings.Count(line, c.count); got != 1 {
			t.Fatalf("%s appears %d times: %s", c.count, got, line)
		}
		for _, want := range []string{"synthetic logger detail", "cause_", "SYNTH-FLAT-63"} {
			if !strings.Contains(line, want) {
				t.Fatalf("event lacks %s: %s", want, line)
			}
		}
	}
}

// Every typed error in a join is kept: the first is the cause, each other
// one follows in the chain by its operator-safe text, never its underlying
// provider message.
func TestUnitDistinctTypedSiblingsAreAllKept(t *testing.T) {
	first := seam.TypedError{Code: "ERR-SYNTH-A", Message: "synthetic first refusal",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "a", Message: "SYNTH-UNDERLYING-71"}}
	second := &seam.TypedError{Code: "ERR-SYNTH-B", Message: "synthetic second refusal",
		UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "b", Message: "SYNTH-UNDERLYING-72"}}
	line := jsonUnit(t, func(u *Unit) error {
		return errors.Join(first, errors.New("synthetic plain failure"), second)
	})
	mustNotLeak(t, line, "SYNTH-UNDERLYING")
	for _, want := range []string{`"code":"ERR-SYNTH-A"`, `"synthetic plain failure"`, `"ERR-SYNTH-B: synthetic second refusal"`} {
		if !strings.Contains(line, want) {
			t.Fatalf("event lacks %s: %s", want, line)
		}
	}
	if strings.Count(line, "synthetic first refusal") != 1 {
		t.Fatalf("the cause's own text is repeated in the chain: %s", line)
	}
}

// An event routed to the boot hold whose hold releases before it is written
// is judged against the configured floor then, not dropped and not let past.
func TestUnitHoldReleasedWhileBuildingRechecksTheFloor(t *testing.T) {
	for _, c := range []struct {
		module seam.ModuleName
		floor  slog.Level
		want   bool
	}{{"", slog.LevelInfo, true}, {"", slog.LevelWarn, false}, {seam.ModuleDiag, slog.LevelInfo, true}, {seam.ModuleDiag, slog.LevelWarn, false}} {
		var out bytes.Buffer
		dh := New(slog.NewJSONHandler(&out, &slog.HandlerOptions{Level: LevelTrace}))
		dh.HoldBelowFloor(0)
		log := slog.New(dh)
		ev := UnitEvent{Kind: "test.race", Module: c.module, Level: slog.LevelInfo, Outcome: seam.UnitOutcomeNoop,
			StartedAt: time.Unix(1764201600, 0), EndedAt: time.Unix(1764201601, 0)}
		route := unitRouteFor(log, ev)
		if route != routeHold {
			t.Fatalf("module %q: route = %v, want the hold", c.module, route)
		}
		dh.SetLevel(c.floor)
		dh.ReleaseHeld(false)
		if !emitUnit(log, ev, route) {
			t.Fatal("emit failed")
		}
		if got := strings.Contains(out.String(), `"unit_kind":"test.race"`); got != c.want {
			t.Fatalf("module %q floor %v: written = %v, want %v: %s", c.module, c.floor, got, c.want, out.String())
		}
	}
}

// A previous session's cause keeps only the members a unit event writes.
func TestRingImportKeepsOnlyCanonicalCauseMembers(t *testing.T) {
	jsonLine := `{"time":"2026-11-27T00:00:00Z","level":"ERROR","msg":"unit.end","module":"message","operation_id":"op-synth-8",` +
		`"cause":{"code":"ERR-SYNTH","type":"exit_status","detail":"synthetic exit","note":"SYNTH-PRIVATE-81","argv":"SYNTH-PRIVATE-82"}}` + "\n"
	textLine := `time=2026-11-27T00:00:00Z level=ERROR msg=unit.end module=message operation_id=op-synth-9 ` +
		`cause.type=exit_status cause.detail="synthetic exit" cause.note=SYNTH-PRIVATE-83` + "\n"
	rows := append(parsePrevious([]byte(jsonLine)), parsePreviousText([]byte(textLine))...)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, e := range rows {
		for k, v := range e.Attrs {
			if strings.Contains(v, "SYNTH-PRIVATE") || k == "cause.note" || k == "cause.argv" {
				t.Fatalf("row %s keeps %s=%q", e.OperationID, k, v)
			}
		}
		if e.Attrs["cause.detail"] != "synthetic exit" || e.Attrs["cause.type"] != "exit_status" {
			t.Fatalf("row %s lost a canonical member: %+v", e.OperationID, e.Attrs)
		}
	}
}
