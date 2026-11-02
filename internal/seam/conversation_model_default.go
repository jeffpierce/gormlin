package seam

import "context"

// ModelDefaultSource says whether a principal model default is chosen.
type ModelDefaultSource string

const (
	ModelDefaultGlobal ModelDefaultSource = "global_default"
	ModelDefaultNone   ModelDefaultSource = "none"
)

type ConversationModelDefault struct {
	RouteModel *RouteModelIntent  `json:"route_model"`
	Revision   int64              `json:"revision"`
	Source     ModelDefaultSource `json:"source"`
}

type SetConversationModelDefaultCommand struct {
	CatalogActionOwner
	RouteModel RouteModelIntent `json:"route_model"`
}

type ConversationModelDefaultStore interface {
	ReadConversationModelDefault(context.Context, SurfaceEndpoint) (ConversationModelDefault, error)
	SetConversationModelDefault(context.Context, SetConversationModelDefaultCommand) (ConversationModelDefault, error)
}
