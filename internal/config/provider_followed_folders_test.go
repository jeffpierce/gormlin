package config_test

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A provider change is prepared, then an agent deletes a link that a rule goes
// through and that was pointed elsewhere, then the change is published. The
// folder stored in between stays closed, also after a restart, and what a
// joined settings change did to the rules stands.
func TestProviderPublicationKeepsFoldersFollowedSincePreparation(t *testing.T) {
	const followed, dropped, allowed, added = "fs.read", "fs.write", "fs.edit", "fs.search"
	size := 42
	for _, tc := range []struct {
		name  string
		patch func(rule func(string, seam.PermissionLevel) seam.PermissionRule) *seam.ConfigPatch
		rules bool // the patch changes the rules
	}{
		{name: "provider only"},
		{name: "joined with another setting", patch: func(func(string, seam.PermissionLevel) seam.PermissionRule) *seam.ConfigPatch {
			return &seam.ConfigPatch{General: &seam.GeneralPatch{ComposerHistoryEntries: &size}}
		}},
		{name: "joined with changed rules", rules: true, patch: func(rule func(string, seam.PermissionLevel) seam.PermissionRule) *seam.ConfigPatch {
			return &seam.ConfigPatch{Security: &seam.SecurityConfig{Permissions: []seam.PermissionRule{
				rule(followed, seam.PermissionAsk), rule(allowed, seam.PermissionAlwaysAllow), rule(added, seam.PermissionDeny)}}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			ctx, log, root := context.Background(), slog.New(slog.DiscardHandler), t.TempDir()
			// Only the junction should change the spelling, not an 8.3 TEMP parent.
			base, err := filepath.EvalSymlinks(t.TempDir())
			must(err)
			first, second, link := filepath.Join(base, "first"), filepath.Join(base, "second"), filepath.Join(base, "link")
			must(os.Mkdir(first, 0o700))
			must(os.Mkdir(second, 0o700))
			realFirst, err := pathid.ResolveLenient(first)
			must(err)
			realSecond, err := pathid.ResolveLenient(second)
			must(err)
			point := func(target string) {
				t.Helper()
				if runtime.GOOS == "windows" {
					must(exec.Command("cmd", "/c", "mklink", "/J", link, target).Run())
					return
				}
				must(os.Symlink(target, link))
			}
			rule := func(subject string, level seam.PermissionLevel) seam.PermissionRule {
				return seam.PermissionRule{Subject: subject, Agent: "*", Scope: "path:" + link, Level: level}
			}
			start := func() (*config.Authority, func()) {
				t.Helper()
				h, err := homes.Open(root, log)
				must(err)
				seed := config.Defaults().WithDataRoot(root)
				seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
				a, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{FreshEmptyProviders: true}, log)
				must(err)
				return a, func() { a.Close(); must(h.Close()) }
			}
			check := func(when string, a *config.Authority) {
				t.Helper()
				want := map[string][]string{followed: {realFirst, realSecond}, dropped: {realFirst, realSecond}, allowed: {realFirst, realSecond}}
				if tc.rules {
					// The added rule was saved for the folder its link led to when
					// the change was prepared.
					want = map[string][]string{followed: {realFirst, realSecond}, allowed: {realFirst}, added: {realSecond}}
				}
				security, _ := a.Security()
				if len(security.Permissions) != len(want) {
					t.Errorf("%s: rules %+v", when, security.Permissions)
				}
				for _, got := range security.Permissions {
					if !slices.Equal(got.StoredPaths(), want[got.Subject]) {
						t.Errorf("%s: %s holds for %q, want %q", when, got.Subject, got.StoredPaths(), want[got.Subject])
					}
					level := seam.PermissionDeny
					if tc.rules && got.Subject == followed {
						level = seam.PermissionAsk
					} else if tc.rules && got.Subject == allowed {
						level = seam.PermissionAlwaysAllow
					}
					if got.Level != level {
						t.Errorf("%s: %s is %s, want %s", when, got.Subject, got.Level, level)
					}
				}
			}

			a, shut := start()
			point(first)
			receipt, err := a.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin", Patch: seam.ConfigPatch{
				Security: &seam.SecurityConfig{Permissions: []seam.PermissionRule{
					rule(followed, seam.PermissionDeny), rule(dropped, seam.PermissionDeny), rule(allowed, seam.PermissionDeny)}}}})
			must(err)
			if receipt.Outcome != "applied" {
				t.Fatalf("%+v", receipt)
			}
			must(os.Remove(link))
			point(second)

			current := a.Current()
			state := current.Config.Providers.DeepCopy()
			var change *config.PreparedProviderChange
			if tc.patch == nil {
				change, err = a.PrepareProviderChange(ctx, current.Revision, state, nil)
			} else {
				control, controlErr := a.PrepareCurrentControlChange(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin", Patch: *tc.patch(rule)})
				must(controlErr)
				change, err = a.PrepareProviderChangeFromControl(ctx, control.BaseRevision(), state, nil, control)
			}
			must(err)
			prepared, err := a.PrepareProviderCommand(ctx, config.ProviderCommand{CommandID: seam.NewOpaqueID(), ExpectedRevision: current.Revision,
				Source: "admin", Desired: state.Desired}, change)
			must(err)

			must(a.FollowRuleLinks([]string{link}))
			must(os.Remove(link))
			if got := a.Current().Revision; got != current.Revision {
				t.Fatalf("following a link moved the revision from %d to %d", current.Revision, got)
			}
			_, err = a.ApplyPreparedProviderCommand(ctx, prepared, config.ProviderCommandHandoff{AttemptID: seam.NewOpaqueID(), Category: "provider_replacement"})
			must(err)
			check("published", a)
			_, _, committed, err := a.ObservePreparedProviderCommand(ctx, prepared)
			must(err)
			if !committed {
				t.Error("the saved publication was not recognised")
			}
			check("observed", a)
			shut()

			a, shut = start()
			defer shut()
			check("reloaded", a)
		})
	}
}
