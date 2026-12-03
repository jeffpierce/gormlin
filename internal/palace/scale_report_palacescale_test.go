//go:build palacescale

package palace_test

// scale_report: the result file, the per-operation x N tables (with the
// log-log slope between the smallest and largest N: ~0 is O(1), ~1 is O(N))
// and the pprof -top -cum summary of each CPU profile.

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"strings"
)

type scaleResult struct {
	Commit         string             `json:"commit"`
	Dirty          bool               `json:"dirty_tracked_files"`
	GoVersion      string             `json:"go_version"`
	GOOS           string             `json:"goos"`
	CPUs           int                `json:"cpus"`
	Priority       string             `json:"process_priority"`
	Started        string             `json:"started"`
	Finished       string             `json:"finished,omitempty"`
	EmbedLatencyMS float64            `json:"embed_latency_ms"`
	Reps           int                `json:"reps"`
	OpBudgetS      float64            `json:"op_budget_s"`
	IndexK         int                `json:"index_k"`
	IndexBudgetS   float64            `json:"index_budget_s"`
	Seeds          []scaleSeed        `json:"seeds"`
	Ops            []scaleOpResult    `json:"ops"`
	Profiles       []scaleProfileFile `json:"profiles,omitempty"`
}

type scaleProfileFile struct {
	Op    string `json:"op"`
	N     int    `json:"n"`
	File  string `json:"file"`
	Top   string `json:"top_file,omitempty"`
	Error string `json:"error,omitempty"`
}

type scaleOpResult struct {
	Op      string             `json:"op"`
	What    string             `json:"what"`
	N       int                `json:"n"`
	Samples []scaleSample      `json:"samples"`
	Extra   map[string]float64 `json:"extra,omitempty"`
	Note    string             `json:"note,omitempty"`
	Error   string             `json:"error,omitempty"`
	Summary scaleSummary       `json:"summary"`
}

// scaleSummary holds nearest-rank percentiles over the samples.
type scaleSummary struct {
	Reps       int     `json:"reps"`
	Errors     int     `json:"errors"`
	FirstMS    float64 `json:"first_ms"`
	P50MS      float64 `json:"p50_ms"`
	P95MS      float64 `json:"p95_ms"`
	MaxMS      float64 `json:"max_ms"`
	LockMaxP50 float64 `json:"lock_max_wait_ms_p50"` // -1: not measured (no Store yet)
	ReadP50    float64 `json:"read_bytes_p50"`
	WriteP50   float64 `json:"write_bytes_p50"`
	AllocP50   float64 `json:"alloc_bytes_p50"`
	GCsP50     float64 `json:"gcs_p50"`
	PeakWSMax  float64 `json:"peak_working_set_bytes"`
}

func (o *scaleOpResult) summarize() {
	s := scaleSummary{Reps: len(o.Samples)}
	if len(o.Samples) == 0 {
		o.Summary = s
		return
	}
	pick := func(get func(scaleSample) float64) []float64 {
		values := make([]float64, 0, len(o.Samples))
		for _, sample := range o.Samples {
			values = append(values, get(sample))
		}
		slices.Sort(values)
		return values
	}
	for _, sample := range o.Samples {
		if sample.Error != "" {
			s.Errors++
		}
	}
	times := pick(func(x scaleSample) float64 { return x.MS })
	s.FirstMS, s.P50MS, s.P95MS, s.MaxMS = o.Samples[0].MS, percentile(times, 50), percentile(times, 95), times[len(times)-1]
	s.LockMaxP50 = percentile(pick(func(x scaleSample) float64 { return x.LockMaxMS }), 50)
	if !o.Samples[0].LockMeasured {
		s.LockMaxP50 = -1
	}
	s.GCsP50 = percentile(pick(func(x scaleSample) float64 { return float64(x.GCs) }), 50)
	s.PeakWSMax = pick(func(x scaleSample) float64 { return float64(x.PeakWS) })[len(o.Samples)-1]
	s.ReadP50 = percentile(pick(func(x scaleSample) float64 { return float64(x.ReadBytes) }), 50)
	s.WriteP50 = percentile(pick(func(x scaleSample) float64 { return float64(x.WriteBytes) }), 50)
	s.AllocP50 = percentile(pick(func(x scaleSample) float64 { return float64(x.AllocBytes) }), 50)
	o.Summary = s
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	return sorted[max(0, min(rank, len(sorted)-1))]
}

func writeScaleResult(path string, res *scaleResult) {
	raw, err := json.MarshalIndent(res, "", " ")
	if err == nil {
		err = os.WriteFile(path, raw, 0o600)
	}
	if err != nil {
		scalef("palacescale: result not written: %v", err)
	}
}

func mb(bytes int64) float64 { return float64(bytes) / (1 << 20) }

