package jobs

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobLegacyResourceResolver = (*Store)(nil)

// ResolveLegacyResources changes only the job's disposition, never process
// evidence. All output/cancel/waiter facts are reloaded under the store lock.
// Every call ends in one terminal job event (terminal_event.go).
func (s *Store) ResolveLegacyResources(ctx context.Context, command seam.JobResolveResourcesCommand, owner seam.HostProcessIdentity, observation seam.HostProcessObservation) (resolved seam.JobRecord, err error) {
	var b body
	var finish func()
	var wait time.Duration
	if err = ctx.Err(); err == nil {
		if err = validateTarget(command.JobTarget); err == nil {
			b, finish, wait, err = s.lockedLoad(ctx, command.JobTarget)
		}
	}
	unit := s.startTerminalUnit(ctx, unitJobResolveResources, command.JobTarget, b.Record.Producer.OperationID)
	defer unit.End(&err)
	unit.AddStage("lock_wait", wait)
	wrote := false
	defer func() { endTerminalFailure(unit, err, wrote) }()
	if err != nil {
		return seam.JobRecord{}, err
	}
	defer s.unlockMutation(finish)
	r := b.Record
	if !sameOwner(r.Owner, owner) || observation.State != "dead" || observation.ObservedAt.IsZero() ||
		command.Actor.Endpoint.PrincipalID == "" || command.Actor.Endpoint.PrincipalID != r.Producer.PrincipalID || command.Actor.Endpoint.HostID == "" {
		return seam.JobRecord{}, jobErr(seam.CodeJobDenied, "resource resolution lacks qualified owner death or actor scope")
	}
	if r.ExternalOutcomeUnconfirmed || seam.JobUsesContainer(r) {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "legacy resource resolution cannot resolve an external container outcome")
	}
	if r.State == seam.JobTerminal || seam.JobResourcesRetained(r) || r.Process == nil || (r.Exit != nil && r.Exit.RootExited && r.Exit.GroupEmpty) {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "job is not an unresolved legacy process group")
	}
	if r.Output != nil && !r.Output.Closed {
		return seam.JobRecord{}, jobErr(seam.CodeJobConflict, "retained output must be finalized before resource resolution")
	}
	at := now()
	b.Record.ResourceResolution = &seam.JobResourceResolution{
		Disposition: seam.JobResolutionKeepResources, ReasonCode: "legacy_windows_group_unobservable",
		ResolvedAt: at, PrincipalID: command.Actor.Endpoint.PrincipalID, HostID: command.Actor.Endpoint.HostID,
		OwnerObservation: observation,
	}
	b.Record.State, b.Record.Outcome = seam.JobTerminal, seam.JobInterrupted
	b.Record.ReasonCode, b.Record.Cause = "operator_resolved_resources_retained", seam.JobRetainedResourcesWarning
	b.Record.UpdatedAt = at
	b.Record.ControlRevision++
	result := settleWaiter(&b)
	var report jobfiles.WriteReport
	wrote = true
	if err = s.saveTerminal(b, &report); err != nil {
		return seam.JobRecord{}, err
	}
	delete(s.active, command.JobTarget)
	if result != nil {
		s.insertResult(*result, at)
	}
	recordTerminal(unit, b.Record, report)
	unit.SetEffect(seam.EffectCommitted)
	return b.Record, nil
}
