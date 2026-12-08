package askuser

import "github.com/jeffpierce/gormlin/internal/seam"

// ClaimConversationApproval consumes a selected answer when it is used to
// create a grant bound to inherited operator permissions. Wait may replay a
// settled receipt; that receipt must not recreate a grant the user revoked.
func (s *Service) ClaimConversationApproval(questionID seam.OpaqueID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.byID[questionID]
	if r == nil || r.exact || r.question.Secret || r.reply.Outcome != OutcomeSelected || r.claimedConversationApproval {
		return false
	}
	r.claimedConversationApproval = true
	return true
}
