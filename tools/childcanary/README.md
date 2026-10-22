# childcanary

`childcanary` is a developer-only four-phase witness for the conversation
child-admission and durable wake-admission boundaries. It opens an isolated ledger and normalized,
non-secret provider configuration, creates a parent through the real
conversation catalog, and admits two children through an opaque
`WorkProducer` bound to that parent’s durable creation receipt.

The original phases exercise same-command replay, changed-input conflict, stale
coordinates, missing actors, binding/config refusal, an abort-trigger rollback,
attachment staleness after detach, Main promotion, and a fresh producer/read
after restart. Its provider route is inert metadata only. No browser, GUI,
provider, runtime, credential file, or user profile is started or read.

The wake phases extend the same marked root after the child phases. They use
two distinct receipt-backed producers aimed at the same parent, retain ordered
pending wakes, publish one canonical `work.queued` frame per wake, exercise
exact and changed replay, inject pending/frame persistence faults with full
rollback, and reopen with a fresh attachment. Frame acknowledgement is checked
independently from pending wake state. The wake receipt and accepted command
remain durable even after detach/Main movement and process exit.

Run the phases as separate fresh processes, using a path that does not already
exist for `create`:

```text
go run ./tools/childcanary --root C:\path\to\new-childcanary --phase create
go run ./tools/childcanary --root C:\path\to\new-childcanary --phase reopen
go run ./tools/childcanary --root C:\path\to\new-childcanary --phase wake-create
go run ./tools/childcanary --root C:\path\to\new-childcanary --phase wake-reopen
```

The process emits one bounded JSON receipt on stdout and exits nonzero on any
unexpected acceptance, refusal code, rollback change, readback mismatch, or
close failure. Run these phases as separate fresh processes. On Windows, the
retained developer evidence runner must launch the built executable with
Node's `child_process.spawn` or `execFile`, `windowsHide:true`, `shell:false`,
and the isolated profile root; no shell wrapper is part of the witness.
The receipt proves durable ingress and journal delivery API behavior only; it
does not claim child runtime, provider execution, GUI reachability, or full M07
completion.
