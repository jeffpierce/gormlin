package jobcontrol

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) ListHeldJobResults(ctx context.Context, actor seam.JobControlActor) (seam.HeldJobResultList, error) {
	qualified, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.HeldJobResultList{}, err
	}
	if qualified.Endpoint.PrincipalID == "" || a.Owner.MachineID == "" {
		return seam.HeldJobResultList{}, problem(seam.CodeJobDenied, "held result list requires a selected principal and owner machine")
	}
	store, ok := a.Store.(seam.HeldJobResultResolutionStore)
	if !ok {
		return seam.HeldJobResultList{}, problem(seam.CodeRouteUnavailable, "held job result resolution is unavailable")
	}
	return store.ListHeldJobResults(ctx, qualified.Endpoint.PrincipalID, a.Owner.MachineID)
}

func (a *Authority) ResolveHeldJobResult(ctx context.Context, actor seam.JobControlActor, command seam.HeldJobResultResolveCommand) (seam.HeldJobResultResolveReply, error) {
	qualified, err := a.QualifyJobActor(ctx, actor)
	if err != nil {
		return seam.HeldJobResultResolveReply{}, err
	}
	if qualified.Endpoint.PrincipalID == "" || a.Owner.MachineID == "" || command.Actor == "" {
		return seam.HeldJobResultResolveReply{}, problem(seam.CodeJobDenied, "held result resolution requires a qualified actor and owner machine")
	}
	command.PrincipalID, command.OwnerMachineID = qualified.Endpoint.PrincipalID, a.Owner.MachineID
	store, ok := a.Store.(seam.HeldJobResultResolutionStore)
	if !ok {
		return seam.HeldJobResultResolveReply{}, problem(seam.CodeRouteUnavailable, "held job result resolution is unavailable")
	}
	return store.ResolveHeldJobResult(ctx, command)
}

var _ seam.HeldJobResultController = (*Authority)(nil)
