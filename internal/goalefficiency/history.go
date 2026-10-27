package goalefficiency

import (
	"context"
	"encoding/base64"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) ReadHistory(ctx context.Context, q seam.GoalEfficiencyHistoryQuery) (seam.GoalEfficiencyHistoryReply, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyHistoryReply{}, err
	}
	if q.SchemaVersion != seam.SchemaGoalEfficiencyHistory || q.PrincipalID == "" || (q.GoalID == "" && q.StandingAgentID == "") || (q.GoalID != "" && q.StandingAgentID != "") {
		return seam.GoalEfficiencyHistoryReply{}, fmt.Errorf("exact principal and either goal or standing-agent scope required")
	}
	limit := q.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return seam.GoalEfficiencyHistoryReply{}, fmt.Errorf("history page size must be between 1 and 100")
	}
	offset, err := decodeCursor(q.Cursor)
	if err != nil {
		return seam.GoalEfficiencyHistoryReply{}, err
	}
	var out seam.GoalEfficiencyHistoryReply
	out.Rubrics = make([]seam.GoalEfficiencyRubricVersion, 0)
	out.Acceptances = make([]seam.GoalEfficiencyAcceptanceEvent, 0)
	out.Assessments = make([]seam.GoalEfficiencyAssessment, 0)
	rubrics, err := s.readRubrics()
	if err != nil {
		return out, err
	}
	var ownRubrics []seam.GoalEfficiencyRubricVersion
	for _, r := range rubrics {
		if r.PrincipalID == q.PrincipalID {
			ownRubrics = append(ownRubrics, r)
		}
	}
	acceptances, err := s.acceptances(ctx, q.PrincipalID, q.GoalID, q.StandingAgentID)
	if err != nil {
		return out, err
	}
	inScope := map[seam.OpaqueID]bool{}
	for _, a := range acceptances {
		inScope[a.GoalID] = true
	}
	var assessments []seam.GoalEfficiencyAssessment
	s.mu.Lock()
	for _, rec := range s.assessments {
		if rec.principal == q.PrincipalID && inScope[rec.assessment.GoalID] {
			assessments = append(assessments, rec.assessment)
		}
	}
	s.mu.Unlock()
	more := false
	var pageMore bool
	out.Rubrics, pageMore = newestPage(ownRubrics, limit, offset)
	more = more || pageMore
	out.Acceptances, pageMore = newestPage(acceptances, limit, offset)
	more = more || pageMore
	out.Assessments, pageMore = newestPage(assessments, limit, offset)
	more = more || pageMore
	if more {
		out.NextCursor = encodeCursor(offset + limit)
	}
	return out, nil
}

// newestPage returns one page of items, newest first (items arrive oldest first).
func newestPage[T any](items []T, limit, offset int) ([]T, bool) {
	page := make([]T, 0, limit)
	for i := len(items) - 1 - offset; i >= 0 && len(page) < limit; i-- {
		page = append(page, items[i])
	}
	return page, len(items)-offset-len(page) > 0
}

func decodeCursor(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, fmt.Errorf("invalid history cursor")
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("invalid history cursor")
	}
	return n, nil
}

func encodeCursor(n int) string { return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(n))) }
