# Trusted native work witness

Developer-only caller of the production conversation, config, providerhost, usage and message authorities. This is not a GUI spawn surface or the complete child runtime. It imports the existing default catalog configuration and qualifies its existing credential sources; all workload dispatches select the exact Codex native-agent binding. No Anthropic workload is sent.

Build to an explicit external output path with `go build -o <path> ./tools/workcanary`. Run `--phase create --root <new-isolated-directory> --codex-executable <absolute-existing-binary> --codex-home <explicit-existing-source-home>`. Create refuses an existing root. It runs two overlapping children, requests cancellation after a real native turn ID is durable, and runs one wake. The first child and wake must complete; a cancellation/completion race is reported honestly. A forced invocation-insert failure must fully roll back before the positive path runs.

For a serial dispatch/cancellation/reopen subset, add `--serial` to create. This waits for each child before sending the next, reports `serial: true`, and does not establish concurrent sibling liveness or scheduling. Native failures are refused as cancellation proof even if the cancellation API reports an already-terminal race.

For the production queued-cancellation witness, use `--cancel-queued` instead of `--serial`. The first child must show an actual native turn before the second is admitted; the canary waits for the production managed-home scheduler's bounded `home_wait`/`queued` receipt for the exact second operation and home, then cancels that queued operation. It requires the first sibling to remain nonterminal, the queued operation to finish cancelled with zero provider attempts and one usage intent settled as qualified no-effect (no effect timestamp), and the first child and wake to complete. This mode records witness semantics; it does not turn a build into live proof by itself.

Then run the same binary with `--phase reopen --root <same-directory>`. Reopen instantiates no provider runtime or credential authority and must return the same operations with unchanged dispatch/native-attempt/usage/frame/invocation counts and no synthetic sink lifecycle. Changed replay is refused. The marker and saved state stay in the isolated profile; stdout is a bounded correlation receipt. Logs omit credential material and arbitrary prompt/response bodies.

Exact process IDs, artifact hash and source commit belong in the external execution receipt. A successful build alone is not a live witness. Parent child-result publication, automatic wake draining, abrupt paid restart recovery, GUI spawning, M07 and B01 remain separate work.

## Durable admission decision witness

Build the same explicit binary and run --phase create --decision-witness --root <new-isolated-directory> --codex-executable <absolute-existing-binary> --codex-home <explicit-existing-source-home>. This mode creates a qualified child origin, uses the production runtime with an intentionally stale revision to obtain an actual pre-admission route/config refusal, and records the immutable work admission decision before the refusal sink fails. It then reads the saved decision, replays the exact command without runtime or sink effects, rejects a changed replay, and mints a new command/permit after restoring the live revision path for a real native completion. The positive command is deliberately new; the refused command is never reused for admission.

Run the same binary with --phase reopen --decision-witness --root <same-directory>. Reopen uses the production Store/config/message composition without provider resources, reads the immutable decision, proves exact replay and changed-command conflict, and compares durable decision/invocation/provider/usage/frame counts. The receipt preserves decision ID, decision receipt ID, refused command/digest, bounded refusal code/cause, sink-failure retention, positive command/operation/receipt IDs, and before/after counts.

This mode is a caller witness only. It does not replace the required full host composition, parent publication, child-result observation, recovery, M07, or B01 evidence.


## Child-result witness

The --child-results --phase=create mode forces the bounded serial native scenario, captures the completed child, cancelled child, and retained admission refusal through the production Store, then exercises stale-parent refusal, injected final-delivery rollback, publication replay, and one actual parent wake. The --child-results --phase=reopen mode reopens the saved ledger without provider resources and verifies the same result/publication identities and durable counts. The mode requires the real Codex executable and source home on create; it does not claim the full five-outcome matrix.

## Managed retained-attempt recovery witness

The `--child-recovery --phase=create` mode admits one child whose input is exactly `RECOVERED_CHILD_C6_4B`, installs an isolated SQLite assistant-message trigger, and sends it through the real Codex managed provider. The trigger forces the real completed commit to roll back, while MessageAuthority retains the original `ERR-COMMIT-CONFLICT` result. The caller then uses `InspectRecovery`, `PreviewRecovery`, and `AdoptRecovery` with the production managed recovery resolver, captures both the original failed provider result and the distinct recovered completion, and publishes the recovered result to the unchanged parent. Publication leaves one canonical wake pending; no parent provider turn is sent.

The `--child-recovery --phase=reopen` mode opens the marked ledger without provider resources. It reads both immutable captures, confirms the original invocation still exposes its failed result while dispatch state is `recovered_completed`, replays the saved adoption and publication, and checks the exact wake/frame identities, unchanged parent, pending wake, and durable counts. Create requires literal absolute `--codex-executable` and `--codex-home` on create. The witness is bounded to one native child turn; stop/orphan recovery and parent wake draining remain separate work.
