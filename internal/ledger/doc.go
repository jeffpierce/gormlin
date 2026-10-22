// Package ledger is the one operational-ledger authority: a single SQLite
// database in WAL mode, opened and owned by the host for the process
// lifetime, with foreign_keys ON established by readback on every connection
// that can mutate. Its contract is operational-ledger-contract.v1.md — the
// ledger/gormlin-ledger.db physical identity with application_id 0x47524D4C,
// a minted ledger_identity, and ledger_migrations as the authoritative schema
// version; BEGIN IMMEDIATE for every mutating transaction; a bounded busy
// policy paired with context cancellation that releases connections and locks;
// and no transaction held open across a provider call, a child process, or any
// other unbounded external action. SQLite stays behind this boundary: no raw
// database handle and no SQL crosses it, and this package creates no
// future-domain schema, since each domain campaign owns its own tables.
//
// Debug module name: seam.ModuleLedger. Implements seam.Ledger and
// seam.LedgerTx, and produces the seam.LedgerIdentity that
// seam.DiagnosticSnapshot reports.
package ledger
