# Admin: Diagnostics and Runs

## Diagnostics

**Admin > Diagnostics** shows what the running Gormlin knows about itself, so that most problems can be understood without reading the code or restarting with different flags. A value the host does not report is shown as `not reported` or a dash. The rail badge (`N ERR`) counts errors you have not yet seen; opening this section marks the ones it shows as seen. If the host cannot be reached, the last successful readings stay on screen with a note.

The page has four parts. For reading the results, see [Troubleshooting](troubleshooting.md).

### Recent problems

Warnings and errors kept by this host session, newest first. Each row shows:

- The level (`ERROR` or `WARN`), the time, and the module that reported it.
- A plain-language message and, when known, the cause.
- **Operation** with the operation id and a **Copy** button. That id is what to quote when you report a problem; it ties the row to everything else the host logged for the same piece of work.
- **Technical details**, a fold-out with the raw fields.
- A **Previous session** mark on rows carried over from before the last restart.

The footer says how many older entries rolled off, the full log path, and the session id. Warnings and errors are kept whether or not any debug module is on.

### Build and host

The running build's identity as the host reports it: version and build fields, plus **Credential sources found** (which provider credential sources exist on this machine) and **Runtime components and queues**. **Copy all** copies the build, host, credential-source and queue observations as text, ready to paste into a report.

### Storage and settings file

The data root, each of its homes on disk (size, last modified, entry counts, and an error if one is unreadable), the journal frames written this session, and **Settings file (gormlin.json)**: the latest result of watching your `gormlin.json`, with the configuration revision and command it produced, and each skipped key with its reason. This is the same information the notice at the top of the window gives (see [Admin](admin.md#your-settings-files-and-the-file-notice)).

### Debug modules

**Choose modules** turns on extra logging for named parts of Gormlin, without restarting. Tick **All modules**, or tick individual module names. **Save changes** applies it at once and reports the configuration revision; **Discard** reverts the ticks. A count of unsaved selections shows while you have edits.

This is the live version of the `--debug` launch flag (see [Install](install.md#command-line-flags); `--debug-list` prints the valid names): a flag at launch only sets the starting choice, and a later change here replaces it. With everything off, warnings and errors are still written (the default level is WARN); set the level in [General](admin-general.md#logging) to see INFO lines from every module. Any debug module on counts as verbose logging, which keeps rolled log segments for the last 6 hours or 256 MiB compressed, whichever is smaller.

## Runs & worker controls

<!-- recheck: review-hold-actions -->
**Admin > Runs & worker controls** is the operator's view of durable job state. The Board and the Jobs tab show the same runs; they are explained in [Work](work.md). This section has four parts:

- **Holds** lists tasks whose worker stopped to ask you something, with **Refresh holds**. Each card offers the ruling buttons described in [Work](work.md#holds): **Reply & release**, **Approve as proposed**, **Cancel task**, and **Retry exact ruling** if the last ruling's outcome was not confirmed.
- **Job runs**: the run list with **Refresh runs**, run detail, and per-attempt controls such as **Cancel attempt**. It also holds the **Create job run** form. See [Work](work.md#job-runs).
- **Advanced job Stop inspection** (**Show advanced Stop inspection** / **Hide advanced Stop inspection**): for diagnosing a Stop that did not seem to take effect. Choose a **Selected run**, **Capture observed Stop request** (this freezes the run's revision), then **Request Stop at captured revision**, or **Check original Stop command** to replay the exact earlier command. It reports the request state, the disposition and the receipt. It never retries a refusal at a newer revision. For an ordinary stop, use the Stop control in [Work](work.md#stopping-and-cancelling).
- **Command jobs**: background commands agents started, the same list as in [Work](work.md#command-jobs).

The holds panel (its heading reads **NEEDS YOUR RULING**) and **Job runs** start closed. Once you open or close one, it stays that way when you switch to another Admin section or another tab and come back, until Gormlin restarts. The run search and the selected run are kept the same way.

## Memory Bank

**Admin > Memory Bank** browses and edits the Palace. It is documented on the [Memory](memory.md#admin--memory-bank) page.
