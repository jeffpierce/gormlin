package main

// claude_code_setup.go -- the composition of contracts/catalog/claude-code-setup.v1.md
// (internal/claudecode) onto the two bridge callbacks
// (internal/bridge/route_claude_code.go, route_claude_code_signin.go).
//
// This is the host side of Jeff's 12:49 ruling of 2026-09-21: the Claude
// subscription route is the Claude Code sign-in file, so when nobody is signed in
// the app offers to install the CLI through npm with explicit consent, then lets
// the operator launch sign-in directly from the provider question.
//
// Composition only. It resolves no path itself: every path comes from the fixed
// per-OS search internal/providerhost/credential_discovery_executables.go owns,
// which is the same search gormlin.credential-discovery.v1 publishes, so a consent
// receipt, and a discovery row can never name different programs.

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/claudecode"
	toolsexec "github.com/jeffpierce/gormlin/internal/tools/exec"
)

// claudeCodeEnvWhitelist is what the install process may see beyond the exec
// family's secure base set (internal/tools/exec/env.go). These are NAMES only: a
// global npm install has to be able to find its prefix and to reach the registry
// through an operator's proxy, and a stripped environment would fail both without
// ever saying why.
//
// Deliberately absent: every credential-bearing name. NPM_TOKEN, NODE_AUTH_TOKEN
// and the registry _authToken family are not here, and no value of any variable is
// read, measured, or logged by this composition.
var claudeCodeEnvWhitelist = []string{
	"NPM_CONFIG_PREFIX",
	"NPM_CONFIG_REGISTRY",
	"NPM_CONFIG_CACHE",
	"NODE_PATH",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
}

// composeClaudeCodeSetup builds the setup host for this window's principal.
//
// The exec tool is constructed with an EMPTY runtime table on purpose. Both
// commands invoke a resolved absolute executable with an explicit argv, and
// exec.Prepare bypasses runtime lookup entirely when Args is non-empty
// (internal/tools/exec/prepare.go), so there is no runtime to resolve and no shell
// in the path between this host and npm. A shell would also mean a re-parsed
// command line, which is the thing the consent screen's exactness depends on.
func (w *windowStartup) composeClaudeCodeSetup() *claudecode.Setup {
	runner := toolsexec.New(toolsexec.Table{}, claudeCodeEnvWhitelist)
	return claudecode.New(runner, w.surface.Endpoint.PrincipalID, w.log)
}

// claudeCodeInstallHandler adapts Setup.Install to the bridge callback. The
// progress word crosses as a plain string because the bridge owns the page channel
// and this package owns nothing about the wire.
func claudeCodeInstallHandler(setup *claudecode.Setup) bridge.ClaudeCodeInstallHandler {
	if setup == nil {
		return nil
	}
	return func(ctx context.Context, commandID string, progress func(string)) (bridge.ClaudeCodeInstallOutcome, error) {
		outcome, err := setup.Install(ctx, commandID, func(state claudecode.State) {
			if progress != nil {
				progress(string(state))
			}
		})
		return bridge.ClaudeCodeInstallOutcome{ExitCode: outcome.ExitCode, NpmPath: outcome.NpmPath,
			ClaudePath: outcome.ClaudePath, ClaudeFound: outcome.ClaudeFound,
			DurationMS: outcome.DurationMS}, err
	}
}

// claudeCodeSignInHandler adapts the explicit direct launch.
func claudeCodeSignInHandler(setup *claudecode.Setup) bridge.ClaudeCodeSignInHandler {
	if setup == nil {
		return nil
	}
	return func(ctx context.Context, commandID string) (bridge.ClaudeCodeSignInPlan, error) {
		outcome, err := setup.SignIn(ctx, commandID)
		return claudeCodeSignInPlan(outcome.Plan), err
	}
}

func claudeCodeSignInPlan(plan claudecode.SignInPlan) bridge.ClaudeCodeSignInPlan {
	return bridge.ClaudeCodeSignInPlan{CommandLine: plan.CommandLine,
		ResolvedFrom: plan.ResolvedFrom, ClaudePath: plan.ClaudePath}
}
