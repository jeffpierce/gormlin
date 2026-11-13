// Package claudecode is the host side of
// contracts/catalog/claude-code-setup.v1.md: the two commands the project lead's 12:49 ruling
// of 2026-09-21 requires for the Claude subscription route.
//
// The ruling, verbatim: "I vetoed using `claude setup-token` to generate a
// subscription key unless we also include the proper way to refresh the key,
// since the refresh token lasts 24 hours a time. If we are not doing/building
// that, Gormlin should ask permission to install Claude Code via npm, have the
// user log into it, then use the user's ~/.claude/credentials.json file for the
// token credentials."
//
// So this package does exactly two things: installation requires explicit
// consent to its fixed command, while sign-in starts directly from the operator's
// explicit action and uses host-resolved executable/argv:
//
//  1. Install: run `npm install -g @anthropic-ai/claude-code` through the
//     existing exec tool machinery, with a bounded timeout, and write a receipt
//     carrying the exit code and the resolved claude path.
//  2. Sign in: launch the Claude Code sign-in in a visible terminal window the
//     user completes themselves.
//
// What it never does. It never reads, decodes, copies, holds, or logs the
// credential file the CLI writes: the subscription route reads that file at use
// and never holds it (internal/credentialsource/anthropic.go), and the CLI is
// what keeps it fresh. It never scrapes the sign-in flow. It never asks anyone
// for a path, a version, or any other fact about their machine: every path here
// comes from the host's own fixed search
// (internal/providerhost/credential_discovery_executables.go), which is the same
// search gormlin.credential-discovery.v1 publishes, so a consent screen, a
// receipt, and a discovery row can never name different programs.
//
// How a page learns the outcome. Through gormlin.credential-discovery.v1: the
// claude-executable row after an install, and the claude-signin-file row after a
// sign-in. Neither command asserts a state it did not observe — a sign-in receipt
// says the process was launched and nothing more.
package claudecode