// scaleTables renders, per operation and N: p50/p95 time and its slope, then
// the lock, I/O and allocation p50s, then the seeds.
func scaleTables(res *scaleResult) string {
	var ns []int
	var ops []string
	byKey := map[string]scaleOpResult{}
	for _, o := range res.Ops {
		if !slices.Contains(ns, o.N) {
			ns = append(ns, o.N)
		}
		if !slices.Contains(ops, o.Op) {
			ops = append(ops, o.Op)
		}
		byKey[fmt.Sprintf("%s/%d", o.Op, o.N)] = o
	}
	slices.Sort(ns)
	var b strings.Builder
	fmt.Fprintf(&b, "\nPalace scale, commit %s (fake embedder %.0f ms/request, priority %s)\n", res.Commit, res.EmbedLatencyMS, res.Priority)
	fmt.Fprintf(&b, "\nwall time p50 / p95 ms (reps)\n%-22s", "op")
	for _, n := range ns {
		fmt.Fprintf(&b, " | %24s", fmt.Sprintf("N=%d", n))
	}
	b.WriteString(" | slope\n")
	for _, op := range ops {
		fmt.Fprintf(&b, "%-22s", op)
		for _, n := range ns {
			o, ok := byKey[fmt.Sprintf("%s/%d", op, n)]
			cell := "-"
			if ok && o.Summary.Reps > 0 {
				cell = fmt.Sprintf("%.1f / %.1f (%d)", o.Summary.P50MS, o.Summary.P95MS, o.Summary.Reps)
				if o.Summary.Errors > 0 {
					cell += fmt.Sprintf(" E%d", o.Summary.Errors)
				}
			}
			fmt.Fprintf(&b, " | %24s", cell)
		}
		fmt.Fprintf(&b, " | %s\n", scaleSlope(byKey, op, ns))
	}
	fmt.Fprintf(&b, "\nfirst rep ms / max lock wait ms over all reps\n%-22s", "op")
	for _, n := range ns {
		fmt.Fprintf(&b, " | %20s", fmt.Sprintf("N=%d", n))
	}
	b.WriteString("\n")
	for _, op := range ops {
		fmt.Fprintf(&b, "%-22s", op)
		for _, n := range ns {
			cell := "-"
			if o, ok := byKey[fmt.Sprintf("%s/%d", op, n)]; ok && o.Summary.Reps > 0 {
				lock := 0.0
				for _, sample := range o.Samples {
					lock = max(lock, sample.LockMaxMS)
				}
				cell = fmt.Sprintf("%.1f / %.1f", o.Summary.FirstMS, lock)
			}
			fmt.Fprintf(&b, " | %20s", cell)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "\nper-sample p50: lock max wait ms / read MB / write MB / alloc MB / GCs\n%-22s", "op")
	for _, n := range ns {
		fmt.Fprintf(&b, " | %36s", fmt.Sprintf("N=%d", n))
	}
	b.WriteString("\n")
	for _, op := range ops {
		fmt.Fprintf(&b, "%-22s", op)
		for _, n := range ns {
			cell := "-"
			if o, ok := byKey[fmt.Sprintf("%s/%d", op, n)]; ok && o.Summary.Reps > 0 {
				s := o.Summary
				lock := "-"
				if s.LockMaxP50 >= 0 {
					lock = fmt.Sprintf("%.0f", s.LockMaxP50)
				}
				cell = fmt.Sprintf("%s / %.1f / %.1f / %.1f / %.0f", lock, s.ReadP50/(1<<20), s.WriteP50/(1<<20), s.AllocP50/(1<<20), s.GCsP50)
			}
			fmt.Fprintf(&b, " | %36s", cell)
		}
		b.WriteString("\n")
	}
	for _, o := range res.Ops {
		if o.Note != "" || o.Error != "" || len(o.Extra) > 0 {
			fmt.Fprintf(&b, "  %s N=%d: %s %s %v\n", o.Op, o.N, o.Note, o.Error, o.Extra)
		}
	}
	var peak float64
	for _, o := range res.Ops {
		peak = max(peak, o.Summary.PeakWSMax)
	}
	fmt.Fprintf(&b, "\nharness process peak working set: %.0f MB\nseeds:\n", peak/(1<<20))
	for _, s := range res.Seeds {
		fmt.Fprintf(&b, "  N=%d gob %.1f MB, dir %.1f MB, %d memories, %d edge rows, %s\n", s.N, mb(s.GobBytes), mb(s.DirBytes), s.Memories, s.EdgeRows, s.Dir)
	}
	for _, p := range res.Profiles {
		fmt.Fprintf(&b, "profile %s N=%d: %s top=%s %s\n", p.Op, p.N, p.File, p.Top, p.Error)
	}
	return b.String()
}

func scaleSlope(byKey map[string]scaleOpResult, op string, ns []int) string {
	if len(ns) < 2 {
		return "-"
	}
	lo, okLo := byKey[fmt.Sprintf("%s/%d", op, ns[0])]
	hi, okHi := byKey[fmt.Sprintf("%s/%d", op, ns[len(ns)-1])]
	if !okLo || !okHi || lo.Summary.P50MS <= 0 || hi.Summary.P50MS <= 0 {
		return "-"
	}
	return fmt.Sprintf("%.2f", math.Log(hi.Summary.P50MS/lo.Summary.P50MS)/math.Log(float64(ns[len(ns)-1])/float64(ns[0])))
}

// scaleProfileTop writes `go tool pprof -top -cum` of a profile beside it.
func scaleProfileTop(p *scaleProfileFile) {
	out, err := exec.Command("go", "tool", "pprof", "-top", "-cum", "-nodecount=45", p.File).CombinedOutput()
	if err != nil {
		p.Error = fmt.Sprintf("go tool pprof: %v", err)
	}
	p.Top = strings.TrimSuffix(p.File, ".pprof") + "-top-cum.txt"
	if writeErr := os.WriteFile(p.Top, out, 0o600); writeErr != nil {
		p.Error += " " + writeErr.Error()
	}
}
