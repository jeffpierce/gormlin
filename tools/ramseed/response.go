package main

// W3: one deterministic synthetic assistant response per retained child
// result. The blocks mirror a finished turn: tool_use/tool_result pairs whose
// results carry retained diagnostic rows, interleaved reasoning, and a closing
// text block holding the readback marker. Sizes follow the caller's byte
// budget, so a child's retained response matches the contract total instead of
// padding files that stand for small payloads.
//
// Nothing here executes a tool, opens a connection, or reads a file: payloads
// are invented but shaped like real ones, so transcript projection, size
// accounting and witness readback all see ordinary content. The byte mix
// follows the observed hot aggregate: results dominate, calls next, reasoning
// small, text smallest.

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Byte plan: one serialized call+result pair is ~8600 bytes in the observed
// aggregate, results take 80% of a response, reasoning 6%, calls nominally 13%.
const (
	respPairBytes, respResultPercent, respReasonPercent, respCallPercent   = 8600, 80, 6, 13
	respTargetFloor, respSizeSlack, respPasses, respRowSlack, respMaxItems = 16, 32, 4, 96, 120
)

// respRNG is a fixed xorshift, so a child index always yields the same
// response on every machine and every run.
type respRNG struct{ s uint64 }

func respSeed(i int) *respRNG {
	return &respRNG{s: uint64(i+1)*0x9e3779b97f4a7c15 ^ 0x2545f4914f6cdd1d}
}

func (r *respRNG) next() uint64 {
	x := r.s
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	r.s = x
	return x
}

func (r *respRNG) n(limit int) int {
	if limit <= 0 {
		return 0
	}
	return int(r.next() % uint64(limit))
}

// response builds the synthetic retained assistant response for child i,
// within respSizeSlack bytes of budget.
func response(i, budget int) *seam.Content {
	budget = max(budget, 512)
	rng := respSeed(i)
	pairs := max(budget/respPairBytes, 1)
	thoughts := (pairs + 2) / 3
	callBytes := max(budget*respCallPercent/(100*pairs), 96)

	blocks := make([]seam.ContentBlock, 0, pairs*2+thoughts+1)
	results := make([]int, 0, pairs)
	reasoning := make([]int, 0, thoughts)
	for p := 1; p <= pairs; p++ {
		name := respToolName(i, p)
		call := seam.ToolCall{ID: seam.OpaqueID(id(3000000 + (i%1000)*1000 + p)), Name: name,
			Arguments: respArguments(rng, name, i, p, callBytes), Action: respAction(name),
			Target: "job " + id(100000+i%1000), Index: p - 1}
		duration := int64(1 + rng.n(9000))
		result := seam.ToolResult{ToolCallID: call.ID, DurationMS: &duration,
			Content: seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText}}}}
		blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &call},
			seam.ContentBlock{Type: seam.ContentBlockToolResult, ToolResult: &result})
		results = append(results, len(blocks)-1)
		if p*thoughts/pairs > len(reasoning) {
			blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockReasoning})
			reasoning = append(reasoning, len(blocks)-1)
		}
	}
	blocks = append(blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: "ram-final-" + id(20000+i)})

	// The skeleton above carries every fixed byte (calls, framing, marker). What
	// is left is text payload bytes; a nonempty text field adds ten bytes of key
	// and comma beside its characters.
	available := max(budget-respSize(blocks)-10*(len(results)+len(reasoning)), 0)
	wantResults := budget * respResultPercent / 100
	wantReason := budget * respReasonPercent / 100
	want := wantResults + wantReason
	surplus := 0
	if available < want {
		wantResults = available * respResultPercent / (respResultPercent + respReasonPercent)
		wantReason = available - wantResults
	} else {
		surplus = available - want
	}
	perResult := max(wantResults/len(results), respTargetFloor)
	perReason := respTargetFloor
	if len(reasoning) > 0 {
		perReason = max(wantReason/len(reasoning), respTargetFloor)
	}
	for n, at := range results {
		target := perResult
		if n == len(results)-1 {
			target += surplus
		}
		blocks[at].ToolResult.Content.Blocks[0].Text = respRows(rng, target)
	}
	for _, at := range reasoning {
		blocks[at].Text = respThought(rng, perReason)
	}

	// One measured pass settles the remaining difference in the final tool
	// result: an added character is one marshalled byte and a newline is two, so
	// a second pass lands inside the slack.
	last := results[len(results)-1]
	for pass := 0; pass < respPasses; pass++ {
		delta := budget - respSize(blocks)
		if delta >= -respSizeSlack && delta <= respSizeSlack {
			break
		}
		target := min(max(len(blocks[last].ToolResult.Content.Blocks[0].Text)+delta, 0), 2*budget)
		blocks[last].ToolResult.Content.Blocks[0].Text = respRows(rng, target)
	}
	return &seam.Content{Blocks: blocks}
}

