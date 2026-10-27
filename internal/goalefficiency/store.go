package goalefficiency

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const owner = "goal-efficiency"
const timeFormat = time.RFC3339Nano

// settingsSection is the settings.json section this package owns: the
// operator's rubric versions. Acceptances are kept in the goal files they are
// about; assessments are numbers computed from the usage log and goal files,
// so they live only in memory and are recomputed on demand.
const settingsSection = "goal_efficiency"

type rubricSettings struct {
	Rubrics []seam.GoalEfficiencyRubricVersion `json:"rubrics"`
}

// acceptanceHome is implemented by the goal authority (*goals.Store), which
// keeps acceptance events inside each goal's job file.
type acceptanceHome interface {
	AppendEfficiencyAcceptance(context.Context, seam.GoalEfficiencyAcceptanceEvent) error
	EfficiencyAcceptances(ctx context.Context, principal, goal, standing seam.OpaqueID) ([]seam.GoalEfficiencyAcceptanceEvent, error)
}

type Service struct {
	ledger   *homes.Homes // kept for ledger.Homes(); wave C replaces it with *homes.Homes
	goals    seam.GoalAuthority
	specs    seam.GoalSpecRevisionReader
	receipts seam.GoalCompletionReceiptReader

	mu          sync.Mutex
	assessments []assessmentRecord
}

// assessmentRecord is a computed assessment with the principal it belongs to.
type assessmentRecord struct {
	principal  seam.OpaqueID
	assessment seam.GoalEfficiencyAssessment
}

func New(l *homes.Homes, goals seam.GoalAuthority, specs seam.GoalSpecRevisionReader, receipts seam.GoalCompletionReceiptReader) *Service {
	return &Service{ledger: l, goals: goals, specs: specs, receipts: receipts}
}

// Migration keeps this domain's version in the ledger's migration sequence. The
// ledger holds nothing for goal efficiency any more; wave C deletes this.
func Migration() ledger.Migration {
	return ledger.Migration{Version: 87, Name: "goal-efficiency-authority-retired", SQL: []string{`SELECT 1`}}
}

func (s *Service) ready() error {
	if s == nil || s.ledger == nil || s.goals == nil || s.specs == nil || s.receipts == nil {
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
	if _, err := s.ledger.Settings.Read(settingsSection, &v); err != nil {
		return nil, fmt.Errorf("goal efficiency: read rubrics: %w", err)
	}
	return v.Rubrics, nil
}

func marshal(value any) (string, error) {
	data, err := json.Marshal(value)
	return string(data), err
}

func now() time.Time { return time.Now().UTC() }
