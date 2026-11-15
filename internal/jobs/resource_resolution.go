package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var _ seam.JobLegacyResourceResolver = (*Store)(nil)

// ResolveLegacyResources changes only the job's disposition, never process
// evidence. All output/cancel/waiter facts are reloaded under the store lock.
func (s *Store) ResolveLegacyResources(ctx context.Context, command seam.JobResolveResourcesCommand, owner seam.HostProcessIdentity, observation seam.HostProcessObservation) (seam.JobRecord, error) {
	if err := ctx.Err(); err != nil {
		return seam.JobRecord{}, err
	}
	if err := validateTarget(command.JobTarget); err != nil {
		return seam.JobRecord{}, err
	}
	finish, err := s.beginMutation(ctx, command.JobID)
	if err != nil {
		return seam.JobRecord{}, err
	}
	s.mu.Lock()
	defer s.unlockMutation(finish)
	b, err := s.load(command.JobTarget)
	if err != nil {
		return seam.JobRecord{}, err
	}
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
	if command.ExpectedRevision != r.ControlRevision {
		return seam.JobRecord{}, jobErr(seam.CodeJobStale, "job changed; inspect it before resolving resources")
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
	if err := s.saveMutation(b); err != nil {
		return seam.JobRecord{}, err
	}
	delete(s.active, command.JobTarget)
	if result != nil {
		s.insertResult(*result, at)
	}
	s.logState(b.Record, "operator_resolved_resources_retained")
	return b.Record, nil
}
