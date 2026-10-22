package goalefficiency

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/big"
	"reflect"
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
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalEfficiencyRubricVersion{}, err
	}
	defer tx.Rollback()
	var priorPrincipal, priorJSON string
	err = tx.QueryRow(ctx, "SELECT principal_id,record_json FROM goal_efficiency_rubrics WHERE command_id=?", string(c.CommandID)).Scan(&priorPrincipal, &priorJSON)
	if err == nil {
		if priorPrincipal != string(actor.PrincipalID) {
			return seam.GoalEfficiencyRubricVersion{}, fmt.Errorf("command is unavailable under this principal")
		}
		var old seam.GoalEfficiencyRubricVersion
		if err = unmarshal(priorJSON, &old); err != nil {
			return old, err
		}
		if !rubricReplayMatches(c, old) {
			return seam.GoalEfficiencyRubricVersion{}, fmt.Errorf("command ID was already used for a different rubric payload")
		}
		return old, nil
	}
	if err != sql.ErrNoRows {
		return seam.GoalEfficiencyRubricVersion{}, err
	}
	rubricID := c.RubricID
	if rubricID == "" {
		rubricID = seam.NewOpaqueID()
	}
	var version uint64
	err = tx.QueryRow(ctx, "SELECT COALESCE(MAX(version),0) FROM goal_efficiency_rubrics WHERE rubric_id=? AND principal_id=?", string(rubricID), string(actor.PrincipalID)).Scan(&version)
	if err != nil {
		return seam.GoalEfficiencyRubricVersion{}, err
	}
	prev := version
	version++
	out := seam.GoalEfficiencyRubricVersion{RubricID: rubricID, Version: version, PreviousVersion: prev, Name: strings.TrimSpace(c.Name), ComparableScope: strings.TrimSpace(c.ComparableScope), Complexity: strings.TrimSpace(c.Complexity), TokenBaseline: c.TokenBaseline, MoneyBaseline: c.MoneyBaseline, PrincipalID: actor.PrincipalID, Actor: actor.Actor, CreatedAt: now()}
	data, err := marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO goal_efficiency_rubrics(rubric_id,version,principal_id,command_id,created_at,record_json) VALUES(?,?,?,?,?,?)", string(rubricID), version, string(actor.PrincipalID), string(c.CommandID), out.CreatedAt.Format(timeFormat), data); err != nil {
		return out, err
	}
	if _, err = nextRevision(ctx, tx); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func rubricReplayMatches(c seam.GoalEfficiencyRubricCommand, saved seam.GoalEfficiencyRubricVersion) bool {
	return (c.RubricID == "" || c.RubricID == saved.RubricID) && strings.TrimSpace(c.Name) == saved.Name &&
		strings.TrimSpace(c.ComparableScope) == saved.ComparableScope && strings.TrimSpace(c.Complexity) == saved.Complexity &&
		reflect.DeepEqual(c.TokenBaseline, saved.TokenBaseline) && reflect.DeepEqual(c.MoneyBaseline, saved.MoneyBaseline)
}

func unmarshal(data string, out any) error { return json.Unmarshal([]byte(data), out) }
