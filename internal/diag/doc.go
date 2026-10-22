// Package diag owns Gormlin's diagnostic surface: the log/slog handler that
// filters records by registered module name and the live `--debug` selection,
// plus the bounded recent WARN/ERROR ring used by host diagnostics. Its contract is
// CLAUDE.md's troubleshooting rule — needing to read source to diagnose an
// ordinary issue is a smell — plus browser-host-admission.v1.md rule A3, which
// requires a diagnostic to be answerable from host-owned state while an
// executor is wedged, and CLAUDE.md's rule that warnings, errors, and durable
// receipts stay available with no debug selection at all. It builds the
// filtering slog.Handler every other leaf logs through, using
// seam.LogKeyModule, seam.LogKeyOperationID, and seam.LogKeyTraceID. diaghost
// projects live host-owned values through named seam sections.
//
// Debug module name: seam.ModuleDiag. This package implements no seam
// interface; it provides a slog.Handler and the ring shared with diaghost.
package diag
