// Command ramseed writes a deterministic, invented data root for the hosted
// Windows RAM pilot. It is disposable tooling, never part of the product: one
// absolute new root path in, a full synthetic profile out, and no marker file
// that would make the first real start rebuild its active set.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostprocess"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

const (
	// principal is the invented operator id every seeded record names.
	principal = "00000000000000000000000000000001"
	// parent is the invented parent conversation the seeded child jobs report to.
	parent = "00000000000000000000000000000002"
)

// seedSettings is exactly the one section the pilot needs before the first
// start: conversation's "principal" section (internal/conversation/principal.go).
type seedSettings struct {
	Principal seedPrincipalID `json:"principal"`
}

type seedPrincipalID struct {
	ID string `json:"id"`
}

// seedActiveSet mirrors jobfiles.activeSetDoc (version 2, envelope-only jobs).
type seedActiveSet struct {
	Version int            `json:"version"`
	SavedAt time.Time      `json:"saved_at"`
	Jobs    []jobfiles.Job `json:"jobs"`
}

func main() {
	if len(os.Args) != 2 {
		panic("ramseed: usage: ramseed <absolute-new-root>")
	}
	root := os.Args[1]
	if !filepath.IsAbs(root) {
		panic("ramseed: root must be an absolute path: " + root)
	}
	now := time.Now().UTC()
	// A run started just before UTC midnight would drift into another "today"
	// halfway through; the pilot needs one stable calendar day.
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(24 * time.Hour)
	if midnight.Sub(now) < 80*time.Minute {
		panic("ramseed: UTC midnight is under 80 minutes away; refusing to seed across a day boundary")
	}
	if _, err := os.Lstat(root); err == nil {
		panic("ramseed: root already exists: " + root)
	} else if !errors.Is(err, os.ErrNotExist) {
		panic("ramseed: root check: " + err.Error())
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		panic("ramseed: create root: " + err.Error())
	}
	identity, err := hostprocess.Current(context.Background())
	if err != nil {
		panic("ramseed: machine identity: " + err.Error())
	}
	machine := string(identity.MachineID)

	settingsBytes := save(root, "settings.json", seedSettings{Principal: seedPrincipalID{ID: principal}})
	headers := seedChildren(root, now)
	seedCommands(root, now, machine)
	seedUsage(root, now)
	activeBytes := save(root, "jobs-index/active.json", seedActiveSet{Version: 2, SavedAt: now, Jobs: headers})

	fmt.Printf("ramseed root=%s utc_date=%s settings_bytes=%d active_jobs=%d active_bytes=%d\n",
		root, now.Format("2006-01-02"), settingsBytes, len(headers), activeBytes)
}

// id renders n as the 32 lowercase hex characters the seeded records use.
func id(n int) string {
	if n < 0 {
		panic("ramseed: negative id")
	}
	return fmt.Sprintf("%032x", uint64(n))
}

// save marshals v, creates rel's folders under root, writes rel, and reports
// the bytes written. A failure is loud: a half-seeded root is useless.
func save(root, rel string, v any) int {
	data, err := json.Marshal(v)
	if err != nil {
		panic("ramseed: marshal " + rel + ": " + err.Error())
	}
	name := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		panic("ramseed: create folder for " + rel + ": " + err.Error())
	}
	if err := os.WriteFile(name, data, 0o600); err != nil {
		panic("ramseed: write " + rel + ": " + err.Error())
	}
	return len(data)
}

// sizes returns n file sizes, rank 1..n ascending. deciles are the eleven
// sizes at ranks 0%,10%,...100%; ranks are linearly interpolated between
// neighbouring deciles, except in the last decile, which is skewed (frac^k):
// most ranks sit just above p90 and a sparse tail reaches the maximum. k is
// solved so the curve sums to total, which keeps every decile where the
// contract put it; a final scale and cumulative rounding make the sum exact
// and keep the sizes non-decreasing, with no padding of small files.
func sizes(n, total int, deciles [11]int) []int {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []int{total}
	}
	raw := make([]float64, n)
	span := float64(n - 1)
	curve := func(k float64) float64 {
		var sum float64
		for i := range raw {
			pos := float64(i) / span * 10
			lo := min(int(pos), 9)
			frac := pos - float64(lo)
			if lo == 9 {
				frac = math.Pow(frac, k)
			}
			raw[i] = max(float64(deciles[lo])+frac*float64(deciles[lo+1]-deciles[lo]), 1)
			sum += raw[i]
		}
		return sum
	}
	k := 1.0
	if curve(1) > float64(total) {
		low, high := 1.0, 64.0
		for iter := 0; iter < 60; iter++ {
			if mid := (low + high) / 2; curve(mid) > float64(total) {
				low = mid
			} else {
				high = mid
			}
		}
		k = high
	}
	scale := float64(total) / curve(k)
	out := make([]int, n)
	prev := 0
	var prefix float64
	for i, v := range raw {
		prefix += v
		cum := max(int(math.Round(prefix*scale)), prev)
		out[i] = cum - prev
		prev = cum
	}
	if diff := total - prev; diff != 0 {
		out[n-1] += diff
	}
	return out
}
