# routing: route pools and the rules chooser

A pool is a named, ordered list of exact members. Each member is one account,
route and model (the same fields a model chip choice carries), an effort, and an
optional tier. A pool is a choice value: it can be selected anywhere a model is
selected (composer model chip, a standing agent's `model: pool:<name>`, the
global default). The precedence of those places is unchanged; a pool is not a tier.

Pools live in the `route_pools` section of `settings.json` and are edited in
Admin (Route pools). Saving checks the pool and refuses it with the exact cause.

## Auto (no pool needed)

The Chat model menu always offers **Auto**. Auto is a pool the host builds per
message, fed to the same chooser, admission and receipts.

- **One account route.** The choice is `pool_id: "auto"` plus the account,
  route, route type, credential reference, payer and mode of the model that was
  selected when Auto was picked (no model). Every member copies that route and
  sets only the model, so Auto never switches account, payer or mode.
- **Members.** From the route's current model list (the one the picker shows),
  each chat model is looked up in `contracts/catalog/model-tiers.v1.json`, the
  declared tier table (exact IDs, vendor basis per row). For each tier the first
  table row the route lists is the member; order is standard, quick, deep, so
  `+no_tier_member` lands on standard. Effort is `auto`; there is no fallback.
- **Left out.** A listed chat model with no table row, or one Gormlin marked
  unavailable on the route, is not a member: one INFO receipt per model and
  route (`routing: auto leaves out model`, `reason`). Names are never read for a
  tier.
- **Cannot route.** No account chosen, the route disabled or changed, its model
  list not read yet, or no tiered model: the menu row is shown disabled with the
  exact reason, and a send is refused with the same cause (`auto_*`).
- **Persistence.** Auto is saved like any model chip choice (conversation choice
  or global default) and survives restart. A DAG task cannot name Auto
  (`task_pool_auto_chat_only`).
- The menu reads Auto with the `auto` query of `gormlin.routing.pools.v1`
  (`route_model` is the Auto choice; the reply's `auto` is the members or the
  reason).

## When the chooser runs

Once per accepted user message, in `internal/message`, just before the route is
qualified. It makes no model call and reads only counts and flags (never text).
The chosen member then goes through the normal admission, so payer, credential
and route exactness are unchanged. The member is frozen for the whole turn,
including tool-loop redispatch; a pool never switches models mid-turn.

## Signals

| Signal | Source |
|---|---|
| message length | characters in the message's text blocks |
| attachments | image count; document, audio, resource and link count |
| continuation | the turn is host-driven (child result, job result, wake), not typed by the operator |
| hint | message starts with the whole word `/deep` or `/quick` (the text is sent unchanged) |
| order | the member's position in the pool, the tie-break |

## Rules (first match wins) -> wanted tier

1. `hint_deep`: message starts with `/deep` -> deep
2. `hint_quick`: message starts with `/quick` -> quick
3. `long_or_documents`: 4000 or more characters, or any document/audio/resource attachment -> deep
4. `continuation`: host-driven turn -> quick
5. `short_plain`: 160 characters or fewer and no image -> quick
6. `default`: everything else -> standard

Member selection for the wanted tier: among the members whose tier matches (an
untagged member is standard), the first in pool order. If the message has
images, members whose route is observed not to accept images are skipped first
(`+image_filter`); if every member reports no image input the order stands
(`+no_image_member`). If no member has the wanted tier, the first member is used
(`+no_tier_member`). Unknown image support counts as "may accept".

## Effort

A member's effort is empty (the usual sources: chat, agent, Admin), a fixed
level, or `auto`. Fixed levels use source `pool`; `auto` maps the wanted tier to
`low` (quick), `medium` (standard) or `high` (deep) with source `auto`. Either
sits below an explicit chat effort and above the agent and Admin efforts, and is
clamped to the levels the chosen model advertises (`ResolveConcreteEffort`).

## When the chosen member cannot run

Default: the turn fails right there with a typed error naming the pool, the
member (position, model, account) and the reason: an admission failure
(signed out, credential or route unavailable) or an unexpired rate-limit
cooldown on that exact route. Nothing else runs.

Per-pool opt-in `on failure, try the next member`: the next members are tried in
the order chosen-first, then pool order. Each activation writes a WARN receipt
(`routing: fallback activated`) and a transcript notice on that turn
(`route_pool_fallback`). If no member can run the turn fails naming the last.

Failures that happen after the provider has accepted the request (a rate limit
or refusal in the response) are the normal turn outcome; the pool does not
re-send a request whose effect may have happened.

## Observability

- `routing.choice` INFO receipt: `decision_point=route_choice`, pool, member,
  model, account, `rule`, `tier`, effort and source, and the inputs
  (`message_chars`, `image_count`, `document_count`, `continuation`, `hint`).
  `tier_source` is where the chosen member's tier came from (`pool`,
  `pool_untagged_standard`, or `catalog:model-tiers.v1` for Auto, with the row's
  `tier_basis`), and `member_tiers` lists every member as `tier=model(source)`.
- `routing: member cannot run` and `routing: fallback activated` WARN receipts.
- `routing: route label` receipt, also shown as the turn's transcript line:
  `pool name -> model, effort` (`Auto -> model, effort` for Auto).
- `routing: pool unusable` INFO receipt when a send is refused before any
  member is tried (pool missing, Auto with no member), with the cause.
- `--debug=routing` adds the debug-level detail (member modality reads, each
  Auto build: members, excluded count, cause).

## DAG tasks

A DAG task may name a pool as its route model. The member is picked each time
the task is admitted (so a retry picks again), with the same chooser. The
signals are the task's own prompt: its length and a leading `/deep` or `/quick`.
A task prompt is written by the host for that task, so it is never treated as a
tool-loop continuation. The chosen member's concrete account, route and model go
to child admission, and its effort is used when the task sets none.

A member "cannot run" for a task when it is no longer valid against the saved
provider configuration (route removed or disabled, account or payer changed).
Default: the task is held with a typed `task_pool_member_unavailable` cause
naming the member. With the pool's opt-in, the next member is tried; each use is
a WARN receipt (`routing: fallback activated`, `decision_point=dag_task`) and a
`pool_fallback` line in the run log. The receipt for the choice is
`routing.choice` with `decision_point=dag_task`. A credential problem that only
shows when the worker later starts is the worker's normal failure; the pool does
not re-pick.
