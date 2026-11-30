package dag_test

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	dagtool "github.com/jeffpierce/gormlin/internal/tools/dag"
)

func TestIndependent398ToolRetryWithText(t *testing.T) {
	dag.RunReview398ToolRetry(t, func(ctx context.Context, c *conversation.Store, control seam.DAGControl, endpoint seam.SurfaceEndpoint, read func(context.Context) (config.Snapshot, error)) tools.RichHandler {
		return dagtool.Handler(dagtool.Config{Lifetime: ctx, Store: c, Control: control, Endpoint: endpoint, ReadConfig: read})
	})
}
