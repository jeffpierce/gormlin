// Package procspawn starts child processes without fork() on macOS.
//
// Why: Go's os/exec on darwin creates children with libc fork() and then exec.
// In a process that has loaded CEF, the forked child runs libxpc's at-fork
// handler, which frees XPC objects through Chromium's allocator; Chromium's
// own pre-fork handler holds that allocator's lock, so the child can deadlock
// before it ever reaches exec. Witnessed 2026-10-21 on candidate 185: the
// stuck child kept the parent's argv and every inherited descriptor
// (including the single-instance socket), ignored SIGTERM, and the parent's
// quit waited on it for two minutes, then left it orphaned.
//
// On darwin, Cmd mirrors the subset of exec.Cmd Gormlin uses and spawns with
// posix_spawn, which runs no code in the child, and with
// POSIX_SPAWN_CLOEXEC_DEFAULT, so a child inherits only the descriptors it is
// given. On every other platform Cmd is exec.Cmd itself and behavior is
// unchanged.
//
// Spawns, spawn failures and exits are reported to the observer installed
// with SetObserver (module "process"). Only the executable's base name and
// the argument count are reported, never arguments or environment.
package procspawn
