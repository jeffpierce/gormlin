// Package conversation is the conversation authority and the durable message
// store: it owns conversation_id, the immutable conversation_head_id, and the
// conversation generation, and it persists transcripts and receipts through
// the ledger's typed transaction handles. Its contract is
// identity-coordinates.v1.md:47-57: a completed provider turn is not a new
// head until the canonical result commits; a commit mints a new head and
// increments the generation atomically with the result receipt; a stale head
// is ERR-GENERATION-STALE, never an implicit merge, overwrite, or replay; and
// a provider session may resume a provider operation without ever changing
// Gormlin conversation identity. Receipts are immutable once written, and a
// commit that loses the generation race still records its receipt without
// advancing the local head (operation-envelope.v1.md:59).
//
// Debug module name: seam.ModuleConversation. Implements seam.MessageStore —
// including the compare-and-swap contract documented on CommitCompleted — over
// seam.Ledger and seam.LedgerTx.
package conversation
