# wiregen

Generates `frontend/src/bridge/generated/<surface>.gen.ts` from the named Go
wire types of each surface registered in `surfaces*.go`.

    go run ./tools/wiregen                 regenerate everything
    go run ./tools/wiregen -surface NAME   regenerate one surface file
    go run ./tools/wiregen -check          fail if a committed file is stale

Rules:

- Fails hard, naming type and field, on anything it cannot map: untyped
  `any`/`interface{}`, non-string map keys, channels, custom marshalers.
- Wire-level string types with constants become literal unions; list a type in
  a surface's `Open` to map it to plain `string` instead.
- Nil slices are normalized on the Go side by `OutboundWire`
  (`internal/bridge/wire_encode.go`); generated arrays are never `null`.
- Each named type is emitted exactly once. A type reached by two or more
  surfaces with identical declarations is written to `common.gen.ts`; every
  surface file that reaches it does `import type { ... } from './common.gen'`
  and `export type { ... }`, so consumers keep importing from the surface file.
  A type reached by one surface stays in that surface's file.
- Two different Go types with one name (for example `seam.Outcome` and
  `askuser.Outcome`): the most widely reached variant owns the name in
  `common.gen.ts`; a surface holding another variant keeps its own local
  declaration. The generator fails if that surface would also import a common
  type that mentions the name.
- Output is deterministic (sorted names, constants in source order).
  Regenerating with `-surface` never rewrites `common.gen.ts`; run the full
  generator after changing which surfaces reach a type.
