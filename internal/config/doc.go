// Package config is the single configuration authority: launch flags seed it,
// and Admin, AI, and watched-file edits change the same authority without a
// restart. Its contract is that startup flags seed
// but are never silently re-applied after a later explicit edit, only CLI
// values appear in help and output, and secrets never do — and that the
// exact revision read for route selection is a required envelope field. Every change advances a revision that
// the running process reports back, so an operation can name the revision it
// actually ran under rather than the one on disk.
//
// Debug module name: seam.ModuleConfig. This package implements no seam
// interface; it produces the seam.ConfigRevision that every envelope carries
// and owns the live selection that internal/diag filters on.
package config
