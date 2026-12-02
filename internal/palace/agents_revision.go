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
// The read is the published engine's recorded Generation token
// (engine_published.go): no file is read or hashed unless the agents files
// changed outside the Store, so a caller may ask on a short interval.
func (s *Store) AgentsRevision(ctx context.Context) (string, error) {
	if err := s.projectionPreflight(ctx, AgentsDatabase); err != nil {
		return "", err
	}
	hold := s.lockFor("agents_revision", AgentsDatabase)
	defer hold.unlock()
	p, _, err := s.viewEngineLocked(AgentsDatabase)
	if err != nil {
		return "", agentEntryError("agents_revision_unavailable", "The Palace agents database can't be read, so whether a standing agent changed is unknown: "+err.Error())
	}
	return p.token, nil
}
