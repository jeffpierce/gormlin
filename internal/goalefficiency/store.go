package goalefficiency

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const owner = "goal-efficiency"
const timeFormat = time.RFC3339Nano

// settingsSection is the settings.json section this package owns: the
// operator's rubric versions. Acceptances are kept in the goal files they are
// about, and so are the assessments computed for them.
const settingsSection = "goal_efficiency"

type rubricSettings struct {
	Rubrics []seam.GoalEfficiencyRubricVersion `json:"rubrics"`
}

// acceptanceHome is implemented by the goal authority (*goals.Store), which
// keeps acceptance events inside each goal's job file.
type acceptanceHome interface {
	ReplayEfficiencyAcceptance(context.Context, seam.GoalEfficiencyAcceptanceCommand, seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAcceptanceEvent, bool, error)
	AppendEfficiencyAcceptance(context.Context, seam.GoalEfficiencyAcceptanceEvent, seam.GoalEfficiencyAcceptanceCommand, seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAcceptanceEvent, error)
	EfficiencyAcceptances(ctx context.Context, principal, goal, standing seam.OpaqueID) ([]seam.GoalEfficiencyAcceptanceEvent, error)
	AppendEfficiencyAssessment(context.Context, seam.GoalEfficiencyAssessment) error
	EfficiencyAssessments(ctx context.Context, goal, standing seam.OpaqueID) ([]seam.GoalEfficiencyAssessment, error)
}

type Service struct {
	homes    *homes.Homes
	goals    seam.GoalAuthority
	specs    seam.GoalSpecRevisionReader
	receipts seam.GoalCompletionReceiptReader

	mu sync.Mutex
}

func New(l *homes.Homes, goals seam.GoalAuthority, specs seam.GoalSpecRevisionReader, receipts seam.GoalCompletionReceiptReader) *Service {
	return &Service{homes: l, goals: goals, specs: specs, receipts: receipts}
}

func (s *Service) ready() error {
	if s == nil || s.homes == nil || s.goals == nil || s.specs == nil || s.receipts == nil {
		return fmt.Errorf("goal efficiency authority unavailable")
	}
	return nil
}

// home is where acceptance events are kept. A spec reader that cannot keep them
// is a composition error, reported where it is first needed.
func (s *Service) home() (acceptanceHome, error) {
	h, ok := s.specs.(acceptanceHome)
	if !ok {
		return nil, fmt.Errorf("goal efficiency: the goal authority %T does not keep acceptance events", s.specs)
	}
	return h, nil
}

func (s *Service) acceptances(ctx context.Context, principal, goal, standing seam.OpaqueID) ([]seam.GoalEfficiencyAcceptanceEvent, error) {
	h, err := s.home()
	if err != nil {
		return nil, err
	}
	return h.EfficiencyAcceptances(ctx, principal, goal, standing)
}

func (s *Service) readRubrics() ([]seam.GoalEfficiencyRubricVersion, error) {
	var v rubricSettings
	if _, err := s.homes.Settings.Read(settingsSection, &v); err != nil {
		return nil, fmt.Errorf("goal efficiency: read rubrics: %w", err)
	}
	return v.Rubrics, nil
}

func now() time.Time { return time.Now().UTC() }