func respSize(blocks []seam.ContentBlock) int { return len(respMarshal(seam.Content{Blocks: blocks})) }

// respRows fills one tool-result text with invented diagnostic rows, ending
// within respRowSlack bytes below target. Fields repeat and values vary, so the
// payload deflates like retained output rather than repeating text.
func respRows(rng *respRNG, target int) string {
	var b strings.Builder
	if target > 512 {
		b.Grow(target + respRowSlack)
	}
	seq := 1 + rng.n(4096)
	for target-b.Len() > respRowSlack {
		seq = respRow(&b, rng, seq)
	}
	for target-b.Len() > 26 {
		fmt.Fprintf(&b, "seq=%d ok=%s k=%d\n", seq, respBool(rng), 1+rng.n(97))
		seq++
	}
	return b.String()
}

func respRow(b *strings.Builder, rng *respRNG, seq int) int {
	fmt.Fprintf(b, "seq=%d span=%08x lane=%d ok=%s wait_ms=%d.%02d bytes=%d note=%s\n",
		seq, rng.next()&0xffffffff, rng.n(64), respBool(rng), rng.n(9000), rng.n(100),
		1+rng.n(1<<20), respNotes[rng.n(len(respNotes))])
	return seq + 1
}

func respBool(rng *respRNG) string {
	return []string{"true", "true", "true", "false"}[rng.next()&3]
}

func respHex(rng *respRNG) string { return fmt.Sprintf("%08x", rng.next()&0xffffffff) }

// respThought fills one reasoning block with invented working notes, ending
// within ~64 bytes below target.
func respThought(rng *respRNG, target int) string {
	var b strings.Builder
	for target-b.Len() > 170 {
		fmt.Fprintf(&b, "Lane %s page %d/%d settled in %d.%02d ms with %d ids left; cursor %s held and %d rows were %s.\n",
			respNotes[rng.n(len(respNotes))], 1+rng.n(40), 40+rng.n(60), rng.n(9000), rng.n(100),
			rng.n(5000), respHex(rng), rng.n(200), respNotes[rng.n(len(respNotes))])
	}
	for target-b.Len() > 64 {
		fmt.Fprintf(&b, "Page %d/%d took %d ms; %d ids remain.\n", 1+rng.n(32), 32+rng.n(8), rng.n(900), rng.n(300))
	}
	return b.String()
}

var respTools = []string{"jobsList", "exec", "usageSummary", "readWorkerRoster",
	"reviewPublish", "jobsOutput", "readChildResultObservation"}

var respActions = map[string]string{"reviewPublish": "review", "exec": "run"}

func respToolName(i, p int) string { return respTools[(i+p)%len(respTools)] }

func respAction(name string) string {
	if action, ok := respActions[name]; ok {
		return action
	}
	return "read"
}

