package fs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestOutsideRecursiveDeleteBindsEveryEntryAndRefusesAChangedTree(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	target := filepath.Join(dir, "outside")
	for _, p := range []string{project, target} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	first := filepath.Join(target, "first")
	second := filepath.Join(target, "second")
	if err := os.WriteFile(first, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := planDelete(context.Background(), project, target, true)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.close()
	if !plan.external {
		t.Fatal("outside delete does not require approval")
	}
	if got, want := plan.effect(), (toolperm.ExactEffect{Kind: toolperm.ExactDelete, Paths: []string{filepath.Join(plan.parent, "outside"), filepath.Join(plan.parent, "outside", "first")}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("effect = %+v", got)
	}
	if err := os.WriteFile(second, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := plan.execute(context.Background(), false); err == nil {
		t.Fatal("approved delete accepted a changed effect")
	}
	for _, p := range []string{first, second} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDeleteResolvesAncestorButDoesNotFollowLeafLink(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	outside := filepath.Join(dir, "outside")
	for _, p := range []string{project, outside} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	aliased := filepath.Join(project, "outside-link")
	if err := os.Symlink(outside, aliased); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	payload := filepath.Join(outside, "payload")
	if err := os.WriteFile(payload, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := planDelete(context.Background(), project, filepath.Join(aliased, "payload"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer out.close()
	if !out.external || !reflect.DeepEqual(out.effect().Paths, []string{filepath.Join(out.parent, "payload")}) {
		t.Fatalf("target = %+v", out.effect())
	}
	link, err := planDelete(context.Background(), project, aliased, false)
	if err != nil {
		t.Fatal(err)
	}
	defer link.close()
	if link.external {
		t.Fatal("unlinking a project entry does not delete its external target")
	}
	if _, err := link.execute(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(payload); err != nil {
		t.Fatal(err)
	}
}

func TestOutsideDeleteMakesNoChangeBeforeApprovalAndUsesExactPaths(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	canonical, err := filepath.EvalSymlinks(base)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(base, "outside")
	if err := os.Mkdir(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	origin := workspace.WithRoot(context.Background(), workspace.Root{Path: project})
	if _, err := Delete(origin, map[string]any{"path": target}); err == nil {
		t.Fatal("delete bypassed approval")
	}
	denied := errors.New("operator denied this delete")
	checks := 0
	approve := func(result error) context.Context {
		return tools.WithExactApproval(origin, func(ctx context.Context, effect toolperm.ExactEffect, check func(context.Context) error) error {
			checks++
			if effect.Kind != toolperm.ExactDelete || !reflect.DeepEqual(effect.Paths, []string{filepath.Join(canonical, "outside")}) {
				t.Fatalf("effect = %+v", effect)
			}
			if have, err := os.ReadFile(target); err != nil || string(have) != "untouched" {
				t.Fatalf("before approval, file = %q, %v", have, err)
			}
			if result != nil {
				return result
			}
			return check(ctx)
		})
	}
	if _, err := Delete(approve(denied), map[string]any{"path": target}); !errors.Is(err, denied) {
		t.Fatalf("deny error = %v", err)
	}
	if _, err := Delete(approve(nil), map[string]any{"path": target}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) || checks != 2 {
		t.Fatalf("post-approval stat = %v, checks = %d", err, checks)
	}
}

func TestProjectDeleteDoesNotNeedExactApproval(t *testing.T) {
	project := t.TempDir()
	inside := filepath.Join(project, "inside")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inside, "keep-until-deleted"), []byte("project data"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: project})
	ctx = tools.WithExactApproval(ctx, func(context.Context, toolperm.ExactEffect, func(context.Context) error) error {
		t.Fatal("a project-local delete should not prompt")
		return nil
	})
	if _, err := Delete(ctx, map[string]any{"path": "inside", "recursive": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory was not deleted: %v", err)
	}
}
