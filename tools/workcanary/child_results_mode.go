package main

import "context"

func createChildResults(ctx context.Context, f flags, r receipt) (receipt, error) {
	f.serial = true
	return create(ctx, f, r)
}
