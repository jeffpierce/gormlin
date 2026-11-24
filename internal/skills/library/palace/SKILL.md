---
name: palace
description: "Use the palace memory tool: bootstrap a session, recall by query, read and save memories with command ids and revision guards, archive instead of deleting, and what its empty or degraded results mean. Load before reading or writing Palace memory."
---
# palace

Call shape: `{"area": "<area>", "request": {"action": "...", ...}}`. One action per call. Areas: memory, graph, semantic, index, crosslink, recall, maintenance, similarity, backup, citations, bootstrap.

## Orient
`area: bootstrap`, `action: bootstrap` returns the latest handoff content plus stubs of recent session and project entries from the workspace's routed databases. It writes nothing and has no search. A role whose database cannot be read is reported as omitted with `complete=false`: that is not "first session" or "nothing waiting". Limits (`session_limit` etc.) are 0..25; more than 25 refuses. An unknown profile or role key is refused, not guessed.

## Find
`area: recall`, `action: single` (one database; an omitted database means your personal one) or `many` (only databases you name, at most 16), with `query`. Results are summaries, not bodies; fetch the body with memory `get`.
- Empty results with a `gate_reason_code` is a successful no-answer: `rejected_all_arms_weak` or `rejected_ambiguous`. Rephrase or narrow the query.
- A `degradation` block means an arm could not run; absence is not proven.
- Scores are per-call rank artifacts, not calibrated.
- `archive` is `active` (default), `archived` or `all`.

## Read and write
`area: memory`, actions `query`, `get`, `save`, `delete`, `databases`. Name `database` explicitly outside a standing-agent call; `databases` lists what exists.
- `get` by `memory_id` returns a byte range (`offset_bytes`, `max_bytes` up to 65536); keep fetching from the next offset until `complete`.
- `save` with no `memory_id` creates; with `memory_id` and new fields inside `memory` it edits (omitted subject and type stay). `memory` fields: memory_type, subject, content, keywords, tags, foundational, archived. Query first to see which memory_type labels the database already uses and match them. Write a findable subject and content that stands alone.
- `command_id` makes a save safely repeatable; `expected_updated_at` refuses overwriting a newer edit.
- Prefer `archived:true` over `delete`. Embedding is queued after save, so recall may not find a just-saved entry yet.

## Cross-database links
In `area: crosslink`, `link` and `unlink` take `source_db`, `source_id`, `target_db`, `target_id`, and `relation_type`. The host derives the class. Unregistered labels are annotations with no effect on authority or exclusion. Inactive registered labels are refused. Link also takes `strength` and optional `bidirectional`. Supply a stable `command_id` if you may need to retry.

## Typed errors
`ERR-ROUTE-UNAVAILABLE` (Palace cannot be reached; this is not "empty"), `ERR-GENERATION-STALE` (the memory changed; re-read before editing), `ERR-CANCELLED`, `ERR-PROTOCOL-UNQUALIFIED` (unknown action or oversize result; reduce the range). Never conclude absence from an error.
