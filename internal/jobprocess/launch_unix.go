//go:build unix

package jobprocess

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/procgroup"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (l *Launcher) Start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) (out seam.JobProcess, retErr error) {
	if ctx == nil {
		ctx = context.Background()
	}
	started := time.Now()
	if err := ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	for _, entry := range spec.Env {
		if strings.ContainsRune(entry, 0) {
			return nil, failure("environment", errors.New("environment contains NUL"))
		}
	}
	// Here the sandbox wraps the executable; a declared token confinement
	// cannot be honored, so the child is refused rather than run unconfined.
	if spec.Confinement != "" {
		return nil, failure("sandbox_token", errors.New("confinement "+string(spec.Confinement)+" applies only on Windows"))
	}
	path, err := executablePath(spec.Executable, spec.Env, spec.Workdir)
	if err != nil {
		return nil, failure("executable_resolution", err)
	}
	owner, err := hostprocess.Current(ctx)
	if err != nil {
		return nil, failure("machine_identity", err)
	}
	pipes, err := createPipes()
	if err != nil {
		return nil, err
	}
	created := false
	defer func() {
		pipes.closeChildEnds()
		if !created {
			retErr = errors.Join(retErr, pipes.closeReaders())
		}
	}()
	if err = ctx.Err(); err != nil {
		return nil, failure("before_creation", err)
	}
	var process *os.Process
	start := func() {
		process, err = procspawn.StartProcess(path, append([]string{spec.Executable}, spec.Args...), &os.ProcAttr{
			Dir: spec.Workdir, Env: spec.Env, Files: pipes.files(), Sys: procgroup.Attr(),
		})
	}
	if spec.OnLaunchThread != nil {
		spec.OnLaunchThread(start)
	} else {
		start()
	}
	if err != nil {
		return nil, failure("create_process", err)
	}
	created = true
	pipes.closeChildEnds()
	if spec.OnStarted != nil {
		spec.OnStarted(ctx, process.Pid, spec.Job)
	}
	id := seam.HostProcessIdentity{MachineID: owner.MachineID, PID: uint32(process.Pid)}
	token, alive, identityErr := hostprocess.CreationToken(process.Pid)
	if identityErr == nil && alive {
		id.CreationToken = token
	}
	cleanupGuard, guarded := l.registerGroup(process.Pid)
	p := newUnixProcess(process, id, pipes, sink, l.log, cleanupGuard)
	l.log.Info("job process created", "module", "jobs", "pid", id.PID, "creation_token", id.CreationToken,
		"containment", "process_group", "pgid", process.Pid, "crash_containment", map[bool]string{true: "guarded", false: "unguarded"}[guarded],
		"elapsed_ms", time.Since(started).Milliseconds())
	if identityErr != nil || !alive || token == "" {
		if identityErr == nil {
			identityErr = errors.New("root process creation identity unavailable")
		}
		return p, failure("root_identity_after_creation", identityErr)
	}
	return p, nil
}
