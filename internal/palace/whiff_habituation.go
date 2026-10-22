// ported from gormlin-app internal/palace/whiff_habituation.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split across whiff_habituation.go (type, constructors,
// Evaluate paths) and whiff_habituation_records.go (RecordShown, Records,
// Reset, locked helpers) for the 300-line bound — the quarry file is 300
// lines exactly and this port's header comments pushed it over. Both parts
// carry this same header. Otherwise: none; in-memory, per-process state
// with no Store or View dependency, unchanged from the quarry.
// divergences: R47 whiff admission belongs to palace-tool-face; recall
// consumes candidates. This is the pipeline-internal, prompt-shape-keyed
// habituation stage; it is distinct from the tool-face's own session-keyed
// habituation window (internal/toolface, palace-tool-face.v1.md's "20-minute
// per-session habituation window keyed session plus database plus memory
// id"), which is a separate, transport-level knob applied after this stage.
package palace

import (
	"math"
	"strconv"
	"sync"
	"time"
)

// WhiffHabituationStage suppresses a candidate that has already been
// admitted for the same prompt shape without any changed evidence. The
// stage records the admission rather than keeping only a boolean: Records
// is the receipt an operator can inspect when shadow mode says that a
// repeat was suppressed.
//
// A zero-value stage is ready for use. By default records remain active
// until Reset or replacement by a newer observation. Call
// SetRecencyWindow when the caller has an explicit recency policy; no
// duration is hidden in this stage.
type WhiffHabituationStage struct {
	mu             sync.RWMutex
	shown          map[whiffHabituationKey]WhiffHabituationRecord
	promptShape    string
	promptShapeSet bool
	evidence       string
	now            func() time.Time
	recencyWindow  time.Duration
}

// WhiffHabituationRecord is the inspectable receipt for one candidate that
// the stage admitted as shown. Candidate is copied by value, so later
// caller mutations cannot rewrite the explanation for an earlier decision.
type WhiffHabituationRecord struct {
	PromptShape string
	Candidate   WhiffCandidate
	Evidence    string
	ShownAt     time.Time
	Applied     float64
}

type whiffHabituationKey struct {
	database    string
	memoryID    int64
	subject     string // fallback identity when MemoryID is not assigned
	body        string // fallback identity when MemoryID is not assigned
	promptShape string
}

// NewWhiffHabituationStage constructs an empty habituation stage. An
// optional prompt shape is useful when a stage is scoped to one prompt;
// callers that reuse a stage can instead call SetPromptShape before each
// evaluation.
func NewWhiffHabituationStage(promptShape ...string) *WhiffHabituationStage {
	s := &WhiffHabituationStage{}
	if len(promptShape) != 0 {
		s.promptShape = promptShape[0]
		s.promptShapeSet = true
	}
	return s
}

// NewHabituationStage is the short constructor name used by package-local
// pipeline assembly. It has the same semantics as
// NewWhiffHabituationStage.
func NewHabituationStage(promptShape ...string) *WhiffHabituationStage {
	return NewWhiffHabituationStage(promptShape...)
}

var _ WhiffStage = (*WhiffHabituationStage)(nil)

func (s *WhiffHabituationStage) Name() string { return "habituation" }

// SetPromptShape selects the shape component of subsequent habituation
// keys. A shape change deliberately creates a new key: the same memory can
// be a useful pointer in a materially different prompt.
func (s *WhiffHabituationStage) SetPromptShape(shape string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promptShape = shape
	s.promptShapeSet = true
}

// SetEvidence adds caller-supplied evidence to subsequent observations. The
// candidate fields are also evidence; this covers context absent from the
// reserved WhiffCandidate type.
func (s *WhiffHabituationStage) SetEvidence(evidence string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evidence = evidence
}

// SetRecencyWindow configures how long a receipt suppresses an unchanged
// repeat. A non-positive duration means that the stage retains receipts
// until Reset, which is useful when the owner defines recency by
// prompt/session lifetime instead of wall-clock time.
func (s *WhiffHabituationStage) SetRecencyWindow(window time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recencyWindow = window
}

// SetClock replaces the time source used for receipts and recency checks;
// nil restores wall-clock time.
func (s *WhiffHabituationStage) SetClock(clock func() time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = clock
}

// Evaluate implements WhiffStage. An admission is treated as shown and is
// recorded immediately, which makes repeated direct stage evaluation safe.
// A caller that has a later render boundary may call RecordShown as well;
// it refreshes the same receipt with the exact rendered context.
func (s *WhiffHabituationStage) Evaluate(c *WhiffCandidate) WhiffDecision {
	if s == nil {
		return WhiffDecision{Stage: "habituation", Admit: false, Reason: WhiffReasonHabituated, Applied: WhiffAdmissionThreshold()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.evaluateLocked(s.promptShapeForLocked(c), s.evidence, c)
}

// EvaluateFor evaluates a candidate under an explicit prompt shape while
// preserving the stage's configured evidence context.
func (s *WhiffHabituationStage) EvaluateFor(promptShape string, c *WhiffCandidate) WhiffDecision {
	if s == nil {
		return WhiffDecision{Stage: "habituation", Admit: false, Reason: WhiffReasonHabituated, Applied: WhiffAdmissionThreshold()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.evaluateLocked(promptShape, s.evidence, c)
}

// EvaluateWithContext is the explicit form for callers that have both the
// prompt shape and evidence at the pipeline boundary.
func (s *WhiffHabituationStage) EvaluateWithContext(promptShape, evidence string, c *WhiffCandidate) WhiffDecision {
	if s == nil {
		return WhiffDecision{Stage: "habituation", Admit: false, Reason: WhiffReasonHabituated, Applied: WhiffAdmissionThreshold()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.evaluateLocked(promptShape, evidence, c)
}

func (s *WhiffHabituationStage) evaluateLocked(promptShape, evidence string, c *WhiffCandidate) WhiffDecision {
	applied := WhiffAdmissionThreshold()
	decision := WhiffDecision{Stage: s.Name(), Applied: applied}
	if c == nil {
		decision.Reason = WhiffReasonPromptIneligible
		return decision
	}
	if promptShape == "" {
		promptShape = "segment:" + strconv.Itoa(c.SegmentIndex)
	}
	if !c.ExactAnchor && (math.IsNaN(c.Score) || math.IsNaN(applied) || c.Score < applied) {
		decision.Reason = WhiffReasonBelowThreshold
		return decision
	}

	key := whiffHabituationKeyFor(promptShape, c)
	if previous, ok := s.shown[key]; ok && s.isRecentLocked(previous.ShownAt) && sameWhiffEvidence(previous, c, evidence) {
		decision.Reason = WhiffReasonHabituated
		return decision
	}

	decision.Admit = true
	if c.ExactAnchor {
		decision.Reason = WhiffReasonAdmittedExactAnchor
	} else {
		decision.Reason = WhiffReasonAdmittedThreshold
	}
	s.recordShownLocked(promptShape, evidence, c, applied)
	return decision
}

// RecordShown, Records, Reset and the locked helpers below live in
// whiff_habituation_records.go, split out for the 300-line bound.
