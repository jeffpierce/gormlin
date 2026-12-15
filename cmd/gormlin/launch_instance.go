package main

import (
	"context"
	"fmt"
	"log/slog"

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
	return claimRestartOrLaunch(ctx, root, log, flags.takeoverMode())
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
