package child

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type spawnSelection struct {
	binding          seam.WorkBindingIntent
	routeModel       *seam.RouteModelCoordinate
	parentBinding    *seam.WorkBindingIntent
	parentRouteModel *seam.RouteModelCoordinate
}

// childSelection reads the accepted parent's exact result target. A new child
// may name an observed route/model; omitting it for a route/model parent means
// the child uses that parent's captured target without looking at the current
// composer or an agent default. Binding IDs remain a legacy-parent path only.
func childSelection(ctx context.Context, cfg Config, snapshot config.Snapshot, p params, accepted seam.Accepted) (spawnSelection, error) {
	var out spawnSelection
	if accepted.SelectedRouteModel != nil {
		parent := *seam.CloneRouteModelCoordinate(accepted.SelectedRouteModel)
		if !parent.RouteModelIntent.Complete() || !parent.ProvenanceValid() ||
			parent.BindingProjection() != accepted.SelectedBinding {
			return out, fmt.Errorf("%s: accepted parent route/model is incomplete", seam.CodeConfigInvalid)
		}
		out.parentRouteModel = &parent
		if p.BindingID != "" {
			return out, fmt.Errorf("%s: a route/model parent cannot create a new binding-based child", seam.CodeConfigInvalid)
		}
	} else {
		if accepted.SelectedBinding.ModelBindingID == "" {
			return out, fmt.Errorf("%s: accepted parent selection is unavailable", seam.CodeConfigInvalid)
		}
		parent, err := config.WorkBindingIntentFor(snapshot.Config, accepted.SelectedBinding.ModelBindingID)
		if err != nil {
			return out, err
		}
		if _, err := config.BindingMetadata(snapshot.Config, accepted.SelectedBinding); err != nil {
			return out, err
		}
		out.parentBinding = &parent
	}

	if p.RouteModel != nil {
		return qualifyChildSelection(ctx, cfg, snapshot, out, *p.RouteModel)
	}
	if out.parentRouteModel != nil {
		return qualifyChildSelection(ctx, cfg, snapshot, out, out.parentRouteModel.RouteModelIntent)
	}
	if p.BindingID == "" {
		return out, fmt.Errorf("%s: legacy parent requires an explicit child route/model or historical binding", seam.CodeConfigInvalid)
	}
	child, err := config.WorkBindingIntentFor(snapshot.Config, p.BindingID)
	if err != nil {
		return out, err
	}
	out.binding = child
	return out, nil
}

func qualifyChildSelection(ctx context.Context, cfg Config, snapshot config.Snapshot, out spawnSelection, selected seam.RouteModelIntent) (spawnSelection, error) {
	if cfg.QualifyRouteModel == nil || !validSelection(selected) {
		return out, fmt.Errorf("%s: child route/model cannot be qualified", seam.CodeConfigInvalid)
	}
	qualified, _, refusal := cfg.QualifyRouteModel(ctx, seam.ConfigRevisionInt(int64(snapshot.Revision)), selected)
	if refusal != nil {
		return out, refusal
	}
	if !seam.SameRouteModelSelection(qualified.RouteModelIntent, selected) || !qualified.ProvenanceValid() {
		return out, fmt.Errorf("%s: child route/model qualification changed the target", seam.CodeConfigInvalid)
	}
	out.routeModel = seam.CloneRouteModelCoordinate(&qualified)
	return out, nil
}

func validSelection(r seam.RouteModelIntent) bool {
	return r.AccountID != "" && r.RouteInstanceID != "" && r.RouteTypeID != "" &&
		r.BillingLaneID != "" && r.VendorModelID != "" && r.ExecutionMode.Valid()
}
