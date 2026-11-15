package ms365mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const installTimeout = 5 * time.Minute

type packageManifest struct {
	Version string `json:"version"`
	License string `json:"license"`
}

// installedVersion is the pinned package's version when it is installed.
func (l Layout) installedVersion() (string, bool) {
	raw, err := os.ReadFile(filepath.Join(l.Pkg, "node_modules", "@softeria", "ms-365-mcp-server", "package.json"))
	if err != nil {
		return "", false
	}
	var m packageManifest
	if json.Unmarshal(raw, &m) != nil {
		return "", false
	}
	return m.Version, m.Version == Version
}

// install writes the embedded project and runs npm ci: lockfile versions only,
// every package's sha512 verified, install scripts off, nothing global and no
// administrator rights (the project lives in the user's own folder).
func (l Layout) install(ctx context.Context, log *slog.Logger, op string, tc toolchain) error {
	executable, args, err := npmLaunch(tc, runtime.GOOS, []string{"ci", "--engine-strict", "--ignore-scripts", "--no-audit", "--no-fund", "--loglevel=error"})
	if err != nil {
		return err
	}
	if !bytes.Contains(lockFile, []byte(PackageIntegrity)) {
		return errors.New("lock_integrity_mismatch: the embedded lockfile does not carry the pinned package's integrity")
	}
	if err := l.ensure(); err != nil {
		return fmt.Errorf("layout_failed: %w", err)
	}
	for name, body := range map[string][]byte{"package.json": lockPackageJSON, "package-lock.json": lockFile} {
		if err := os.WriteFile(filepath.Join(l.Pkg, name), body, 0o600); err != nil {
			return fmt.Errorf("write_project_failed: %w", err)
		}
	}
	log.Info("ms365 install starting", "module", "mcp.ms365", "operation_id", op, "version", Version, "pkg_dir", l.Pkg,
		"npm", tc.npm, "node", tc.node, "launch_executable", executable, "launch_args", args, "path_source", tc.pathSource,
		"decision", "npm ci --ignore-scripts from the embedded lockfile")
	ictx, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	res := runChild(ictx, l.Pkg, executable, args,
		helperEnv("npm_config_update_notifier=false"))
	if res.err != nil || res.exit != 0 {
		cause := fmt.Sprintf("npm_ci_failed: exit %d: %s", res.exit, redactLine(lastLine(res.stderr))) + res.overflowNote()
		if res.err != nil {
			cause = "npm_ci_failed: " + res.err.Error()
		}
		log.Warn("ms365 install failed", "module", "mcp.ms365", "operation_id", op, "cause", cause, "duration_ms", res.duration.Milliseconds())
		return errors.New(cause)
	}
	raw, err := os.ReadFile(filepath.Join(l.Pkg, "node_modules", "@softeria", "ms-365-mcp-server", "package.json"))
	var m packageManifest
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Version != Version || m.License != ExpectedLicense {
		cause := fmt.Sprintf("install_verify_failed: expected %s %s, found version %q license %q", Version, ExpectedLicense, m.Version, m.License)
		log.Warn("ms365 install verification failed", "module", "mcp.ms365", "operation_id", op, "cause", cause)
		return errors.New(cause)
	}
	log.Info("ms365 install verified", "module", "mcp.ms365", "receipt", true, "operation_id", op, "version", m.Version,
		"license", m.License, "integrity", PackageIntegrity[:19]+"...", "duration_ms", res.duration.Milliseconds())
	return nil
}
