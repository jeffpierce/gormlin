package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// Every write-capable boot claims the root before logs, homes or Palace.
// Only the genuinely read-only transcript dump is exempt. Adoption retains
// its pre-copy claim, and headless writers never promise window activation.
func claimWindowInstance(ctx context.Context, flags cliFlags, root string, log *slog.Logger) (*singleinstance.Holder, bool, error) {
	if flags.dumpTranscript {
		return nil, false, nil
	}
	if flags.noWindow {
		holder, err := singleinstance.AcquireWriter(root, log)
		if err != nil {
			return nil, false, fmt.Errorf("claim headless writer: %w", err)
		}
		if !holder.Primary() {
			_ = holder.Close()
			return nil, false, fmt.Errorf("headless writer refused: data root already owned or ownership unsupported (root_key %s, role %s); stop the other writer first", holder.Names().Key, holder.Role())
		}
		return holder, false, nil
	}
	if flags.restartRunning {
		return claimRestartInstance(ctx, root, log)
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
		if holder.Primary() {
			return holder, false, nil
		}
		if holder.Role() == singleinstance.RoleUnsupported {
			_ = holder.Close()
			return nil, false, errors.New("write-capable boot requires supported data-root ownership")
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

// An adoption claim survives directory publication. Transfer it to normal boot
// only for the same captured root; a bootstrap redirect claims its own root.
func claimPreparedInstance(ctx context.Context, flags cliFlags, profile bootProfile, root string, log *slog.Logger) (*singleinstance.Holder, bool, error) {
	if profile.instance != nil {
		if !flags.dumpTranscript && profile.instance.OwnsRoot(root) {
			return profile.instance, false, nil
		}
		if err := profile.instance.Close(); err != nil {
			return nil, false, fmt.Errorf("release profile adoption claim: %w", err)
		}
	}
	return claimWindowInstance(ctx, flags, root, log)
}
