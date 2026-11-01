//go:build !darwin

package credentialsource

import (
	"context"
	"time"
)

func readAnthropicSignInStore(ctx context.Context, path string) ([]byte, signInStore, error) {
	started := time.Now()
	store := newFileSignInStore(path)
	data, err := store.Read(ctx)
	if err == nil {
		logAnthropicSignInRead(ctx, store.Name(), started, data)
	}
	return data, store, err
}
