// Package seam is the contract-to-code seam: identity coordinates, the
// operation envelope, the first-message wire records, the typed error
// vocabulary, the ports every leaf implements or consumes, the registered
// debug module names, and the admission types. Every leaf imports this
// package; nothing in this package imports a leaf.
//
// The package carries no business logic. The only behavior here is opaque-ID
// minting (identity.go) and pure data: struct shapes, enums, and the typed
// error defaults table. Validation, classification, routing, transport, and
// persistence belong to the leaves named in each port's documentation.
//
// The declarations here are the wire contract: JSON struct tags are the
// wire field names verbatim. Where an object's field names are not frozen,
// the declaration says so at its definition and marks them as a proposal.
//
// Two shapes were settled here where earlier contract drafts disagreed:
//
//   - the causal object carries causal_id, parent_operation_id and
//     command_id; created_at and config_revision sit on the envelope. See
//     envelope.go.
//   - underlying_cause nests inside the typed error rather than beside it in
//     the error event. See errors.go and the ErrorEvent declaration in
//     messages.go.
package seam
