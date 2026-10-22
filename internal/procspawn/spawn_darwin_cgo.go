//go:build darwin && cgo

package procspawn

/*
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#include <spawn.h>
#include <stdlib.h>
#include <unistd.h>

// procspawn_spawn starts path with argv/envp. fds[i] becomes the child's
// descriptor i (-1 leaves it closed); with POSIX_SPAWN_CLOEXEC_DEFAULT no
// other descriptor is inherited. Sources below nfds are first moved above it
// so the dup2 actions cannot overwrite a source another action still needs.
// Returns 0 or an errno value.
static int procspawn_spawn(const char* path, char* const* argv, char* const* envp,
                           const char* dir, const int* fds, int nfds,
                           int setpgid, int pgid, int* out_pid) {
  posix_spawn_file_actions_t fa;
  posix_spawnattr_t at;
  int moved[64];
  int rc, i;
  if (nfds < 0 || nfds > 64) return EINVAL;
  for (i = 0; i < nfds; i++) moved[i] = -1;
  if ((rc = posix_spawn_file_actions_init(&fa)) != 0) return rc;
  if ((rc = posix_spawnattr_init(&at)) != 0) {
    posix_spawn_file_actions_destroy(&fa);
    return rc;
  }
  short flags = POSIX_SPAWN_CLOEXEC_DEFAULT | POSIX_SPAWN_SETSIGMASK | POSIX_SPAWN_SETSIGDEF;
  sigset_t none, defaults;
  sigemptyset(&none);
  sigfillset(&defaults);
  sigdelset(&defaults, SIGKILL);
  sigdelset(&defaults, SIGSTOP);
  posix_spawnattr_setsigmask(&at, &none);
  posix_spawnattr_setsigdefault(&at, &defaults);
  if (setpgid) {
    flags |= POSIX_SPAWN_SETPGROUP;
    posix_spawnattr_setpgroup(&at, (pid_t)pgid);
  }
  rc = posix_spawnattr_setflags(&at, flags);
  for (i = 0; i < nfds && rc == 0; i++) {
    int src = fds[i];
    if (src < 0) continue;
    if (src < nfds) {
      moved[i] = fcntl(src, F_DUPFD_CLOEXEC, nfds);
      if (moved[i] < 0) { rc = errno; break; }
      src = moved[i];
    }
    rc = posix_spawn_file_actions_adddup2(&fa, src, i);
  }
  // The _np form is deprecated in the macOS 26 SDK, but its replacement does
  // not exist on the macOS 13 minimum this app supports.
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
  if (rc == 0 && dir != NULL && dir[0] != '\0')
    rc = posix_spawn_file_actions_addchdir_np(&fa, dir);
#pragma clang diagnostic pop
  pid_t pid = 0;
  if (rc == 0) rc = posix_spawn(&pid, path, &fa, &at, argv, envp);
  for (i = 0; i < nfds; i++)
    if (moved[i] >= 0) close(moved[i]);
  posix_spawn_file_actions_destroy(&fa);
  posix_spawnattr_destroy(&at);
  if (rc == 0) *out_pid = (int)pid;
  return rc;
}
*/
import "C"

import (
	"syscall"
	"unsafe"
)

const maxSpawnFDs = 64

func cStrings(values []string) (**C.char, func()) {
	array := C.malloc(C.size_t(len(values)+1) * C.size_t(unsafe.Sizeof(uintptr(0))))
	slots := unsafe.Slice((**C.char)(array), len(values)+1)
	for i, v := range values {
		slots[i] = C.CString(v)
	}
	slots[len(values)] = nil
	return (**C.char)(array), func() {
		for i := range values {
			C.free(unsafe.Pointer(slots[i]))
		}
		C.free(array)
	}
}

// posixSpawn starts path; fds[i] is the parent descriptor for child fd i.
func posixSpawn(path string, argv, env []string, dir string, fds []int, setpgid bool, pgid int) (int, error) {
	if len(fds) > maxSpawnFDs {
		return 0, syscall.EINVAL
	}
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	cArgv, freeArgv := cStrings(argv)
	defer freeArgv()
	cEnv, freeEnv := cStrings(env)
	defer freeEnv()
	var cDir *C.char
	if dir != "" {
		cDir = C.CString(dir)
		defer C.free(unsafe.Pointer(cDir))
	}
	cFDs := make([]C.int, len(fds)+1)
	for i, fd := range fds {
		cFDs[i] = C.int(fd)
	}
	pg := C.int(0)
	if setpgid {
		pg = 1
	}
	var pid C.int
	rc := C.procspawn_spawn(cPath, cArgv, cEnv, cDir, &cFDs[0], C.int(len(fds)), pg, C.int(pgid), &pid)
	if rc != 0 {
		return 0, syscall.Errno(rc)
	}
	return int(pid), nil
}
