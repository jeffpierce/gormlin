package providerhost

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type NativeBinaryDiagnostic = seam.HostNativeBinaryDiagnostic

// nativeVersionTimeout bounds one `--version` observation of a native provider binary.
const nativeVersionTimeout = 15 * time.Second

type nativeVersionObservation struct {
	fingerprint string
	value       NativeBinaryDiagnostic
}

// NativeBinaryDiagnostics starts coalesced metadata observations and returns
// immediately. Source discovery may supply an additional exact resolved path;
// this does not prepare a route, select an account/home, or enroll a credential.
// A failed observation retries on the next read. Successful versions expire
// when executable stat identity or filtered environment changes.
func (r *Resources) NativeBinaryDiagnostics(discovered []string) []NativeBinaryDiagnostic {
	if r == nil || r.native == nil {
		return nil
	}
	paths := map[string]bool{}
	for _, path := range append(r.NativeExecutables(), discovered...) {
		if filepath.IsAbs(path) {
			paths[filepath.Clean(path)] = true
		}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	out := make([]NativeBinaryDiagnostic, 0, len(ordered))
	for _, path := range ordered {
		out = append(out, r.readNativeVersion(path))
	}
	return out
}

func (r *Resources) readNativeVersion(path string) NativeBinaryDiagnostic {
	launcher, fingerprint, cause := r.native.versionLauncher(path)
	if cause != "" {
		return NativeBinaryDiagnostic{Executable: path, Cause: cause}
	}
	r.diagnosticMu.Lock()
	defer r.diagnosticMu.Unlock()
	if r.nativeVersions == nil {
		r.nativeVersions = map[string]*nativeVersionObservation{}
	}
	prior := r.nativeVersions[path]
	if prior != nil && prior.fingerprint == fingerprint && (prior.value.Observing || prior.value.Version != "") {
		return prior.value
	}
	ctx, finish, err := r.beginPreparation(context.Background())
	if err != nil {
		return NativeBinaryDiagnostic{Executable: path, Cause: "resource_owner_closed"}
	}
	entry := &nativeVersionObservation{fingerprint: fingerprint, value: NativeBinaryDiagnostic{Executable: path, Cause: "version_observation_pending", Observing: true}}
	if prior != nil && prior.fingerprint == fingerprint {
		entry.value.Cause = prior.value.Cause
		entry.value.ObservedAt = prior.value.ObservedAt
	}
	r.nativeVersions[path] = entry
	go func() {
		defer finish()
		operation := seam.NewOpaqueID()
		// Bounded: a `codex --version` that never exits (a wrapper waiting on a prompt) must not leave this
		// diagnostic "pending" for the life of the process.
		observeCtx, cancelObserve := context.WithTimeout(ctx, nativeVersionTimeout)
		version, cause := launcher.ObserveVersion(observeCtx)
		cancelObserve()
		value := NativeBinaryDiagnostic{Executable: path, Version: version, Cause: cause, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		r.diagnosticMu.Lock()
		if r.nativeVersions[path] == entry {
			entry.value = value
		}
		r.diagnosticMu.Unlock()
		r.native.log.Info("Codex version observation", "module", "providerhost", "operation_id", operation, "executable", path, "version", version, "cause_type", cause)
	}()
	return entry.value
}

func (o *nativeResourceOwner) versionLauncher(path string) (*managedprocess.Launcher, string, string) {
	o.mu.RLock()
	closed, env, readEnvironment, log, guardLogPath := o.closed, append([]string(nil), o.baseEnv...), o.nativeEnvironment, o.log, o.guardLogPath
	o.mu.RUnlock()
	if closed {
		return nil, "", "resource_owner_closed"
	}
	if readEnvironment != nil {
		var err error
		env, err = readEnvironment()
		if err != nil {
			return nil, "", "native_environment_unavailable"
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, "", "binary_unavailable"
	}
	launcher, err := managedprocess.New(managedprocess.Options{Binary: path, BaseEnv: env, ClientVersion: "gormlin-diagnostics", Logger: log, GuardLogPath: guardLogPath})
	if err != nil {
		return nil, "", "version_launch_inputs_unavailable"
	}
	fingerprint := fmt.Sprintf("%s:%d:%d:%v", launcher.Fingerprint(), info.Size(), info.ModTime().UnixNano(), info.Mode())
	return launcher, fingerprint, ""
}
