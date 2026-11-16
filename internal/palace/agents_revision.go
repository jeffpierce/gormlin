package palace

import "context"

// AgentsRevision answers "may any standing agent have changed?" without
// reading one. The answer is an opaque string that changes whenever the agents
// database's saved bytes change (snapshot or journal) and is comparable for
// equality only: it carries no order, no sequence and no generation a caller
// could act on, so nothing outside the Palace can treat it as a view of the
// Palace. It changes on ANY write to the agents database, not only on an edit
// to one agent, so a caller that sees it change reads the agent it cares about
// and decides for itself whether anything it uses moved.
//
// The read is the cheap half of CurrentGeneration: the published bytes are read
// and hashed under the Store lock, with no decode and nothing cached, so a caller
// may ask on a short interval.
func (s *Store) AgentsRevision(ctx context.Context) (string, error) {
	if err := s.projectionPreflight(ctx, AgentsDatabase); err != nil {
		return "", err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, wal, err := s.readPublishedArtifactsLocked(AgentsDatabase)
	if err != nil {
		return "", agentEntryError("agents_revision_unavailable", "The Palace agents database can't be read, so whether a standing agent changed is unknown: "+err.Error())
	}
	return journalGenerationDigest(raw, wal), nil
}
