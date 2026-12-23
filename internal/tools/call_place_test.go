package tools_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	fstools "github.com/jeffpierce/gormlin/internal/tools/fs"
)

// A move and a copy name two paths, and a rule on either decides them.
func TestARuleOnEitherPathOfAMoveIsAsked(t *testing.T) {
	const source, destination = "from/s.txt", "a/new.txt"
	for _, ruled := range []string{source, "from", destination, "a"} {
		for _, level := range []seam.PermissionLevel{seam.PermissionDeny, seam.PermissionAsk} {
			for _, copied := range []bool{false, true} {
				for _, overwrite := range []bool{false, true} {
					what := fmt.Sprintf("%s on %s copy=%t overwrite=%t", level, ruled, copied, overwrite)
					f := newDecidedFixture(t)
					f.tier = seam.PermissionTierFull
					if overwrite {
						writeFixtureFile(t, f.at(destination), "old")
					}
					f.rule("fs.move", f.at(ruled), level)
					result := f.call("fs", map[string]any{"action": "move", "source": source, "destination": destination, "copy": copied, "overwrite": overwrite})
					if level == seam.PermissionAsk && (f.asked != 1 || result.IsError) {
						t.Errorf("%s: asked %d times: %s", what, f.asked, result.Content)
					}
					if level == seam.PermissionDeny {
						if _, err := os.Stat(f.at(source)); !result.IsError || err != nil {
							t.Errorf("%s: %v %s", what, err, result.Content)
						}
					}
				}
			}
		}
	}
}

// What the rules are matched with is the recorded place of every path, and a
// tool that asks for one gets the same.
func TestEveryPathOfACallHasItsRecordedPlace(t *testing.T) {
	for _, test := range []struct {
		args  map[string]any
		paths []string
	}{
		{map[string]any{"action": "read", "path": "from/way/y.txt"}, []string{"a/d/y.txt"}},
		{map[string]any{"action": "write", "path": "from/way/p/q/new.txt", "content": ""}, []string{"a/d/p/q/new.txt"}},
		{map[string]any{"action": "edit", "path": "a/x.txt"}, []string{"a/x.txt"}},
		{map[string]any{"action": "delete", "path": "a/x.txt"}, []string{"a/x.txt"}},
		{map[string]any{"action": "move", "source": "from/s.txt", "destination": "from/way/new.txt"}, []string{"from/s.txt", "a/d/new.txt"}},
	} {
		f := placeFixture(t, seam.PermissionTierFull)
		var scopes []string
		f.registry.SetPermissions(scopeSpy{f.authority, &scopes}, nil)
		f.registry.RegisterRich(fstools.FamilyDefinition(), func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
			for i, key := range []string{"path", "source", "destination"} {
				raw, ok := test.args[key].(string)
				if !ok {
					continue
				}
				place := tools.CallPlaceOf(ctx, f.at(raw))
				if place == nil {
					t.Errorf("%v: no place for %s", test.args, raw)
					continue
				}
				want := f.at(test.paths[max(0, i-1)])
				if place.Path != want {
					t.Errorf("%v: %s is at %s, want %s", test.args, raw, place.Path, want)
				}
				info, _ := os.Stat(want)
				if (info == nil) != (place.Info == nil) || info != nil && !os.SameFile(info, place.Info) {
					t.Errorf("%v: %s: %v, want %v", test.args, raw, place.Info, info)
				}
				folder, err := os.Stat(place.Folder)
				if err != nil || !os.SameFile(folder, place.FolderInfo) || !strings.HasPrefix(want, place.Folder) {
					t.Errorf("%v: %s: folder %s %v", test.args, raw, place.Folder, err)
				}
			}
			return tools.TextResult("looked"), nil
		})
		if result := f.call("fs", test.args); result.IsError {
			t.Fatal(result.Content)
		}
		want := []string{}
		for _, path := range test.paths {
			want = append(want, "path:"+f.at(path))
		}
		if fmt.Sprint(scopes) != fmt.Sprint(want) {
			t.Errorf("%v: matched with %v, want %v", test.args, scopes, want)
		}
	}
}

type scopeSpy struct {
	askingRules
	first *[]string // the scopes of the first decision
}

func (s scopeSpy) Evaluate(req toolperm.Request) toolperm.Verdict {
	if *s.first == nil {
		*s.first = append([]string{}, req.Scopes...)
	}
	return s.askingRules.Evaluate(req)
}

// A delete is still checked again right before it, by where its path leads then.
func TestDeleteIsCheckedAgainWhereItsPathLeads(t *testing.T) {
	f := placeFixture(t, seam.PermissionTierFull)
	f.rule("fs.delete", f.at("a"), seam.PermissionAsk)
	f.duringAsk = func() { f.relink("a/d", "other/d") }
	result := f.call("fs", map[string]any{"action": "delete", "path": "a/d/y.txt"})
	if _, err := os.Stat(f.at("other/d/y.txt")); err != nil || !result.IsError {
		t.Errorf("%v: %s", err, result.Content)
	}
}

// The artifact tool reads a file by the fs.read rules, and only the file they
// decided about.
func TestArtifactSourceIsTheFileThatWasDecided(t *testing.T) {
	for _, swapped := range []bool{false, true} {
		f := placeFixture(t, seam.PermissionTierFull)
		f.registry.RegisterRich(tools.ToolDefinition{Name: "artifact", InputSchema: []byte(`{"type":"object"}`)}, func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
			path := f.at("a/d/y.txt")
			if err := tools.ExecutionContextFrom(ctx).AuthorizeAction(ctx, "fs", "read", map[string]any{"path": path}); err != nil {
				return tools.ToolResult{}, err
			}
			if swapped {
				f.relink("a/d", "other/d")
			}
			file, err := fstools.OpenRead(ctx, "read", path)
			if err != nil {
				return tools.ToolResult{}, err
			}
			defer file.Close()
			body, err := io.ReadAll(file)
			return tools.TextResult(string(body)), err
		})
		result := f.call("artifact", map[string]any{"action": "create", "path": "a/d/y.txt"})
		if swapped {
			f.requireReplaced("artifact", result)
		} else if result.Content != "decided inside" {
			t.Error(result.Content)
		}
	}
}

// BenchmarkReadRules reads one small file in Full:
//
//	go test ./internal/tools -run '^$' -bench ReadRules -count 5
func BenchmarkReadRules(b *testing.B) {
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.DiscardHandler))
	b.Cleanup(func() { slog.SetDefault(previous) })
	for _, count := range []int{0, 1, 20} {
		b.Run(fmt.Sprintf("rules=%d", count), func(b *testing.B) {
			f := newDecidedFixture(b)
			f.tier, f.rules = seam.PermissionTierFull, nil
			for i := range count {
				path := f.at(fmt.Sprintf("shut%d", i))
				f.must(os.MkdirAll(path, 0o755))
				f.rule("fs", path, seam.PermissionDeny)
			}
			for b.Loop() {
				if result := f.read("a/d/y.txt"); result.IsError {
					b.Fatal(result.Content)
				}
			}
		})
	}
}
