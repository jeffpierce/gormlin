package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"time"

	"github.com/jeffpierce/gormlin/internal/pathid"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type projectMount struct {
	path string
	real string
}

// projectLaunch holds host-authorized roots. The runtime list is independent
// of command arguments and cannot grant the directory of a requested executable.
type projectLaunch struct {
	added    []string
	readOnly []projectMount
	denied   []seam.ProjectDeniedPath
	noWrite  []string
	// protected is denied with the rules closeAroundOwnFolders takes out.
	protected []seam.ProjectDeniedPath
}

func (c *Confiner) projectLaunch(l launchSpec, boundary *seam.ProjectReadBoundary, programs []string) (*projectLaunch, error) {
	if boundary.Root != l.workspace || boundary.Root == string(filepath.Separator) {
		return nil, errors.New("Project read boundary does not match a bounded workspace")
	}
	if boundary.ReadOnly != nil {
		return nil, errors.New(boundary.ReadOnly.Message)
	}
	p := &projectLaunch{denied: slices.Clone(boundary.Denied)}
	for _, path := range credentialStores() {
		p.denied = append(p.denied, seam.ProjectDeniedPath{Path: path, Class: "os_credential_store"})
	}
	for _, path := range append([]string{c.DataRoot}, c.DenyRead...) {
		if path != "" {
			p.denied = append(p.denied, seam.ProjectDeniedPath{Path: path, Class: "gormlin_data"})
		}
	}
	if p.noWrite = boundary.NoWrite; slices.Contains(p.noWrite, boundary.Root) {
		return nil, errors.New("one of your rules denies writing in the project folder, and a command cannot run without writing there")
	}
	seenDenied := make(map[string]bool)
	for _, deny := range p.denied {
		if !filepath.IsAbs(deny.Path) {
			return nil, fmt.Errorf("protected %s location is not absolute", deny.Class)
		}
		real, err := filepath.EvalSymlinks(deny.Path)
		if errors.Is(err, os.ErrNotExist) {
			real, err = pathid.ResolveLenient(deny.Path)
		}
		if err != nil {
			return nil, fmt.Errorf("resolve protected %s location: %w", deny.Class, err)
		}
		if real != deny.Path && !seenDenied[real] {
			p.denied = append(p.denied, seam.ProjectDeniedPath{Path: real, Class: deny.Class})
			seenDenied[real] = true
		}
		for _, root := range l.writeRoots() {
			if (within(deny.Path, root) || within(real, root)) && (root == l.workspace || !l.ownFoldersBelow(deny)) {
				return nil, fmt.Errorf("write root overlaps a protected %s location", deny.Class)
			}
		}
	}
	for _, path := range boundary.Added {
		real, err := filepath.EvalSymlinks(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || real != path || !filepath.IsAbs(real) || real == string(filepath.Separator) {
			return nil, errors.New("added Project folder changed or is not a bounded canonical path")
		}
		p.added = append(p.added, real)
		p.readOnly = append(p.readOnly, projectMount{path: real, real: real})
	}
	if boundary.SharedGitLink != "" && runtime.GOOS == "linux" && slices.Contains(p.added, boundary.SharedGit) {
		// Only here is a link missing from the command's view unless it is made.
		p.readOnly = append(p.readOnly, projectMount{path: boundary.SharedGitLink, real: boundary.SharedGit})
	}
	p.readOnly = append(append(p.readOnly, runtimeMounts(programs)...), projectRuntimeMounts()...)
	p.readOnly = append(p.readOnly, homeProgramMounts(p.denied)...)
	p.protected = p.denied
	return p, p.closeAroundOwnFolders(l)
}

// Find Go on the host PATH and grant only SDK components. The inferred
// installation parent can be a directory that also holds unrelated files.
func projectGoMounts() []projectMount {
	goBin, err := exec.LookPath("go")
	if err != nil {
		return nil
	}
	goBin, err = filepath.EvalSymlinks(goBin)
	if err != nil || !filepath.IsAbs(goBin) || filepath.Base(goBin) != "go" || filepath.Base(filepath.Dir(goBin)) != "bin" {
		return nil
	}
	root := filepath.Dir(filepath.Dir(goBin))
	if root == string(filepath.Separator) {
		return nil
	}
	for _, component := range []string{"pkg/tool", "src/runtime"} {
		path := filepath.Join(root, component)
		if real, err := filepath.EvalSymlinks(path); err != nil || !within(root, real) {
			return nil
		}
	}
	var mounts []projectMount
	for _, component := range []string{"bin/go", "bin/gofmt", "pkg/tool", "pkg/include", "src", "lib", "VERSION", "go.env"} {
		path := filepath.Join(root, component)
		if real, err := filepath.EvalSymlinks(path); err == nil && within(root, real) {
			mounts = append(mounts, projectMount{path: path, real: real})
		}
	}
	return mounts
}

func belowAny(roots []string, path string) bool {
	return slices.ContainsFunc(roots, func(root string) bool { return within(root, path) })
}

func runtimeMounts(paths []string) []projectMount {
	var mounts []projectMount
	for _, path := range paths {
		if path == "" {
			continue
		}
		if real, err := filepath.EvalSymlinks(path); err == nil && real != string(filepath.Separator) {
			mounts = append(mounts, projectMount{path: path, real: real})
		}
	}
	return mounts
}

// Probe with the complete policy and a fixed system executable so an unusable
// wrapper or policy is reported before any job can start.
func projectSandboxProbe(start func(func()), executable, workspace string, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir, cmd.Env = workspace, []string{}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	var err error
	start(func() { err = cmd.Start() })
	if err == nil {
		err = cmd.Wait()
	}
	if err != nil {
		return fmt.Errorf("%w: %s preflight: %v: %s", ErrNoMechanism, filepath.Base(executable), err, out.String())
	}
	return nil
}

func (l launchSpec) projectStartReceipt(log *slog.Logger, p Policy, w wrapped, executable string) func(context.Context, int, seam.JobTarget) {
	roots := l.writeRoots()
	for _, mount := range l.project.readOnly {
		roots = append(roots, mount.real)
	}
	slices.Sort(roots)
	roots = slices.Compact(roots)
	var denied []string
	for _, path := range l.project.denied {
		denied = append(denied, path.Class)
	}
	slices.Sort(denied)
	denied = slices.Compact(denied)
	fields := []any{"module", "sandbox", "receipt", true, "agent", p.AgentID, "operation_id", p.OperationID, "tool_call_id", p.ToolCallID,
		"mechanism", w.mechanism, "executable", filepath.Base(executable), "read_roots", roots, "write_roots", l.writeRoots(), "denied_classes", denied,
		"no_write", l.project.noWrite, "kept_folders", l.foldersToKeep()}
	if w.socketGuard != "" {
		fields = append(fields, "host_socket_guard", w.socketGuard)
	}
	return func(ctx context.Context, pid int, job seam.JobTarget) {
		log.InfoContext(ctx, "sandbox Project command launched", append(fields, "pid", pid, "job_id", job.JobID, "job_attempt_id", job.JobAttemptID)...)
	}
}
