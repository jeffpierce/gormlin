package provideractivation

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/config"
)

// LookupProviders resolves accepted uncertainty before canonical receipt lookup.
// Reconciliation may publish an already prepared accepted candidate; it does not
// create another candidate, observe a source, or repeat a material mutation.
func (a *Authority) LookupProviders(ctx context.Context, input ProviderCommand) (config.ProviderCommandReceipt, bool, error) {
	if err := a.take(ctx); err != nil {
		return config.ProviderCommandReceipt{}, false, err
	}
	defer a.release()
	if a.pending != nil {
		if _, err := a.reconcileControl(ctx); err != nil {
			return config.ProviderCommandReceipt{}, false, err
		}
	}
	if a.pendingProvider != nil {
		if _, err := a.reconcileProvider(ctx); err != nil {
			return config.ProviderCommandReceipt{}, false, err
		}
	}
	command, err := copyProviderCommand(input)
	if err != nil {
		return config.ProviderCommandReceipt{}, false, err
	}
	return a.config.LookupProviderCommand(ctx, command.Config)
}
