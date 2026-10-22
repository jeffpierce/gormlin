package bridge

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Authority exposes the message operations consumed by the bridge.
type Authority interface {
	Send(ctx context.Context, cmd seam.SendCommand, sink message.Sink) (seam.Accepted, error)
	Cancel(ctx context.Context, targetOperationID seam.OpaqueID) (seam.CancelOutcome, error)
}

type ImageImportHandler func(context.Context, string, imageimport.Request) (imageimport.Reply, error)
