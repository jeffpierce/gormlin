package webmcp

import "github.com/jeffpierce/gormlin/internal/seam"

// Answer kinds in the ledger.
const (
	answerConsent     = "consent"
	answerInteraction = "interaction"
	answerForget      = "forget"
)

type settledAnswer struct {
	kind   string
	target string
	reply  any
}

// answerLedger remembers the last maxSettledAnswer settled operator answers by
// command_id, so a retried answer returns its first reply. Guarded by
// Service.mu.
type answerLedger struct {
	order []seam.OpaqueID
	byCmd map[seam.OpaqueID]settledAnswer
}

// lookupLocked returns the first reply for command when it is remembered for
// the same kind and target, and a conflict when it names something else.
func (s *Service) lookupLocked(command seam.OpaqueID, kind, target string) (reply any, hit bool, conflict bool) {
	prior, ok := s.answers.byCmd[command]
	if !ok {
		return nil, false, false
	}
	if prior.kind != kind || prior.target != target {
		return nil, false, true
	}
	return prior.reply, true, false
}

func (s *Service) recordLocked(command seam.OpaqueID, kind, target string, reply any) {
	if s.answers.byCmd == nil {
		s.answers.byCmd = map[seam.OpaqueID]settledAnswer{}
	}
	if _, exists := s.answers.byCmd[command]; !exists {
		s.answers.order = append(s.answers.order, command)
	}
	s.answers.byCmd[command] = settledAnswer{kind: kind, target: target, reply: reply}
	for len(s.answers.order) > maxSettledAnswer {
		delete(s.answers.byCmd, s.answers.order[0])
		s.answers.order = s.answers.order[1:]
	}
}

// checkIDs validates the identifiers every operator answer carries.
func checkIDs(fields map[string]seam.OpaqueID) *seam.WebMCPError {
	for _, name := range []string{"consent_id", "interaction_id", "command_id"} {
		value, present := fields[name]
		if present && (value == "" || len(value) > 128) {
			return fail(seam.CodeWebMCPInputInvalid, seam.WebMCPCauseArgumentInvalid+name, "")
		}
	}
	return nil
}
