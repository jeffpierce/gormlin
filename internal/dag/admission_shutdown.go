package dag

// A prepared admission that returned without proving its effect settled
// (finish in admission_action.go) keeps its Jobs use in the admission book so
// recovery can read its summary; only releasePreparedAdmission, reached from a
// stopped run's settle pass, ever gives that use back. Nothing in the process
// does it for a failed or interrupted admission of a run nobody stops, so
// BeginAdmissionDrain never reports Done for it. That is how an orderly
// restart sat forever on "DAG admission drain remains pending".
//
// At shutdown that retention protects nothing: the held entry has no goroutine
// running in it (finish already ran), its summary is process-local and dies with
// the process, and the durable truth is the run's AdmissionPending attempt,
// which the next boot's settle pass reconciles. So shutdown may release it.

// ShutdownUse names one use a shutdown drain is waiting on or released.
type ShutdownUse struct {
	RunID, TaskID, AttemptID string
	// Cause says why the use was still held: unresolved_effect,
	// entered_not_returned, entered_failed, or running (a live admission).
	Cause string
}

func (a *preparedAdmissionAction) shutdownCause() string {
	switch {
	case !a.held:
		return "running"
	case a.unresolved:
		return "unresolved_effect"
	case !a.returned:
		return "entered_not_returned"
	default:
		return "entered_failed"
	}
}

// ReleaseHeldAdmissions gives back the Jobs use of every held prepared
// admission this Store owns and returns what it released. Live admissions (not
// held) are left to finish. The runs keep their durable AdmissionPending
// attempts, so the next boot settles them; nothing is cancelled here.
func (s *Store) ReleaseHeldAdmissions() []ShutdownUse {
	var released []ShutdownUse
	var uses []*deletionGuardUse
	preparedAdmissions.Lock()
	for key, a := range preparedAdmissions.items {
		if !a.held || a.use == nil || a.use.book != &s.admissionUses {
			continue
		}
		released = append(released, ShutdownUse{RunID: key.run, TaskID: key.task, AttemptID: a.attempt, Cause: a.shutdownCause()})
		uses = append(uses, a.use)
		delete(preparedAdmissions.items, key)
		preparedAdmissions.gitBytes -= a.gitBytes
	}
	preparedAdmissions.Unlock()
	for _, use := range uses {
		use.finish()
	}
	return released
}

// PendingShutdownUses reports what the named drain ("admission" or
// "worktree_offer") still waits on: the total number of entered uses and,
// for admissions, the ones that can be named.
func (s *Store) PendingShutdownUses(drain string) (total int, named []ShutdownUse) {
	var book *deletionGuardUseBook
	switch drain {
	case "admission":
		book = &s.admissionUses
	case "worktree_offer":
		book = &s.worktreeOfferUses
	default:
		return 0, nil
	}
	book.mu.Lock()
	total = len(book.uses)
	book.mu.Unlock()
	if drain != "admission" {
		return total, nil
	}
	preparedAdmissions.Lock()
	defer preparedAdmissions.Unlock()
	for key, a := range preparedAdmissions.items {
		if a.use != nil && a.use.book == book {
			named = append(named, ShutdownUse{RunID: key.run, TaskID: key.task, AttemptID: a.attempt, Cause: a.shutdownCause()})
		}
	}
	return total, named
}
