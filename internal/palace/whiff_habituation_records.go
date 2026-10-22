// ported from gormlin-app internal/palace/whiff_habituation.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from whiff_habituation.go for the 300-line bound;
// this part carries RecordShown, Records, Reset and the lower-level locked
// helpers. See whiff_habituation.go's header for the full split rationale
// and divergences; this part has none of its own beyond the split itself.
package palace

import (
	"sort"
	"strconv"
	"time"
)

// RecordShown records the current-context candidate as actually rendered.
// It is idempotent for the same prompt, candidate, and evidence.
func (s *WhiffHabituationStage) RecordShown(c *WhiffCandidate) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c == nil {
		return
	}
	s.recordShownLocked(s.promptShapeForLocked(c), s.evidence, c, WhiffAdmissionThreshold())
}

// Records returns a stable, detached view of the latest receipt for every
// prompt/candidate pair. Sorting makes the explanation deterministic for an
// operator or a shadow-mode serializer.
func (s *WhiffHabituationStage) Records() []WhiffHabituationRecord {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	records := make([]WhiffHabituationRecord, 0, len(s.shown))
	for _, record := range s.shown {
		records = append(records, record)
	}
	sort.Slice(records, func(i, j int) bool {
		left, right := records[i], records[j]
		if left.PromptShape != right.PromptShape {
			return left.PromptShape < right.PromptShape
		}
		if left.Candidate.Database != right.Candidate.Database {
			return left.Candidate.Database < right.Candidate.Database
		}
		if left.Candidate.MemoryID != right.Candidate.MemoryID {
			return left.Candidate.MemoryID < right.Candidate.MemoryID
		}
		return left.ShownAt.Before(right.ShownAt)
	})
	return records
}

// Reset forgets all shown receipts. It is the boundary for a new operator
// conversation when the caller does not use prompt shapes to partition
// state.
func (s *WhiffHabituationStage) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shown = nil
}

func (s *WhiffHabituationStage) promptShapeForLocked(c *WhiffCandidate) string {
	if s.promptShapeSet {
		return s.promptShape
	}
	if c == nil {
		return ""
	}
	return "segment:" + strconv.Itoa(c.SegmentIndex)
}

func (s *WhiffHabituationStage) isRecentLocked(shownAt time.Time) bool {
	if s.recencyWindow <= 0 {
		return true
	}
	now := s.currentTimeLocked()
	if now.Before(shownAt) {
		return true
	}
	return now.Sub(shownAt) <= s.recencyWindow
}

func (s *WhiffHabituationStage) currentTimeLocked() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *WhiffHabituationStage) recordShownLocked(promptShape, evidence string, c *WhiffCandidate, applied float64) {
	if promptShape == "" {
		promptShape = "segment:" + strconv.Itoa(c.SegmentIndex)
	}
	if s.shown == nil {
		s.shown = make(map[whiffHabituationKey]WhiffHabituationRecord)
	}
	key := whiffHabituationKeyFor(promptShape, c)
	s.shown[key] = WhiffHabituationRecord{
		PromptShape: promptShape,
		Candidate:   *c,
		Evidence:    evidence,
		ShownAt:     s.currentTimeLocked(),
		Applied:     applied,
	}
}

func whiffHabituationKeyFor(promptShape string, c *WhiffCandidate) whiffHabituationKey {
	key := whiffHabituationKey{database: c.Database, memoryID: c.MemoryID, promptShape: promptShape}
	if c.MemoryID == 0 {
		key.subject = c.Subject
		key.body = c.Body
	}
	return key
}

func sameWhiffEvidence(previous WhiffHabituationRecord, current *WhiffCandidate, evidence string) bool {
	return previous.Evidence == evidence &&
		previous.Candidate.Score == current.Score &&
		previous.Candidate.ExactAnchor == current.ExactAnchor &&
		previous.Candidate.Subject == current.Subject &&
		previous.Candidate.Body == current.Body
}
