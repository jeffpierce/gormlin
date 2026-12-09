package sandbox

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

// PrepareLPAC attaches the run's grants and private environment. Release is
// owned by the job once admitted, including while a foreground waiter detaches.
func (c *Confiner) PrepareLPAC(spec *seam.JobProcessSpec, boundary seam.ProjectReadBoundary, tools []string, receipt seam.WindowsLPACLaunch) (func(), error) {
	if _, err := LPACCapabilities(); err != nil {
		return nil, err
	}
	scratch, err := procspawn.WorkerTempRoot()
	if err != nil {
		return nil, err
	}
	temp, err := os.MkdirTemp(scratch, "gormlin-sbx-")
	if err != nil {
		return nil, err
	}

	sid, releaseProfile, err := newLPACProfile()
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(temp))
	}
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	receipt.PackageSID = sid.String()
	var grants []lpacGrant
	release := sync.OnceFunc(func() {
		var cleanupErr error
		for i := len(grants) - 1; i >= 0; i-- {
			if err := grants[i].remove(sid); err != nil {
				cleanupErr = errors.Join(cleanupErr, fmt.Errorf("revoke ACE on %q: %w", grants[i].path, err))
			}
		}
		cleanupErr = errors.Join(cleanupErr, releaseProfile(), os.RemoveAll(temp))
		if cleanupErr != nil {
			log.Warn("LPAC grant cleanup incomplete", "module", "sandbox", "receipt", true,
				"operation_id", receipt.OperationID, "package_sid", receipt.PackageSID, "cause", cleanupErr)
		}
	})
	prepared := false
	defer func() {
		if !prepared {
			release()
		}
	}()

	tempReal, err := filepath.EvalSymlinks(temp)
	if err != nil {
		return nil, err
	}
	cache, err := c.cacheFolder()
	if err != nil {
		return nil, err
	}
	roots, denied, err := lpacRoots(boundary, tempReal, cache, tools)
	if err != nil {
		return nil, err
	}
	if err := validateLPACWorkdir(spec, boundary.Root); err != nil {
		return nil, err
	}
	for _, exclusion := range denied {
		info, err := os.Stat(exclusion.Path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("inspect protected %s location: %w", exclusion.Class, err)
		}
		grant, err := addLPACACE(exclusion.Path, sid, lpacDeny, info.IsDir(), true, windows.DENY_ACCESS)
		if err != nil {
			return nil, fmt.Errorf("exclude protected %s location: %w", exclusion.Class, err)
		}
		grants = append(grants, grant)
		if !slices.Contains(receipt.DeniedClasses, exclusion.Class) {
			receipt.DeniedClasses = append(receipt.DeniedClasses, exclusion.Class)
		}
	}
	for _, root := range roots {
		err := grantLPACBranch(root.path, denied, func(path string, local bool) error {
			grant, err := addLPACACE(path, sid, root.rights, true, local, windows.GRANT_ACCESS)
			if err != nil {
				return fmt.Errorf("grant LPAC access to %q: %w", path, err)
			}
			grants = append(grants, grant)
			return nil
		})
		if err != nil {
			return nil, err
		}
		receipt.ReadRoots = append(receipt.ReadRoots, root.path)
		if root.rights == lpacWrite {
			receipt.WriteRoots = append(receipt.WriteRoots, root.path)
		}
	}
	if err := lowWrite.set(tempReal); err != nil {
		return nil, fmt.Errorf("label LPAC scratch: %w", err)
	}
	env := append(cacheEnv(cache), "LOCALAPPDATA="+filepath.Join(tempReal, "local"),
		"APPDATA="+filepath.Join(tempReal, "roaming"), "GOCACHE="+filepath.Join(tempReal, "go-build"), "GOENV=off")
	for _, dir := range []string{"local", "roaming", "go-build", "tmp"} {
		if err := os.Mkdir(filepath.Join(tempReal, dir), 0700); err != nil {
			return nil, err
		}
	}
	spec.Env = MinimalEnv(os.Environ(), boundary.Root, filepath.Join(tempReal, "tmp"), env)
	log.Info("LPAC grants prepared", "module", "sandbox", "receipt", true, "mechanism", "lpac",
		"operation_id", receipt.OperationID, "tool_call_id", receipt.ToolCallID,
		"package_sid", receipt.PackageSID, "read_roots", receipt.ReadRoots, "write_roots", receipt.WriteRoots,
		"denied_classes", receipt.DeniedClasses, "ace_count", len(grants))
	spec.Confinement, spec.WindowsLPAC, spec.TempDir = seam.ConfineLPAC, &receipt, temp
	prepared = true
	return release, nil
}

type lpacRoot struct {
	path   string
	rights uint32
}

func lpacRoots(boundary seam.ProjectReadBoundary, temp, cache string, tools []string) ([]lpacRoot, []seam.ProjectDeniedPath, error) {
	var roots []lpacRoot
	var denied []seam.ProjectDeniedPath
	seenDenied := map[string]bool{}
	add := func(path string, rights uint32) error {
		for _, exclusion := range boundary.Denied {
			if within(exclusion.Path, path) {
				return fmt.Errorf("LPAC root is inside a protected %s location", exclusion.Class)
			}
		}
		for _, root := range roots {
			if within(root.path, path) && root.rights&rights == rights {
				return nil
			}
		}
		roots = append(roots, lpacRoot{path, rights})
		for _, exclusion := range boundary.Denied {
			key := strings.ToLower(exclusion.Path)
			if within(path, exclusion.Path) && !seenDenied[key] {
				denied = append(denied, exclusion)
				seenDenied[key] = true
			}
		}
		return nil
	}
	for _, path := range []string{boundary.Root, temp, cache} {
		if err := add(path, lpacWrite); err != nil {
			return nil, nil, err
		}
	}
	for _, path := range append(slices.Clone(boundary.Added), tools...) {
		if err := add(path, lpacRead); err != nil {
			return nil, nil, err
		}
	}
	return roots, denied, nil
}

func validateLPACWorkdir(spec *seam.JobProcessSpec, root string) error {
	cwd, err := filepath.EvalSymlinks(spec.Workdir)
	if err != nil {
		return fmt.Errorf("resolve LPAC workdir: %w", err)
	}
	if !within(root, cwd) {
		return errors.New("LPAC workdir is outside the Project root")
	}
	spec.Workdir = cwd
	return nil
}
