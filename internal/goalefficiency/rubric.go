package goalefficiency

import (
	"context"
	"log/slog"
	"encoding/json"
	"fmt"
	"math/big"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)

func validBaseline(value string, integer bool) bool {
	r, ok := new(big.Rat).SetString(value)
	if !ok || r.Sign() <= 0 {
		return false
	}
	return !integer || r.IsInt()
}

func validateRubric(c seam.GoalEfficiencyRubricCommand) error {
	if c.SchemaVersion != seam.SchemaGoalEfficiencyRubric || c.CommandID == "" || strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.ComparableScope) == "" || strings.TrimSpace(c.Complexity) == "" {
		return fmt.Errorf("schema, command ID, name, comparable scope, and complexity are required")
	}
	if c.TokenBaseline == nil && c.MoneyBaseline == nil {
		return fmt.Errorf("configure a token baseline, a monetary baseline, or both")
	}
	if b := c.TokenBaseline; b != nil {
		if !allowedMetric(b.Metric) || !validBaseline(b.Value, true) || len(b.EvidenceRefs) == 0 {
			return fmt.Errorf("token baseline needs a canonical metric, positive whole value, and evidence references")
		}
	}
	if b := c.MoneyBaseline; b != nil {
		if (b.Kind != "estimated_api_cost" && b.Kind != "actual_billed_cost") || !currencyCode.MatchString(b.Currency) || !validBaseline(b.Value, false) || len(b.EvidenceRefs) == 0 {
			return fmt.Errorf("money baseline needs an explicit supported kind, ISO currency, positive value, and evidence references")
		}
	}
	return nil
}

func allowedMetric(metric string) bool {
	switch metric {
	case "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_5m_tokens", "cache_write_1h_tokens", "reasoning_tokens", "total_tokens":
		return true
	default:
		return false
	}
}

func (s *Service) RecordRubricVersion(ctx context.Context, c seam.GoalEfficiencyRubricCommand, actor seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyRubricVersion, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyRubricVersion{}, err
	}
	if actor.PrincipalID == "" || actor.Actor != seam.GoalActorOperator {
		return seam.GoalEfficiencyRubricVersion{}, fmt.Errorf("operator context required")
	}
	if err := validateRubric(c); err != nil {
		return seam.GoalEfficiencyRubricVersion{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var settings rubricSettings
	if _, err := s.ledger.Homes().Settings.Read(settingsSection, &settings); err != nil {
		return seam.GoalEfficiencyRubricVersion{}, fmt.Errorf("goal efficiency: read rubrics: %w", err)
	}
	rubricID := c.RubricID
	if rubricID == "" {
		rubricID = seam.NewOpaqueID()
	}
	var prev uint64
	for _, r := range settings.Rubrics {
		if r.RubricID == rubricID && r.PrincipalID == actor.PrincipalID && r.Version > prev {
			prev = r.Version
		}
	}
	out := seam.GoalEfficiencyRubricVersion{RubricID: rubricID, Version: prev + 1, PreviousVersion: prev, Name: strings.TrimSpace(c.Name), ComparableScope: strings.TrimSpace(c.ComparableScope), Complexity: strings.TrimSpace(c.Complexity), TokenBaseline: c.TokenBaseline, MoneyBaseline: c.MoneyBaseline, PrincipalID: actor.PrincipalID, Actor: actor.Actor, CreatedAt: now()}
	settings.Rubrics = append(settings.Rubrics, out)
	if err := s.ledger.Homes().Settings.Write(settingsSection, settings); err != nil {
		return out, fmt.Errorf("goal efficiency: write rubrics: %w", err)
	}
	slog.Info("goal efficiency rubric recorded", "module", "goalefficiency", "rubric_id", out.RubricID, "version", out.Version)
	return out, nil
}

func unmarshal(data string, out any) error { return json.Unmarshal([]byte(data), out) }
