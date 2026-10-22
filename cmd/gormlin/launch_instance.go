package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// Claim the target before opening its logs, ledger or Palace. Diagnostic-only
// boots deliberately have no window ownership. Profile adoption's read-only
// source inspection and atomic copy precede this target claim.
func claimWindowInstance(ctx context.Context, flags cliFlags, root string, log *slog.Logger) (*singleinstance.Holder, bool, error) {
	if flags.noWindow || flags.dumpTranscript {
		return nil, false, nil
	}
	payload := flags.activationURI
	if payload == "" {
		payload = singleinstance.FocusPayload
	}
	deadline := time.Now().Add(forwardDeadline)
	for {
		holder, err := singleinstance.Acquire(root, log)
		if err != nil {
			return nil, false, fmt.Errorf("claim profile instance: %w", err)
		}
		if holder.Role() != singleinstance.RoleSecondary {
			return holder, false, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			_ = holder.Close()
			return nil, false, errors.New("profile owner did not become ready before the launch handoff deadline")
		}
		err = singleinstance.Forward(root, payload, remaining, log)
		_ = holder.Close()
		if err == nil {
			return holder, true, nil
		}
		// An owner can be between its atomic claim and listener creation. Only
		// no-connection permits retry; a lost acknowledgement may have effects.
		if !errors.Is(err, singleinstance.ErrNoPrimary) || !time.Now().Before(deadline) {
			return nil, false, fmt.Errorf("forward launch to profile owner: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}
