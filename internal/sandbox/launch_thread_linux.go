package sandbox

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A Project command shares the host's network, and abstract unix sockets live
// there, outside every mount: the desktop bus, X11 and others would be in
// reach. Landlock (kernel ABI 6, Linux 6.12) keeps them out and still lets a
// command use sockets it made itself. Older kernels get a seccomp filter that
// closes the same hole by refusing the sockets altogether.
//
// Both restrict one thread and what it starts, for good. So one thread of
// Gormlin restricts itself and starts every Project command. It lives as long
// as Gormlin: bubblewrap ends its child when the thread that started it ends.
type launchThread struct {
	guard string
	work  chan func()
}

const landlockScopeABI = 6

var projectLaunchThread = sync.OnceValues(func() (*launchThread, error) { return newLaunchThread(landlockABI()) })

func newLaunchThread(abi int) (*launchThread, error) {
	t := &launchThread{work: make(chan func())}
	ready := make(chan error)
	go func() {
		// Never unlocked: the runtime must not reuse a restricted thread.
		runtime.LockOSThread()
		var err error
		if t.guard, err = restrictThread(abi); err != nil {
			ready <- err
			return
		}
		ready <- nil
		for f := range t.work {
			f()
		}
	}()
	return t, <-ready
}

// run calls f, which starts a process, on the restricted thread.
func (t *launchThread) run(f func()) {
	done := make(chan struct{})
	t.work <- func() { defer close(done); f() }
	<-done
}

func restrictThread(abi int) (string, error) {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return "", fmt.Errorf("set no_new_privs: %w", err)
	}
	if abi >= landlockScopeABI {
		if err := scopeAbstractSockets(); err != nil {
			return "", fmt.Errorf("keep host abstract sockets out with Landlock ABI %d: %w", abi, err)
		}
		return fmt.Sprintf("landlock_abstract_socket_scope(abi %d)", abi), nil
	}
	if err := filterUnixSockets(); err != nil {
		return "", fmt.Errorf("keep host abstract sockets out with seccomp (Landlock ABI %d): %w", abi, err)
	}
	return fmt.Sprintf("seccomp_no_unix_sockets(landlock abi %d)", abi), nil
}

// landlockABI is the kernel's Landlock version, 0 without Landlock.
func landlockABI() int {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, 1) // LANDLOCK_CREATE_RULESET_VERSION
	if errno != 0 {
		return 0
	}
	return int(abi)
}

func scopeAbstractSockets() error {
	// struct landlock_ruleset_attr, linux/landlock.h.
	attr := struct{ accessFS, accessNet, scoped uint64 }{scoped: 1} // LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return errno
	}
	defer unix.Close(int(fd))
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, fd, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

// filterUnixSockets refuses socket(AF_UNIX) and datagram pairs of it, which
// can send to any address. Stream pairs reach only each other and stay. Other
// system call tables and io_uring would go around the filter.
func filterUnixSockets() error {
	arch, ok := map[string]uint32{"amd64": unix.AUDIT_ARCH_X86_64, "arm64": unix.AUDIT_ARCH_AARCH64}[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no filter for %s", runtime.GOARCH)
	}
	const (
		load   = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equal  = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		above  = unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K
		and    = unix.BPF_ALU | unix.BPF_AND | unix.BPF_K
		ret    = unix.BPF_RET | unix.BPF_K
		number = 0 // struct seccomp_data
		archAt = 4
		first  = 16
		second = 24
		deny   = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
		absent = unix.SECCOMP_RET_ERRNO | uint32(unix.EAFNOSUPPORT)
	)
	filter := []unix.SockFilter{
		{Code: load, K: archAt},
		{Code: equal, K: arch, Jt: 1},
		{Code: ret, K: deny},
		{Code: load, K: number},
		{Code: above, K: 0x40000000, Jt: 2}, // x32 calls
		{Code: equal, K: unix.SYS_IO_URING_SETUP, Jt: 1},
		{Code: equal, K: unix.SYS_SOCKET, Jt: 1, Jf: 4},
		{Code: ret, K: deny},
		{Code: load, K: first},
		{Code: equal, K: unix.AF_UNIX, Jf: 9},
		{Code: ret, K: absent},
		{Code: equal, K: unix.SYS_SOCKETPAIR, Jf: 7},
		{Code: load, K: first},
		{Code: equal, K: unix.AF_UNIX, Jf: 5},
		{Code: load, K: second},
		{Code: and, K: 0xf},
		{Code: equal, K: unix.SOCK_STREAM, Jt: 2},
		{Code: equal, K: unix.SOCK_SEQPACKET, Jt: 1},
		{Code: ret, K: absent},
		{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	_, _, errno := syscall.RawSyscall(unix.SYS_PRCTL, unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return errno
	}
	return nil
}
