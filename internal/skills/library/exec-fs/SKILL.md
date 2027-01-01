---
name: exec-fs
description: "Use exec (foreground and background commands) and fs (read, write, edit, list, search, delete, move) correctly: optional file hash checks, sandbox and egress refusals, background job receipts, and their typed errors. Load before shell or file work."
---
# exec and fs

## fs: one `action` per call
`read`, `write`, `edit`, `list`, `search`, `delete`, `move`. Relative paths resolve against the workspace root.
- `read` returns line ranges (`offset` default 0, `limit` default 2000) and the whole-file SHA-256 `hash`. Text up to 10 MiB, and PDF text (`pages`, e.g. `2-5`); scanned PDFs with no text layer are refused. PNG, JPEG, GIF and WebP images up to 5 MB come back as an image you can look at (with path, media_type, size and hash). Other binaries fail `ERR-TOOL-BINARY`, which says how to convert them.
- To read an attached original, use `read` with the supplied `attachment:<digest>` path. Only files attached to this conversation and available in this turn are readable. Here `offset` and `limit` count bytes, not lines (default 32768, maximum 65536). Decode each page's `data` from base64; use `next_offset` until `end` is true.
- `edit` takes `path` and `edits[]` of `search` / optional `replace`. Each search must match exactly once. A missing or repeated match names its edit number and writes nothing. Supply `hash` to require the same contents as a prior read or write. A successful edit returns the new hash.
- `write` replaces or creates; `overwrite:false` creates only; `append:true` appends. `hash` guards replacement. A stale hash fails `ERR-TOOL-HASH-MISMATCH`: re-read, never guess.
- `list` needs `pattern` (glob), sorted newest first, no cursor. `search` needs a case-sensitive regex `pattern`. Both take an optional `path` for the root (default: workspace). Example: `{"action":"list","path":"src","pattern":"*"}`. Both report examined / complete / omitted counts; read them before saying "none found".
- `delete` of a directory needs `recursive:true`. `move` has `copy` and `overwrite` flags, both default false.
- Errors: `ERR-TOOL-UNKNOWN` bad arguments, `ERR-TOOL-PATH` bad or out-of-bounds path, `ERR-TOOL-DENIED` refused by policy.

## exec
`command` is script text run by the default runtime (Windows: pwsh; macOS/Linux: POSIX sh). Do not wrap it in another `pwsh -Command`. To run an executable directly put it in `command` and a nonempty `args` array; `runtime` is then ignored. Set `workdir` when needed.
- Foreground commands have no time limit by default. Set `timeout_seconds` for a deadline (`ERR-TOOL-TIMEOUT`). Host cancellation can end them sooner (`ERR-TOOL-CANCELLED`).
- `background:true` admits a retained job with no deadline. Gormlin logs any nonzero `timeout_seconds` as ignored. The receipt confirms admission. When the job ends, its result is delivered to this conversation as a job result, the same way as a foreground command moved to the background. Use `jobs` `status` and `output` with both `job_id` and `job_attempt_id` to see the current state and result. `cancel` needs only `job_id` and succeeds again if repeated. Check its `disposition` for an already stopping or ended job and check status afterwards. A finished command's job and output are deleted about a day after it ended (Admin > Storage); its result is already in your conversation, so read it there after that.
- Tiers: plan allows reads only; project allows exec only with cwd inside the workspace and writes only inside it; full allows everything. Denials are `ERR-TOOL-TIER-DENIED` with the reason.
- Sandbox: agents run under the OS sandbox or a container. An agent whose egress mode is not `default` (`deny_private` or `allowlist`) cannot run commands under the OS sandbox; exec refuses and does not run the command, naming the fix (egress to default or sandbox to container in Admin). Do not retry; tell the operator.
- `ERR-TOOL-RUNTIME-UNRESOLVED`: the requested runtime is not available on this host; pick another or use `args`.
- Output may be redacted for secrets; do not try to defeat that.
