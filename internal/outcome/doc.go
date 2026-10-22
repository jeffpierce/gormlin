// Package outcome is OWN-OUTCOME-CLASSIFIER-001, MessageOutcomeClassifier: the
// single owner of retry, fallback, resumption, and presentation classification
// across every provider (wire-contract.v1.md:21 and :173,
// operation-envelope.v1.md:75-77). It turns raw transport and provider
// evidence into one typed seam.TypedError, using the contract defaults in
// seam.AllCodeDefaults and resolving the rows the contract leaves open — the
// unassigned phases, and ERR-PROVIDER-REJECTED's "depends on cause; preserve
// status" — from the actual cause rather than from a guess. A provider adapter
// may attach evidence that changes a classification only through this package,
// and an unknown cause stays unknown rather than becoming a retryable default.
//
// Debug module name: none of its own; it logs under the module that owns the
// operation. Implements seam.OutcomeClassifier.
package outcome
