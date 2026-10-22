package seam

import "context"

type ConversationModelDefault struct {
	PrincipalID OpaqueID          `json:"principal_id"`
	RouteModel  *RouteModelIntent `json:"route_model"`
	Revision    int64             `json:"revision"`
	Source      string            `json:"source"`
}

type SetConversationModelDefaultCommand struct {
	CatalogActionOwner
	RouteModel RouteModelIntent `json:"route_model"`
}

type ConversationModelDefaultStore interface {
	ReadConversationModelDefault(context.Context, SurfaceEndpoint) (ConversationModelDefault, error)
	SetConversationModelDefault(context.Context, SetConversationModelDefaultCommand) (ConversationModelDefault, error)
}
