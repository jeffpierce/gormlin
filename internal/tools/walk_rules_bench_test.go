package tools_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BenchmarkWalkRules lists and searches a tree of 50,000 files in 500 folders:
//
//	go test ./internal/tools -run '^$' -bench WalkRules/full -benchtime 5x -count 3
//
// In Project mode a search of this tree reaches its 60 s limit; files/op says
// how many files it got to.
func BenchmarkWalkRules(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(previous) })
	base := b.TempDir()
	for folder := range 500 {
		dir := filepath.Join(base, fmt.Sprintf("g%02d", folder/20), fmt.Sprintf("d%03d", folder))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			b.Fatal(err)
		}
		for file := range 100 {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", file)), []byte("some text\n"), 0o600); err != nil {
				b.Fatal(err)
			}
		}
	}
	// 14 empty folders and 6 single files, so the walk still does all its work.
	var rules []seam.PermissionRule
	for i := range 20 {
		path := filepath.Join(base, fmt.Sprintf("g%02d", i), fmt.Sprintf("empty%d", i))
		if i >= 14 {
			path = filepath.Join(base, fmt.Sprintf("g%02d", i), fmt.Sprintf("d%03d", i*20), "f050.txt")
		} else if err := os.MkdirAll(path, 0o755); err != nil {
			b.Fatal(err)
		}
		rules = append(rules, seam.PermissionRule{Subject: "fs", Agent: "*", Scope: "path:" + path, Level: seam.PermissionDeny})
	}
	for _, tier := range []seam.PermissionTier{seam.PermissionTierFull, seam.PermissionTierProject} {
		for _, action := range []string{"list", "search"} {
			for _, count := range []int{0, 20} {
				b.Run(fmt.Sprintf("%s/%s/rules=%d", tier, action, count), func(b *testing.B) {
					f := newDecidedFixture(b)
					f.project, f.tier, f.rules = base, tier, rules[:count]
					args := map[string]any{"action": action, "pattern": "*.txt"}
					if action == "search" {
						args["pattern"] = "no such text"
					}
					files := 0
					for b.Loop() {
						result := f.call("fs", args)
						var got struct{ Examined int }
						if err := json.Unmarshal([]byte(result.Content), &got); err != nil || result.IsError {
							b.Fatal(result.Content)
						}
						files += got.Examined
					}
					b.ReportMetric(float64(files)/float64(b.N), "files/op")
				})
			}
		}
	}
}
