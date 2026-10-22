// Package config is the single configuration authority: launch flags seed it,
// and Admin, AI, and watched-file edits change the same authority without a
// restart. Its contract is CLAUDE.md's configuration rule — startup flags seed
// but are never silently re-applied after a later explicit edit, only CLI
// values appear in help and output, and secrets never do — and
// operation-envelope.v1.md:14, which makes the exact revision read for route
// selection a required envelope field. Every change advances a revision that
// the running process reports back, so an operation can name the revision it
// actually ran under rather than the one on disk.
//
// Debug module name: seam.ModuleConfig. This package implements no seam
// interface; it produces the seam.ConfigRevision that every envelope carries
// and owns the live selection that internal/diag filters on.
package config
