package tools_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// BenchmarkDeleteFolder deletes a folder of 50,000 files in 500 folders; the
// time to make it is not counted:
//
//	go test ./internal/tools -run '^$' -bench DeleteFolder -benchtime 3x
//
// The rules lie beside the folder, so that it goes. With names=2 one is about a
// file with a second name, and every entry is looked at.
func BenchmarkDeleteFolder(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(previous) })
	for _, tier := range []seam.PermissionTier{seam.PermissionTierFull, seam.PermissionTierProject} {
		for _, mode := range []struct{ rules, names int }{{0, 1}, {20, 1}, {20, 2}} {
			b.Run(fmt.Sprintf("%s/rules=%d/names=%d", tier, mode.rules, mode.names), func(b *testing.B) {
				f := newDecidedFixture(b)
				f.tier, f.rules = tier, nil
				for i := range mode.rules {
					path := f.at(fmt.Sprintf("kept/g%02d/f.txt", i))
					writeFixtureFile(b, path, "kept")
					if i%2 == 0 {
						path = filepath.Dir(path)
					}
					f.rule("fs", path, seam.PermissionDeny)
				}
				if mode.names > 1 {
					if err := os.Link(f.at("kept/g01/f.txt"), f.at("kept/second.txt")); err != nil {
						b.Fatal(err)
					}
				}
				for range b.N {
					b.StopTimer()
					for folder := range 500 {
						dir := f.at(fmt.Sprintf("big/g%02d/d%03d", folder/20, folder))
						if err := os.MkdirAll(dir, 0o755); err != nil {
							b.Fatal(err)
						}
						for file := range 100 {
							if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%03d.txt", file)), []byte("some text\n"), 0o600); err != nil {
								b.Fatal(err)
							}
						}
					}
					b.StartTimer()
					if result := f.call("fs", map[string]any{"action": "delete", "path": "big", "recursive": true}); result.IsError {
						b.Fatal(result.Content)
					}
				}
			})
		}
	}
}
