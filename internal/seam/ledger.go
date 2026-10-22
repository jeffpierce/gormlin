package seam

import "context"

// The operational-ledger port, split from ports.go only to keep every file
// under the 300-line house limit.

// Ledger is the one operational-ledger authority, implemented by
// internal/ledger. SQLite stays hidden behind this boundary: no raw database
// handle and no SQL crosses it (ADR-0002 section 6;
// operational-ledger-contract.v1.md sections 1 and 7).
type Ledger interface {
	// Identity returns the open receipt's coordinates, read back from the
	// effective connection rather than from desired configuration.
	Identity(ctx context.Context) (LedgerIdentity, error)
	// Begin opens a transaction for one named owner and one named invariant.
	// A mutating intent opens BEGIN IMMEDIATE
	// (operational-ledger-contract.v1.md section 4).
	Begin(ctx context.Context, intent TxIntent) (LedgerTx, error)
	// Close releases the ledger for process shutdown.
	Close(ctx context.Context) error
}

// LedgerTx is the transaction-scoped typed handle a repository receives. It is
// never a *sql.DB and never a driver connection.
//
// No transaction stays open across a provider call, a child process, a
// WebView2 round trip, or any other unbounded external action
// (operational-ledger-contract.v1.md section 6). Prepare outside, commit the
// smallest state transition.
//
// W1-JOIN AMENDMENT: Commit and Rollback originally took a context.Context.
// database/sql's own Tx.Commit/Tx.Rollback take none, so a context here was a
// false affordance no implementation could honor; the landed
// internal/ledger.WriteTx (tx.go) is the deciding implementation and the
// conversation call sites were reconciled to it. Cancellation belongs to the
// statements executed inside the transaction, which all take ctx.
type LedgerTx interface {
	Commit() error
	// Rollback is safe to call after Commit; the second terminal call
	// reports that the transaction is already done rather than acting twice.
	Rollback() error
}

// TxIntent names who opened a transaction and why, so its ownership and
// duration are explicit and observable
// (operational-ledger-contract.v1.md section 7).
type TxIntent struct {
	// Owner is the owning component, e.g. a ModuleName.
	Owner string
	// Invariant is the named invariant this transaction preserves.
	Invariant string
	// Mutating selects BEGIN IMMEDIATE; a reader transaction never mutates.
	Mutating bool
	// OperationID and TraceID correlate the transaction with the operation
	// that needed it.
	OperationID OpaqueID
	TraceID     OpaqueID
}

// LedgerIdentity is the in-file identity read back at open
// (operational-ledger-contract.v1.md section 3).
type LedgerIdentity struct {
	// LedgerIdentityID is the UUID minted once at creation.
	LedgerIdentityID string `json:"ledger_identity"`
	SchemaVersion    int    `json:"schema_version"`
	// ApplicationID is the readback of PRAGMA application_id.
	ApplicationID uint32 `json:"application_id"`
	// JournalMode is the readback of PRAGMA journal_mode; the contract
	// requires "wal" on every open.
	JournalMode   string `json:"journal_mode"`
	SQLiteVersion string `json:"sqlite_version"`
	Path          string `json:"path"`
}
