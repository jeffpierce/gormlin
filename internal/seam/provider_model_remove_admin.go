package seam

import "context"

type ProviderModelAdmin interface {
	RemoveModelBinding(context.Context, ProviderModelRemove, SurfaceEndpoint) (ProviderModelRemoveReply, error)
}
