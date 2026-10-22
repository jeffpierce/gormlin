// Package seam is the F01 contract-to-code seam: identity coordinates, the
// operation envelope, the first-message wire records, the typed error
// vocabulary, the ports every leaf implements or consumes, the registered
// debug module names, and the admission types. Every F01 leaf imports this
// package; nothing in this package imports a leaf.
//
// The package carries no business logic. The only behavior here is opaque-ID
// minting (identity.go) and pure data: struct shapes, enums, and the typed
// error defaults table. Validation, classification, routing, transport, and
// persistence belong to the leaves named in each port's documentation.
//
// Authority, in the order the F01 brief names it: CLAUDE.md; ADR-0001,
// ADR-0002, ADR-0003; and contracts/catalog/{wire-contract.v1.md,
// identity-coordinates.v1.md, operation-envelope.v1.md,
// provider-account-route-contract.v1.md,
// provider-credential-reference-ownership.v1.md,
// operational-ledger-contract.v1.md, browser-host-admission.v1.md}. JSON
// struct tags are the wire contract's field names verbatim; where a contract
// requires an object but does not freeze its field names, the declaration says
// so at its definition and marks the names as an F01 proposal rather than
// presenting them as frozen.
//
// Two contract contradictions were found while writing this package. Both are
// reported at their point of use rather than silently reconciled:
//
//   - wire-contract.v1.md:36 says the causal object "Includes causal_id,
//     parent_operation_id, command_id, config_revision, and created_at", while
//     operation-envelope.v1.md:9-33 places created_at and config_revision on
//     the envelope and omits them from the causal object. See envelope.go.
//   - wire-contract.v1.md:140-149 nests underlying_cause inside the typed
//     error; operation-envelope.v1.md:70-71 lists it as a sibling of the error
//     in the error event. The wire contract wins, per the F01 brief. See
//     errors.go and the ErrorEvent declaration in messages.go.
package seam
