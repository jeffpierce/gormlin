//go:build palacescale

package palace_test

// scale_config: the harness's knobs, all from the environment so a rerun at
// another commit is the same command.
//
//	GORMLIN_PALACE_SCALE=1                 required, or the test skips
//	GORMLIN_PALACE_SCALE_N=1000,5000,30000 database sizes
//	GORMLIN_PALACE_SCALE_REPS=7            repetitions per operation (p50/p95)
//	GORMLIN_PALACE_SCALE_OP_BUDGET=3m      stop an operation's reps after this (at least 2 reps)
//	GORMLIN_PALACE_SCALE_INDEX_K=200       index-run targets
//	GORMLIN_PALACE_SCALE_INDEX_BUDGET=10m  stop the index run after this and extrapolate
//	GORMLIN_PALACE_SCALE_OPS=a,b           only these operations (default all)
//	GORMLIN_PALACE_SCALE_LATENCY=20ms      fake embedder latency per request
//	GORMLIN_PALACE_SCALE_PROFILE_N=30000   N whose operations are CPU-profiled (0 = none; default largest N)
//	GORMLIN_PALACE_SCALE_PROFILE_OPS=a,b   only these operations are profiled at PROFILE_N (default every
//	                                       session operation, one profile and pprof -top -cum each;
//	                                       the lifecycle groups are boot, close_multi, after_session)
//	GORMLIN_PALACE_SCALE_ROOT=dir          default C:\Users\jeffr\projects\.gormlin-build-tmp\palacescale
//	GORMLIN_PALACE_SCALE_COMMIT=sha        result folder name (default git rev-parse HEAD)
//	GORMLIN_PALACE_SCALE_SEED_ROOT=dir     reuse seeds from here (default the result folder)
//	GORMLIN_PALACE_SCALE_RESEED=1          rebuild seeds even if present
//	GORMLIN_PALACE_SCALE_SEED=20261202     corpus seed

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type scaleConfig struct {
	ns                               []int
	reps, indexK, profileN           int
	budget, indexBudget, latency     time.Duration
	waitTimeout                      time.Duration
	root, outDir, seedRoot, workRoot string
	commit                           string
	dirty, reseed                    bool
	seed                             uint64
	ops, profileOps                  map[string]bool
}

func (c scaleConfig) wants(op string) bool { return len(c.ops) == 0 || c.ops[op] }

func (c scaleConfig) profiles(op string) bool { return len(c.profileOps) == 0 || c.profileOps[op] }

func scaleConfigFromEnv() (scaleConfig, error) {
	cfg := scaleConfig{reps: 7, indexK: 200, budget: 3 * time.Minute, indexBudget: 10 * time.Minute, latency: 20 * time.Millisecond,
		waitTimeout: 30 * time.Minute, seed: 20261202, reseed: os.Getenv("GORMLIN_PALACE_SCALE_RESEED") == "1"}
	for _, field := range strings.Split(envOr("GORMLIN_PALACE_SCALE_N", "1000,5000,30000"), ",") {
		n, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || n < 10 {
			return cfg, fmt.Errorf("GORMLIN_PALACE_SCALE_N: %q is not a size of at least 10", field)
		}
		cfg.ns = append(cfg.ns, n)
	}
	slices.Sort(cfg.ns)
	var err error
	if cfg.reps, err = strconv.Atoi(envOr("GORMLIN_PALACE_SCALE_REPS", "7")); err != nil || cfg.reps < 1 {
		return cfg, fmt.Errorf("GORMLIN_PALACE_SCALE_REPS: want a positive count")
	}
	if cfg.indexK, err = strconv.Atoi(envOr("GORMLIN_PALACE_SCALE_INDEX_K", "200")); err != nil || cfg.indexK < 1 {
		return cfg, fmt.Errorf("GORMLIN_PALACE_SCALE_INDEX_K: want a positive count")
	}
	for name, target := range map[string]*time.Duration{"GORMLIN_PALACE_SCALE_OP_BUDGET": &cfg.budget,
		"GORMLIN_PALACE_SCALE_INDEX_BUDGET": &cfg.indexBudget, "GORMLIN_PALACE_SCALE_LATENCY": &cfg.latency} {
		if raw := os.Getenv(name); raw != "" {
			if *target, err = time.ParseDuration(raw); err != nil {
				return cfg, fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if cfg.profileN, err = strconv.Atoi(envOr("GORMLIN_PALACE_SCALE_PROFILE_N", strconv.Itoa(cfg.ns[len(cfg.ns)-1]))); err != nil {
		return cfg, fmt.Errorf("GORMLIN_PALACE_SCALE_PROFILE_N: %w", err)
	}
	if raw := os.Getenv("GORMLIN_PALACE_SCALE_SEED"); raw != "" {
		if cfg.seed, err = strconv.ParseUint(raw, 10, 64); err != nil {
			return cfg, fmt.Errorf("GORMLIN_PALACE_SCALE_SEED: %w", err)
		}
	}
	cfg.ops, cfg.profileOps = scaleNameSet("GORMLIN_PALACE_SCALE_OPS"), scaleNameSet("GORMLIN_PALACE_SCALE_PROFILE_OPS")
	defaultRoot := filepath.Join(os.TempDir(), "palacescale")
	if runtime.GOOS == "windows" {
		defaultRoot = `C:\Users\jeffr\projects\.gormlin-build-tmp\palacescale`
	}
	cfg.root = envOr("GORMLIN_PALACE_SCALE_ROOT", defaultRoot)
	cfg.commit = os.Getenv("GORMLIN_PALACE_SCALE_COMMIT")
	if cfg.commit == "" {
		head, err := exec.Command("git", "rev-parse", "HEAD").Output()
		if err != nil {
			return cfg, fmt.Errorf("git rev-parse HEAD (or set GORMLIN_PALACE_SCALE_COMMIT): %w", err)
		}
		cfg.commit = strings.TrimSpace(string(head))
	}
	if status, err := exec.Command("git", "status", "--porcelain", "--untracked-files=no").Output(); err == nil {
		cfg.dirty = strings.TrimSpace(string(status)) != ""
	}
	cfg.outDir = filepath.Join(cfg.root, cfg.commit)
	cfg.seedRoot = envOr("GORMLIN_PALACE_SCALE_SEED_ROOT", cfg.outDir)
	cfg.workRoot = filepath.Join(cfg.outDir, "work")
	return cfg, nil
}

// scaleNameSet is a comma-separated environment list as a set (nil = unset).
func scaleNameSet(name string) map[string]bool {
	raw := os.Getenv(name)
	if raw == "" {
		return nil
	}
	set := map[string]bool{}
	for _, op := range strings.Split(raw, ",") {
		set[strings.TrimSpace(op)] = true
	}
	return set
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
