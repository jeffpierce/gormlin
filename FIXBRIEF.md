# Fix brief

Repository: `C:\Users\jeffr\projects\gormlin`, branch `browser-input-fixes`. Gormlin is a desktop AI workbench with
a built-in browser: Go host, CEF/Chromium through cgo shims in `internal/browser/cef`, React frontend in
`frontend/`. It ships on Windows, macOS and Linux. The project's `CLAUDE.md` is loaded for you; its rules apply.

You own one unit of confirmed defects. Your work file (JSON) lists each row: `title`, per-system status, `claim`
(what is wrong), `second_reader` (an independent reader's findings, with file and line evidence; where it corrects
the claim, the second reader is right), `fix` / `remaining` (what the readers think it needs), `fix_files` (their
estimate of the files involved) and `risk`. Treat all of that as leads, read the code, and fix the cause.

## What done means

Each row's behaviour works for a person using the app, on every system the row lists as broken, missing or
partial, the same way it works in Chrome or any ordinary desktop app. A fix that only changes one system when
three are affected is not done; say so for each system you could not finish and why.

## Rules

1. Fix the cause in the place that owns it. Follow the change down its path: what else calls it, what state it
   leaves, what the other systems do. Do not take a capability away to make one case pass.
2. Other agents are editing nearby files in this same checkout right now. Read a file immediately before each
   edit, make the smallest edit, never rewrite or reformat a whole file, never revert or "clean up" a change you
   did not make, never run `git checkout`, `git stash`, `git add`, `git commit`, `git reset` or `git clean`.
   If a file you need was changed by someone else since you read it, read it again and fit your edit in.
3. Code files stay at or below 300 lines; split into a new named file when a change would pass that.
4. Every decision point you add or touch logs what it decided and why, at the place it decides (module, handle or
   target, the observed input, the result, the cause on failure). Warnings and errors carry an `effect`.
   No page text, credentials or user content in logs.
5. Comments state the rule the code keeps, in plain words. No person's name, no machine or home-folder path, no
   ids of notes, rulings, plans or documents that are not tracked files in this repository.
6. No new option, flag, mode or setting unless the row is about one. No fallback that hides a failure.
7. Add a test only where it guards a wire shape or a failure that was actually demonstrated; do not write tests
   as the plan of work.
8. Update `docs/manual/*.md` where the manual describes the behaviour you changed, so it states what the app now
   does.
9. Do not launch the application, do not touch any other machine, do not install anything.

## Checking your work

- Compile what you changed: `pwsh -NoProfile -File "C:\Users\jeffr\AppData\Local\Temp\claude\5f66194b1923410b\16cb5af8-7bb4-4ee2-a3e5-ced799a8d304\scratchpad\gocheck.ps1" -C C:\Users\jeffr\projects\gormlin build <packages>`
  (the leading `-C` is required; name only the packages you changed, for example `./internal/browser/cef/...`
  or `./cmd/gormlin`; several agents share this machine, so do not build `./...`). Run it in the foreground.
- `gofmt -l <the Go files you changed>` prints nothing.
- Frontend changes: in `frontend`, `npx tsc --noEmit` exits 0. If you changed a Go type that crosses to the
  frontend, regenerate with the repository's wire generator (see `tools/wiregen`) and say so.
- Files that compile only on macOS or Linux cannot be compiled here. Read them twice, and list them in your report
  as not compiled so they are built on those systems before anything is claimed.
- A build that fails in a file you did not touch may be another agent mid-edit: wait a minute and try again once
  before reporting it.

## Report

Write your report to the path you were given (Markdown) and make your final message two lines: the report path and
one sentence on the state. The report has, per row:

- **State**: fixed on which systems, not fixed on which and why.
- **Cause**: one or two sentences, with file and line.
- **Change**: the files you changed or created.
- **See it work**: exact steps for a tester in the real window, per system: what to open, what to click or press,
  and what must appear. Then the log message names that prove it happened.
- **Not compiled here**: files for other systems.
- **Still open**: anything the row needs that you did not do.
