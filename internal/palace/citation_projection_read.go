package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const citationProjectionReadAttempts = 2

// freshView checks that all source generations still match the borrowed view.
func (p *citationProjection) freshView(ctx context.Context, scope []string, generations []Generation) (bool, error) {
	if len(scope) == 0 {
		return false, nil
	}
	byDatabase := make(map[string]Generation, len(generations))
	for _, g := range generations {
		byDatabase[g.Database] = g
	}
	for _, name := range scope {
		current, err := p.source.CurrentGeneration(ctx, name)
		stamped, ok := byDatabase[name]
		if err != nil {
			return false, err
		}
		if !ok || stamped != current {
			return false, nil
		}
	}
	return true, nil
}

func citationInputsChangedError() error {
	return projectionError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction,
		"Palace citation inputs kept changing while the read was prepared. Retry the request.", CauseProjectionStale)
}
