package fs

import "sort"

// Omissions is the fs family's contract for reporting WHAT AN ACTION DID NOT
// SEE. Every enumerating action reports one, so a caller can distinguish
// "nothing matched" from "the action did not inspect everything in scope".
//
// Before 2026-08-27 this family had six ways to silently omit a file and
// exactly one of them said so out loud. The last one was right, and its author
// wrote down why: a search that silently omits files lets a caller conclude
// "X is not present" when X was sitting in a skipped blob -- a manufactured
// false absence, and absence is the least checkable claim a caller can make.
// This type applies that rule to every omission path in one shape.
//
// THE MEASURED COST OF NOT HAVING IT. On 2026-08-26 a 46 MB application log
// was searched for a string it demonstrably contained. The result was
// matches:0, binary_skipped:0, no error, 36 milliseconds -- indistinguishable
// from a true negative. The file had been skipped by the size cap. Only a
// PowerShell control run in the same breath caught it. An agent restricted to
// this tool had no control to run.
type Omissions struct {
	// Examined is the denominator: files the action actually opened and
	// inspected. Zero over zero is not a pass.
	Examined   int
	TooLarge   int
	Binary     int
	Unreadable int
	Denied     int
	Ignored    int
	// Truncated means the action stopped at Limit rather than finishing.
	Truncated bool
	Limit     int
	// IgnoredMatches are (bounded) names of gitignored files that matched the
	// caller's pattern and were therefore withheld; IgnoredMatchCount is the
	// full count. They make a zero result distinguishable from an absence.
	IgnoredMatches    []string
	IgnoredMatchCount int
	// Stopped is the typed reason a walk ended before finishing (deadline,
	// cancelled, files_budget, bytes_budget); empty when it ran to the end.
	// A stopped action returns what it found with complete:false.
	Stopped string
	// Samples is bounded evidence for actionable omission paths.
	Samples []string
}

const sampleCap = 10

// Skipped records one omission and, while there is room, its path. Ignored
// paths are counted but not sampled: build output should not bury useful
// omission evidence. Denied paths are counted but not sampled either: the
// name of an entry the caller may not read is not the caller's to learn.
func (o *Omissions) Skipped(kind, path string) {
	switch kind {
	case "too_large":
		o.TooLarge++
	case "binary":
		o.Binary++
	case "unreadable":
		o.Unreadable++
	case "denied":
		o.Denied++
		return
	case "ignored":
		o.Ignored++
		return
	default:
		// An unknown omission must not disappear. Unreadable is the
		// conservative bucket and, importantly, clears Complete.
		o.Unreadable++
	}
	if len(o.Samples) < sampleCap && path != "" {
		o.Samples = append(o.Samples, path)
	}
}

// Complete is true only when traversal finished and no hard omission occurred.
// Ignored deliberately does not clear it: honoring .gitignore is requested
// behavior, not a failure to look.
func (o *Omissions) Complete() bool {
	return !o.Truncated && o.Stopped == "" && o.TooLarge == 0 && o.Binary == 0 &&
		o.Unreadable == 0 && o.Denied == 0
}

// Report adds the shared receipt fields to an action result. examined and
// complete are always present. Zero-valued detail blocks stay absent so clean
// results remain small; the presence of a detail key is itself a signal.
func (o *Omissions) Report(into map[string]interface{}) {
	if into == nil {
		return
	}
	into["examined"] = o.Examined
	into["complete"] = o.Complete()

	omitted := map[string]interface{}{}
	for key, n := range map[string]int{
		"too_large":  o.TooLarge,
		"binary":     o.Binary,
		"unreadable": o.Unreadable,
		"denied":     o.Denied,
		"ignored":    o.Ignored,
	} {
		if n > 0 {
			omitted[key] = n
		}
	}
	if len(omitted) > 0 {
		into["omitted"] = omitted
	}
	if len(o.Samples) > 0 {
		sample := append([]string(nil), o.Samples...)
		sort.Strings(sample)
		into["omitted_samples"] = sample
	}
	if len(o.IgnoredMatches) > 0 {
		into["ignored_matches"] = append([]string(nil), o.IgnoredMatches...)
	}
	if o.Stopped != "" {
		into["stopped"] = o.Stopped
	}
	if o.Truncated {
		into["truncated"] = true
		into["limit"] = o.Limit
	}
}

// IgnoredMatch records one gitignored file that matched the caller's pattern.
func (o *Omissions) IgnoredMatch(name string) {
	o.IgnoredMatchCount++
	if len(o.IgnoredMatches) < sampleCap {
		o.IgnoredMatches = append(o.IgnoredMatches, name)
	}
}
