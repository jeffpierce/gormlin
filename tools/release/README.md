# Release runtime wrappers

These sources render private, unpublished npm and Chocolatey packages from exact
release URLs, versions and SHA256 values. Rendering is not publication or proof
that an artifact has been qualified. Windows ZIP production remains in
`package-windows.ps1`. It includes the complete CEF runtime and license notices.

## Upgrading an existing inbox

Stop Gormlin before the first upgrade from transcript-backed Discord routes
or job wakes. From the source tree, run the following once per affected
profile. The directory supplied contains `transcripts` and `jobs`.

```text
go run ./tools/upgradeinbox "<path to profile>"
```

The offline conversion streams active and archived files, including older
gzip archives. It copies Discord records in order into `transcripts/discord`
and keeps newer journal entries. It queues outstanding job wakes with their
original item and receipt IDs. Claimed and withdrawn items stay settled.

Original transcripts stay intact. If a file fails, correct the reported
problem and repeat the command. It skips completed transfers and preserves
the affected journal on read failures. An individual line over 64 MiB is
reported as an error.

Startup reads the journals and queue. It can recover recent pre-queue jobs
directly. An unindexed reply, thread or job wake deep in an older chat
requires the offline conversion.

## Windows installation and launch

Windows requires the existing Windows PowerShell 5.1 and .NET Framework runtime.
The wrappers call `powershell.exe` from the Windows system directory, not `pwsh`.
Chocolatey compiles its small graphical-subsystem launcher with the Windows
PowerShell/.NET Framework compiler. It downloads no compiler or SDK. Missing or
restricted prerequisites fail visibly; they are not installed automatically.
PowerShell 7 cannot replace this executable compilation step.

npm uses `%LOCALAPPDATA%\GormlinRuntime`. Chocolatey uses
`%ChocolateyToolsLocation%\GormlinRuntime`, or `%ChocolateyInstall%\tools\GormlinRuntime`.
These runtime roots are separate from the application's profiles and user data.
The CLI and Chocolatey Start menu both resolve `current.json`; the Start menu
uses a windowed launcher so it does not start a console as an intermediate UI.
Package uninstall remains its separate existing operation, not a rollback.

Each install downloads the exact requested archive and checks its SHA256. It
checks the bundle, runs only its version entrypoint, and verifies the entire
payload tree. An existing version is reused only when every directory/file,
length and file checksum matches that requested payload. Unknown, incomplete,
changed or linked content is preserved and rejected rather than overwritten.
Reinstalling the selected version retains the last distinct rollback target.
Network failure remains retryable; there is no promise of offline repair.

## Rollback and interrupted operations

- `gormlin --runtime-help` describes the wrapper's runtime commands.
- `gormlin --rollback-runtime` deliberately swaps current and previous versions.
- `gormlin --rollback-runtime=VERSION` selects that exact retained version. If it
  is already current, it completes compatibility metadata without swapping back.
  This is the safe retry form when the prior command's completion is uncertain.
- The helper equivalent is `windows-stage-update.ps1 -RuntimeRoot ROOT -Rollback`
  with optional `-Version VERSION` for an exact retry. An arbitrary older version
  outside current/previous is not silently adopted.

Before committing a rollback, the helper prints the exact target and retry
command. Failure after selection is committed reports the actual selection.
The bounded `projectionPending` marker belongs to authoritative `current.json`.
A bare rollback encountering an interrupted rollback with that marker completes
it and returns instead of swapping again. Once completion is recorded, another
bare rollback is a new deliberate swap. A caller that missed the final success
must use the exact-target form rather than assume its command never committed.

## Pointer and lifetime contract

Schema2 `current.json` is the sole selection authority. It atomically contains
top-level `version`, `buildVersion`, `executable`, `artifactSha256`,
`payloadSha256`, `executableSha256`, and one bounded `previous` target, plus
`previousState`, `selectionId`, `operation`, and `projectionPending`.
`previousState=none` means an explicit first installation; `unknown` means
legacy predecessor metadata was absent or could not identify a distinct target.
Missing current metadata with already-published version directories is also
unknown, including a first publication whose pointer commit was interrupted.
`available` carries a validated distinct predecessor. Legacy schema1 is read
and qualified before conversion. A legacy archive hash is unknown, not invented.
Malformed/unknown legacy metadata is preserved and reported, not defaulted.

Selection and predecessor commit together with pending completion. `previous.json`
is then written as a compatibility projection carrying the same selection ID.
Finally the pending marker clears atomically without changing either target.
Schema2 never selects a runtime from `previous.json`. Projection errors do not
undo a committed selection or make it safe to repeat an ambiguous bare swap.

The payload digest hashes UTF-8 records sorted with ordinal comparison, joined
with LF and no final LF. Directories are `D|BASE64(UTF8(relative/path))`; files are
`F|BASE64(UTF8(relative/path))|decimal-byte-length|lowercase-SHA256`. Names use `/`.
The archive checksum identifies the release-specific CEF bundle; validation
does not substitute the repository's newest CEF pin for an older release's pin.

One exclusive file owner serializes install/reinstall/rollback per canonical
runtime root. Contention fails without changing pointers. Version children run
synchronously and must finish before owned staging cleanup. No timeout or
bounded shutdown is promised for a hung version child. Published runtimes and
profiles are never deleted by staging or rollback. Failed/unknown stages are not
adopted, and questionable cleanup retains the exact stage with a warning.

Launchers verify containment, refuse links/junctions and check the selected
schema2 executable checksum. Whole-tree validation occurs during install and
rollback, not on every ordinary launch. Existing running application processes
are not killed or switched; the pointer selects the next launch. Uninstall is
not covered by these preservation semantics.

## Qualification boundaries

Native filesystem publication, failure/retry seams, rendered package contents,
CLI arguments/exit codes, concurrent roots, actual artifacts and Start menu
no-console/rollback behavior require coordinated disposable and native witnesses.
Source changes alone do not prove any of them. macOS/Linux npm behavior and
Homebrew minimum-OS qualification are separate from this Windows transaction.
