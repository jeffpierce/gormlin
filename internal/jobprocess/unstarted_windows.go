//go:build windows

package jobprocess

import (
	"log/slog"
	"path/filepath"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"golang.org/x/sys/windows"
)

// Job Object messages (Windows SDK winnt.h), and the key that ends the watch.
const (
	jobNewProcess          = 6
	jobExitProcess         = 7
	jobAbnormalExitProcess = 8
	jobWatchEnd            = 1
	jobWatchEndWait        = 2 * time.Second
)

// startWatch hears from Windows about every process of a Project command's
// job, so a program that could not start is known by its exit code even when it
// printed nothing and the command hid it. The observer's 25 ms poll misses
// programs that end that fast.
type startWatch struct {
	port   windows.Handle
	log    *slog.Logger
	ended  chan struct{}
	notice string // published by ended
}

// JOBOBJECT_ASSOCIATE_COMPLETION_PORT.
type jobPort struct {
	key  uintptr
	port windows.Handle
}

// startedProgram is held from its start: the handle keeps the exit code
// readable, and Windows no longer tells the image of a process that ended.
type startedProgram struct {
	handle windows.Handle
	image  string
}

// watchStarts must be called while job is still empty. Without a watch the
// command runs all the same; only the explanation is missing.
func watchStarts(job windows.Handle, log *slog.Logger) *startWatch {
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err == nil {
		info := jobPort{port: port}
		if _, err = windows.SetInformationJobObject(job, windows.JobObjectAssociateCompletionPortInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			windows.CloseHandle(port)
		}
	}
	if err != nil {
		log.Warn("job process messages are not available", "module", "jobs", "cause", err.Error(),
			"effect", "a program that cannot start in the sandbox is not explained")
		return nil
	}
	w := &startWatch{port: port, log: log, ended: make(chan struct{})}
	go w.run()
	return w
}

func (w *startWatch) run() {
	running := map[uint32]startedProgram{}
	defer close(w.ended)
	defer func() {
		for _, program := range running {
			windows.CloseHandle(program.handle)
		}
	}()
	for {
		var message uint32
		var key, value uintptr // value is a process id here, never a pointer
		if err := windows.GetQueuedCompletionStatus(w.port, &message, &key, (**windows.Overlapped)(unsafe.Pointer(&value)), windows.INFINITE); err != nil {
			w.log.Warn("job process messages ended early", "module", "jobs", "cause", err.Error(),
				"effect", "a program that cannot start in the sandbox is not explained")
			return
		}
		pid := uint32(value)
		switch {
		case key == jobWatchEnd:
			return
		case message == jobNewProcess:
			if handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid); err == nil {
				buf := make([]uint16, windows.MAX_LONG_PATH)
				size := uint32(len(buf))
				if windows.QueryFullProcessImageName(handle, 0, &buf[0], &size) != nil {
					size = 0
				}
				running[pid] = startedProgram{handle, windows.UTF16ToString(buf[:size])}
			}
		case message == jobExitProcess || message == jobAbnormalExitProcess:
			program, seen := running[pid]
			if !seen {
				continue
			}
			delete(running, pid)
			w.exited(pid, program)
			windows.CloseHandle(program.handle)
		}
	}
}

func (w *startWatch) exited(pid uint32, program startedProgram) {
	var code uint32
	windows.WaitForSingleObject(program.handle, 1000) // the message can come just before the code is set
	if windows.GetExitCodeProcess(program.handle, &code) != nil || code != uint32(windows.STATUS_DLL_INIT_FAILED) {
		return
	}
	notice, version, err := sandbox.GitShellNotice(program.image)
	fields := []any{"module", "jobs", "receipt", true, "pid", pid, "image", filepath.Base(program.image), "exit_hex", "0xC0000142",
		"git_version", version, "explained", notice != ""}
	if err != nil {
		fields = append(fields, "cause", err.Error())
	}
	w.log.Info("a program could not start in the sandbox", fields...)
	if w.notice == "" {
		w.notice = notice
	}
}

// finish handles every message that is already there and returns what to tell
// the caller, empty when every program could start. It is called once.
func (w *startWatch) finish() string {
	if w == nil {
		return ""
	}
	if err := windows.PostQueuedCompletionStatus(w.port, 0, jobWatchEnd, nil); err != nil {
		w.log.Warn("job process messages could not be ended", "module", "jobs", "cause", err.Error())
	}
	select {
	case <-w.ended:
		windows.CloseHandle(w.port)
		return w.notice
	case <-time.After(jobWatchEndWait):
		w.log.Warn("job process messages did not end in time", "module", "jobs", "effect", "a program that cannot start in the sandbox is not explained")
		return ""
	}
}
