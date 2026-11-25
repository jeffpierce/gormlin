# Admin: Storage

**Admin > Storage** keeps Gormlin's data folder from growing without end. Finished jobs and idle conversations pile up: thousands of small job files and a transcript for every conversation you have had. A cleanup pass moves the old ones out of the way (**archives** them), and can delete archived ones for good after a time you choose. Nothing is archived or deleted that something still needs, and every setting does something: there is no control on this page that is only for show.

## What archiving does

- **Jobs** (command jobs, child agents, DAG runs and goals) are moved, as they are, into an archive folder. They stay listed under their Archived view and stay readable; you can restore one at any time.
- **Conversations** are compressed (gzip) into an archive folder. They leave the conversation list and appear in the archive list, where you can restore them. Text compresses well: a conversation usually shrinks to a small fraction of its size.
- Archiving never deletes anything.

## The settings

Every box takes a whole number. **0 means never.** A change takes effect at the next cleanup pass; no restart is needed. The page shows the default beside each box.

| Setting | Default | What it does |
| --- | --- | --- |
| Archive command jobs after (hours) | 24 | Each command an agent ran, counted from when it finished. A command whose result is still on its way to a conversation is left alone. |
| Archive child, DAG and goal jobs after (days) | 7 | Finished child agents, DAG runs and goals, counted from their last change. |
| Archive conversations after (days) | 7 | A conversation nobody has written to for this long. |
| Delete archived command jobs after (days) | 30 | Counted from the day the job was **archived**, not from when it ran. Removes the job and its output log. |
| Delete archived child, DAG and goal jobs after (days) | 0 (never) | Counted from the day it was archived. |
| Delete archived conversations after (days) | 0 (never) | Counted from the day it was archived. |

**Deleting is permanent** and only ever applies to items that are already archived. An item archived before Gormlin recorded archive times has no clock and is never deleted by age (the cleanup receipt counts these as `archived_age_unknown`).

## What is never touched

The cleanup leaves these alone and says why in its receipt:

- **Conversations**: one open in a tab or selected in the window, an agent's main conversation, one with a reply running or a message waiting to be delivered, one that owns a goal that is not finished, a job or Jobs run that has not finished, or a question waiting for your answer. A conversation that is used again while it is being archived is left in place.
- **Child, DAG and goal jobs**: a goal that is not completed or stopped, and the jobs it uses; a DAG run that has not finished, and its children; a child whose result has not reached its parent conversation yet; anything that is running or on hold.
- **Command jobs**: a job whose result is still owed to a conversation, running, held or interrupted jobs.
- **A restored item** is not archived again until it is as old as the setting counted from the restore.
- **DAG command records** are not archived or deleted at all: a repeat of an old DAG command is answered from its record instead of starting the work again.
- Deleting also keeps an archived child or command job that a goal still lists, an archived conversation that a running child still reads, and anything whose owner refuses.

The cleanup also steps aside for you. A pass never waits behind something you are doing: if a conversation action (an archive, a delete, a model change) is running at that moment, that conversation is skipped (`catalog_action_busy`) and tried again at the next pass.

## How much room it takes

The page lists the size and file count of job records, command output logs, conversations, and the archive. The temporary readable copies of archived conversations (made when something has to read one, removed again by themselves) are listed separately. **Measure again** re-reads them.

## Clean up now

**Run now** runs one pass with the saved settings: the same pass that runs by itself about three minutes after start-up and then every hour. Save changes first; unsaved changes are not used. The result lists each kind: how many were archived, deleted or failed (failed ones are tried again next pass), what was left alone and why, and how much room the touched items took before and after.

## What the log says

Every pass writes one INFO receipt, including a pass that found nothing:

`storage sweep finished` (module `storage`, `receipt=true`) with `trigger` (`scheduled` or `run_now`), the totals (`considered`, `archived`, `deleted`, `failed`, `skipped_by_reason`, `bytes_before`, `bytes_after`, `moved_bytes`, `bytes_freed`, `archived_age_unknown`, `elapsed_ms`), and one attribute per kind (`command`, `child`, `dag`, `goal`, `transcript`) holding that kind's own row, for example `transcript="considered=12 archived=9 deleted=0 failed=0 skipped=[open_in_tab=2,queued_inbox=1] bytes_before=… bytes_after=… freed=0"`.

At debug level (`--debug=storage`) each item has its own line: `storage sweep: conversation archived`, `storage sweep: archived job deleted`, `storage sweep: archived conversation deleted` (with `bytes_freed`), `storage sweep: conversation in use` (with `reasons`). A refusal or failure of one item is a WARN the first time (`storage sweep: item not changed`, with `cause`) and a debug line when the same cause repeats.

Archived files a person deleted by hand are not failures. A job whose `.json` is gone is never listed; the stamps it left are removed with one INFO line, `job stamps removed, their job files are gone` (module `jobs`, `removed`, `sample`), and a job that disappears in the middle of a pass is `storage sweep: archived job already gone` (INFO). Every pass also removes the summaries of archived conversations whose transcript is gone: `conversation: leftover summaries of deleted archived chats removed` (INFO, `removed`, `sample`).

The conversation store writes its own lines for the conversations it archives or deletes (`conversation: archived`, `conversation: deleted`, `conversation: archive by the storage sweep skipped`), and the pass that trims child agents' saved results writes `child results slimmed` every 30 minutes (`candidates`, `changed`, bytes before and after).

## See also

- [Admin](admin.md)
- [Diagnostics and Runs](admin-diagnostics.md) (Storage and settings file shows the data folder itself)
- [Troubleshooting](troubleshooting.md)
