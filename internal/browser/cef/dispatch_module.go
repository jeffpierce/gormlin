package cef

import "context"

type dispatchModuleKey struct{}

// withDispatchModule declares the debug module a dispatch's queued/started/settled
// lines log under. The caller states it; nothing infers it from the message.
func withDispatchModule(ctx context.Context, module string) context.Context {
	if module == "" {
		return ctx
	}
	return context.WithValue(ctx, dispatchModuleKey{}, module)
}

func dispatchModule(ctx context.Context) string {
	if ctx != nil {
		if module, _ := ctx.Value(dispatchModuleKey{}).(string); module != "" {
			return module
		}
	}
	return moduleBrowser
}
