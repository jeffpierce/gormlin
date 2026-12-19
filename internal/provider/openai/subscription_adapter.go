package openai

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func NewSubscriptionAdapter(binding seam.BindingCoordinate, base string, client *http.Client, definitions func() []seam.ToolDefinition, log *slog.Logger) (*Adapter, error) {
	if binding.RouteTypeID != SubscriptionRouteType {
		return nil, errors.New("openai: subscription adapter requires RT-OPENAI-SUBSCRIPTION-RESPONSES")
	}
	apiBinding := binding
	apiBinding.RouteTypeID = RouteType
	a, err := NewAdapter(apiBinding, base, client, definitions, log)
	if err != nil {
		return nil, err
	}
	a.binding = binding
	return a, nil
}
