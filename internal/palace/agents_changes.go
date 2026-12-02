package palace

import "github.com/jeffpierce/gormlin/internal/statewatch"

// agentsChangeHub is the Store's list of readers waiting on agents writes.
type agentsChangeHub = statewatch.Hub

// SubscribeAgents returns a signal raised after each write to the agents
// database, so a reader of standing agents (a tool face's role watch) waits for
// a change instead of reading on a clock. It is raised for any agents write, not
// only for an edit to one agent; the reader decides whether anything it uses
// moved. The caller closes the signal when it stops waiting.
//
// Nothing outside this Store writes the agents database: the Palace directory
// is opened only under its writer claim, and every write of a database's
// snapshot or journal goes through appendMemoryJournalLocked or
// checkpointJournalLocked, which both report it through databaseWritten.
func (s *Store) SubscribeAgents() *statewatch.Signal {
	if s == nil {
		return statewatch.NewSignal()
	}
	return s.agentsWritten.Subscribe()
}

// databaseWritten is the one announcement of a database write: a committed
// journal frame, a replaced snapshot, or a write whose outcome is uncertain and
// may have reached disk. It runs under the Store lock and never blocks: it only
// marks each subscriber's signal pending.
func (s *Store) databaseWritten(database string) {
	if database == AgentsDatabase {
		s.agentsWritten.WakeAll()
	}
	s.notifySimilarityWritten(database)
}
