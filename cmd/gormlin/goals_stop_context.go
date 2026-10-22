package main

import "context"

func goalStopEffectsContextFactory(hostLifetime context.Context) func(context.Context) (context.Context, func()) {
	return func(source context.Context) (context.Context, func()) {
		if source == nil {
			source = context.Background()
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(source))
		if hostLifetime == nil {
			return ctx, cancel
		}
		stop := context.AfterFunc(hostLifetime, cancel)
		return ctx, func() {
			stop()
			cancel()
		}
	}
}
