package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The primary checkout is the first porcelain row; it is never a registration.
func TestPrimaryCheckoutIsNotARegistration(t *testing.T) {
	base, wt, _, _ := workerTree(t)
	ctx := context.Background()
	if _, found, err := RegistrationAt(ctx, quietLog(), base.Repo, base.Repo); found || causeType(err) != "worktree_primary_checkout" {
		t.Fatalf("primary checkout: found=%v err=%v", found, err)
	}
	got, found, err := RegistrationAt(ctx, quietLog(), base.Repo, wt.Path)
	if err != nil || !found || got.Branch != wt.Branch {
		t.Fatalf("linked checkout: %+v found=%v err=%v", got, found, err)
	}
	// Asking from inside the linked checkout names the same table.
	if _, found, err = RegistrationAt(ctx, quietLog(), wt.Path, wt.Path); err != nil || !found {
		t.Fatalf("linked checkout asked from itself: found=%v err=%v", found, err)
	}
}

func TestOwnsLinkedCheckoutNeedsItsOwnBackPointer(t *testing.T) {
	base, wt, _, _ := workerTree(t)
	ctx := context.Background()
	if owned, reason, err := OwnsLinkedCheckout(ctx, quietLog(), base.Repo, wt.Path); err != nil || !owned {
		t.Fatalf("real linked checkout: owned=%v reason=%q err=%v", owned, reason, err)
	}
	if owned, reason, err := OwnsLinkedCheckout(ctx, quietLog(), base.Repo, base.Repo); err != nil || owned || reason != "dot_git_not_a_linked_checkout_pointer" {
		t.Fatalf("primary checkout: owned=%v reason=%q err=%v", owned, reason, err)
	}
	// A second checkout whose .git is copied from the first points at the
	// first's admin folder, whose back-pointer names the first.
	other := filepath.Join(t.TempDir(), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(wt.Path, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(other, ".git"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if owned, reason, err := OwnsLinkedCheckout(ctx, quietLog(), base.Repo, other); err != nil || owned || reason != "gitdir_back_pointer_names_other_checkout" {
		t.Fatalf("copied pointer: owned=%v reason=%q err=%v", owned, reason, err)
	}
	if err = os.WriteFile(filepath.Join(other, ".git"), []byte("gitdir: "+filepath.ToSlash(filepath.Join(base.Repo, ".git"))+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if owned, reason, err := OwnsLinkedCheckout(ctx, quietLog(), base.Repo, other); err != nil || owned || !strings.HasPrefix(reason, "gitdir_outside_repository_worktrees") {
		t.Fatalf("pointer at primary repository: owned=%v reason=%q err=%v", owned, reason, err)
	}
}

func TestPathWithinFollowsPlatformCase(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Root")
	inside := filepath.Join(root, "child", "deep")
	if !PathWithin(root, inside) || !PathWithin(root, root) || PathWithin(root, root+"-sibling") || PathWithin(filepath.Join(root, "child"), root) {
		t.Fatal("containment is wrong")
	}
	if folded := strings.ToUpper(inside); PathWithin(root, folded) != (runtime.GOOS == "windows") {
		t.Fatalf("case handling wrong on %s", runtime.GOOS)
	}
}
