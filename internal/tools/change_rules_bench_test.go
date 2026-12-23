package tools_test

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
)

func approveAll(ctx context.Context, _ toolperm.ExactEffect, recheck func(context.Context) error) error {
	return recheck(ctx)
}

// BenchmarkChangeRules makes one change to a small file in Full:
//
//	go test ./internal/tools -run '^$' -bench ChangeRules -count 5
func BenchmarkChangeRules(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(previous) })
	edits := []any{map[string]any{"search": "inside", "replace": "inside"}}
	for _, action := range []struct {
		name string
		args map[string]any
	}{
		{"write", map[string]any{"action": "write", "path": "a/x.txt", "content": "inside"}},
		{"edit", map[string]any{"action": "edit", "path": "a/x.txt", "edits": edits}},
		{"move", map[string]any{"action": "move", "source": "a/x.txt", "destination": "from/n.txt"}},
		{"delete", map[string]any{"action": "delete", "path": "a/x.txt"}},
		{"delete folder", map[string]any{"action": "delete", "path": "a", "recursive": true}},
	} {
		for _, count := range []int{0, 1, 20} {
			b.Run(fmt.Sprintf("%s/rules=%d", action.name, count), func(b *testing.B) {
				f := newDecidedFixture(b)
				f.tier, f.rules = seam.PermissionTierFull, nil
				for i := range count {
					path := f.at(fmt.Sprintf("shut%d", i))
					f.must(os.MkdirAll(path, 0o755))
					f.rule("fs", path, seam.PermissionDeny)
				}
				for range b.N {
					b.StopTimer()
					_ = os.Remove(f.at("from/n.txt"))
					writeFixtureFile(b, f.at("a/x.txt"), "decided inside")
					b.StartTimer()
					if result := f.call("fs", action.args); result.IsError {
						b.Fatal(result.Content)
					}
				}
			})
		}
	}
}
