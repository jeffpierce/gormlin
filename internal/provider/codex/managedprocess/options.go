package managedprocess

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/provider/codex/launchspec"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Options are explicit trusted composition inputs, never page-owned settings.
type Options struct {
	Binary        string
	ResolveBinary func() (string, error)
	BaseEnv       []string
	ClientVersion string
	Logger        *slog.Logger
	// GuardLogPath configures the crash-containment guard for the version probe's process.
	GuardLogPath string
}
type Launcher struct {
	binary         string
	launchBinary   string
	launchPrefix   []string
	env            []string
	version        string
	log            *slog.Logger
	resolveBinary  func() (string, error)
	binaryIdentity string
	guardLogPath   string
	versionOwner   *versionProbeOwner
	versionOwnerMu sync.Mutex
}

func (l *Launcher) ensureVersionOwner() *versionProbeOwner {
	if l == nil {
		return nil
	}
	l.versionOwnerMu.Lock()
	defer l.versionOwnerMu.Unlock()
	if l.versionOwner == nil {
		l.versionOwner = &versionProbeOwner{}
	}
	return l.versionOwner
}

type envFilterResult struct {
	env              []string
	keptNames        []string
	droppedNames     []string
	synthesizedNames []string
}

func New(options Options) (*Launcher, error) {
	if !filepath.IsAbs(options.Binary) {
		return nil, failure("explicit_options_required")
	}
	if err := checkBinary(options.Binary); err != nil {
		return nil, err
	}
	filtered, err := filterEnv(options.BaseEnv)
	if err != nil {
		return nil, err
	}
	launchBinary, launchPrefix, err := launchspec.Resolve(options.Binary, filtered.env)
	if err != nil {
		return nil, failure("binary_unavailable")
	}
	launchInfo, err := os.Stat(launchBinary)
	if err != nil {
		return nil, failure("binary_unavailable")
	}
	log := options.Logger
	if log == nil {
		log = slog.Default()
	}
	childEnv := codexChildEnvironment(filtered.env, filepath.Dir(options.Binary), "")
	log.Debug("managed Codex child environment", "module", "provider.codex.managed",
		"kept_names", filtered.keptNames, "dropped_names", filtered.droppedNames,
		"path_entries", pathEntryCount(childEnv), "os", runtime.GOOS)
	if len(filtered.synthesizedNames) != 0 {
		log.Info("managed Codex child environment synthesized values", "module", "provider.codex.managed",
			"receipt", true, "synthesized_names", filtered.synthesizedNames, "os", runtime.GOOS)
	}
	info, err := os.Stat(options.Binary)
	if err != nil {
		return nil, failure("binary_unavailable")
	}
	return &Launcher{binary: filepath.Clean(options.Binary), launchBinary: launchBinary, launchPrefix: launchPrefix, env: filtered.env, version: options.ClientVersion, log: log,
		resolveBinary: options.ResolveBinary, guardLogPath: options.GuardLogPath, versionOwner: &versionProbeOwner{},
		binaryIdentity: fmt.Sprintf("%d:%d:%s:%d:%d", info.Size(), info.ModTime().UnixNano(), launchBinary, launchInfo.Size(), launchInfo.ModTime().UnixNano())}, nil
}

// Fingerprint identifies immutable launch inputs without serializing secrets.
func (l *Launcher) Fingerprint() string {
	if l == nil {
		return ""
	}
	env := append([]string(nil), l.env...)
	sort.Strings(env)
	canonical := strings.Join(append([]string{"binary=" + filepath.Clean(l.binary), "file=" + l.binaryIdentity, "version=" + l.version}, env...), "\x00")
	sum := sha256.Sum256([]byte(canonical))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func checkBinary(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return failure("binary_unavailable")
	}
	return nil
}
func codexChildEnvironment(base []string, binaryDir, managedHome string) []string {
	values := make(map[string]string, len(base)+1)
	for _, pair := range base {
		key, value, ok := strings.Cut(pair, "=")
		if ok {
			values[key] = value
		}
	}
	path := filepath.SplitList(values["PATH"])
	if binaryDir != "" {
		path = append([]string{binaryDir}, path...)
	}
	values["PATH"] = strings.Join(uniquePaths(path), string(os.PathListSeparator))
	values["CODEX_HOME"] = managedHome
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env
}

func uniquePaths(paths []string) []string {
	seen := make(map[string]bool, len(paths))
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" {
			continue
		}
		key := filepath.Clean(path)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, path)
	}
	return out
}

func pathEntryCount(env []string) int {
	for _, pair := range env {
		key, value, ok := strings.Cut(pair, "=")
		if ok && strings.EqualFold(key, "PATH") {
			return len(filepath.SplitList(value))
		}
	}
	return 0
}

func envName(pair string) string {
	key, _, ok := strings.Cut(pair, "=")
	if !ok || key == "" || len(key) > 128 {
		return "<invalid>"
	}
	for _, r := range key {
		if !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return "<invalid>"
		}
	}
	return key
}

func sortedFlagKeys(values map[string]bool) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
func failure(cause string) error {
	return seam.TypedError{Code: seam.CodeCredentialUnavailable, Phase: seam.PhaseProvider, Retryability: seam.RetryExplicitPolicyOnly, Fallback: seam.FallbackNever, Resumption: seam.ResumptionManual, Presentation: seam.PresentationOperatorAttention, Message: failureMessage(cause), UnderlyingCause: seam.UnderlyingCause{Source: "provider.codex.managed", Type: cause}}
}