// respArguments returns invented tool arguments for one call. The list-shaped
// shapes grow toward target; the small ones stay small the way real calls are,
// and the result mix absorbs the difference.
func respArguments(rng *respRNG, name string, i, p, target int) json.RawMessage {
	switch name {
	case "reviewPublish":
		return respGrow(rng, target, 48, func(n int) any {
			return map[string]any{"intent": "Propose the " + respNotes[rng.n(len(respNotes))] + " fix for review",
				"paths": respPaths(rng, n)}
		})
	case "exec":
		return respGrow(rng, target, 26, func(n int) any {
			return map[string]any{"command": "go", "args": respGoArgs(rng, n),
				"workdir": respDirs[rng.n(len(respDirs))], "timeout_seconds": 60 * (1 + rng.n(10))}
		})
	case "jobsList":
		return respMarshal(map[string]any{"limit": 100, "state": "unfinished",
			"cursor": respHex(rng), "ascending": p%2 == 0})
	case "jobsOutput":
		return respMarshal(map[string]any{"run_id": id(100000 + i%1000), "task_id": id(200000 + p),
			"cursor": rng.n(1 << 20), "max_bytes": 1 << 16})
	case "usageSummary":
		return respMarshal(map[string]any{"calendar_date": "today", "calendar_timezone": "UTC",
			"filter": map[string]string{}, "limit": 25})
	case "readWorkerRoster":
		return respMarshal(map[string]any{"cursor": respHex(rng), "limit": 100})
	}
	return respMarshal(map[string]any{"result_id": id(20000 + i%1578),
		"include_run": true, "include_response": p%2 == 0})
}

// respGrow builds a list-shaped argument object at the estimated item count,
// then at most twice more, so arguments land near target without marshalling a
// growing payload repeatedly.
func respGrow(rng *respRNG, target, per int, build func(n int) any) json.RawMessage {
	n := 1
	if per > 0 && target > 2*per {
		n = min(target/per, respMaxItems)
	}
	raw := respMarshal(build(n))
	if len(raw) < target-per/2 && n < respMaxItems {
		raw = respMarshal(build(n + 1))
	} else if len(raw) > target+per && n > 2 {
		raw = respMarshal(build(n/2 + 1))
	}
	return raw
}

func respMarshal(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("ramseed: marshal synthetic content: %v", err))
	}
	return raw
}

func respPaths(rng *respRNG, n int) []string {
	out := make([]string, 0, n)
	for k := 0; k < n; k++ {
		out = append(out, respDirs[rng.n(len(respDirs))]+"/"+respFiles[rng.n(len(respFiles))])
	}
	return out
}

func respGoArgs(rng *respRNG, n int) []string {
	out := make([]string, 0, n)
	for k := 0; k < n; k++ {
		out = append(out, respGoParts[rng.n(len(respGoParts))])
	}
	return out
}

var respNotes = []string{"admit", "replay", "settle", "drain", "prune", "flush", "rotate",
	"compact", "index", "deliver", "observe", "cancel", "retry", "resume", "sample",
	"capture", "roster", "usage"}

var respDirs = []string{"internal/conversation", "internal/jobfiles", "internal/seam",
	"internal/childreport", "frontend/src/bridge", "cmd/gormlin", "tools/ramseed",
	"internal/bridge"}

var respFiles = []string{"child_admission_tx.go", "child_result_read.go",
	"child_capture_settlement.go", "active_set_file.go", "usage_query.go",
	"worker_roster.go", "jobs_output.go", "dispatch_journal.go",
	"content_block_types.go", "messages.go", "review.go", "ramWitness.ts",
	"client.ts", "boot.go", "transcript.go", "main.go"}

var respGoParts = []string{"test", "-count=1", "-run", "-v", "./internal/conversation",
	"./internal/childreport", "./tools/ramseed", "TestChildAdmissionSettles",
	"TestUsageSummaryReplay", "TestChildResultRead", "TestWorkerRosterWalk",
	"gofmt", "-l"}
