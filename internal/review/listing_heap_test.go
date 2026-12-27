package review

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// listingFiller is how many filler entries a synthetic tree listing holds:
// about 4.8 MB of them, several MiB as the measurement asks, naming objects no
// repository holds.
const listingFiller = 60000

// treeListing prints what git ls-tree -r -z prints: one entry per file, a mode,
// a kind, an object id and a path joined by spaces and a tab, each ended by
// NUL. Only path is ever selected from the result, so a filler id is never
// looked up.
func treeListing(path, oid string, filler int) []byte {
	listing := make([]byte, 0, (filler+1)*80)
	added := func(mode, kind, entryOID, entryPath string) {
		listing = append(listing, mode...)
		listing = append(listing, ' ')
		listing = append(listing, kind...)
		listing = append(listing, ' ')
		listing = append(listing, entryOID...)
		listing = append(listing, '\t')
		listing = append(listing, entryPath...)
		listing = append(listing, 0)
	}
	added("100644", "blob", oid, path)
	for i := range filler {
		added("100644", "blob", fmt.Sprintf("%040x", i+1), fmt.Sprintf("filler%05d/notes%05d.txt", i, i))
	}
	return listing
}

// listingImage parses a listing as treeEntries does, reads path's content as
// images does, and returns the image with the listing's size. The listing and
// the entries parsed from it are gone when it returns, so what a caller keeps
// from the image is all that stays alive.
func listingImage(t *testing.T, ctx context.Context, root, path, oid string, filler int) (FileImage, int) {
	t.Helper()
	listing := treeListing(path, oid, filler)
	entries, err := parseEntries(listing, func(fields []string) gitEntry {
		return gitEntry{fields[0], fields[1], fields[2]}
	})
	if err != nil {
		t.Fatalf("a %d-byte listing: %v", len(listing), err)
	}
	found, err := images(ctx, root, entries, []string{path})
	if err != nil {
		t.Fatalf("images of %s in a %d-byte listing: %v", path, len(listing), err)
	}
	image, ok := found[path]
	if !ok {
		t.Fatalf("images did not return %s from a %d-byte listing", path, len(listing))
	}
	return image, len(listing)
}

// checkImage is what images promises a caller for a file it kept whole or left
// in git, and nothing more.
func checkImage(t *testing.T, what string, image FileImage, content []byte, oid string, whole bool) {
	t.Helper()
	want := digest(content)
	if !image.Exists || image.Mode != "100644" {
		t.Fatalf("%s: exists %v, mode %q", what, image.Exists, image.Mode)
	}
	if image.SHA256 != want {
		t.Fatalf("%s: sha256 %s is not the file's %s", what, image.SHA256, want)
	}
	if whole {
		if image.Size != 0 || image.Blob != "" || string(image.Content) != string(content) {
			t.Fatalf("%s: kept whole, but size %d, blob %q, %d bytes of content",
				what, image.Size, image.Blob, len(image.Content))
		}
		return
	}
	if image.Size != int64(len(content)) || image.Blob != oid || image.Content != nil {
		t.Fatalf("%s: kept in git, but size %d of %d, blob %q of %s, %d bytes of content",
			what, image.Size, len(content), image.Blob, oid, len(image.Content))
	}
}

// TestReviewListingHeap measures what one retained FileImage keeps alive after
// the real parseEntries and images have read a tree listing of several MiB,
// once for a file kept whole and once for one kept in git. It is a scratch
// measurement, not a gate: it logs the listing's size and the signed retained
// heap of each case, and fails only when the fixture or the image's mode,
// content, size or digest is wrong. Run it with -v to read the numbers.
func TestReviewListingHeap(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, home := filepath.Join(base, "repo"), filepath.Join(base, "home")
	for _, dir := range []string{root, home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The fixture's git reads no configuration of the person running it.
	hostgittest.Isolate(t, home)
	git := func(args ...string) string {
		t.Helper()
		out, err := gitFixture(ctx, root, args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	git("init", "--quiet")
	git("config", "core.autocrlf", "false")

	small := []byte("one small file\n")
	large := make([]byte, MaxFileBytes+4096)
	for i := range large {
		large[i] = byte('a' + i%26)
	}
	for name, content := range map[string][]byte{"small.txt": small, "large.bin": large} {
		if err := os.WriteFile(filepath.Join(root, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Only these two files are staged, and only their ids are looked up: the
	// fixture holds no object the listing can borrow content from.
	git("add", "--", "small.txt", "large.bin")
	ids := map[string]string{
		"small.txt": git("rev-parse", ":small.txt"),
		"large.bin": git("rev-parse", ":large.bin"),
	}
	for name, id := range ids {
		if len(id) < 40 {
			t.Fatalf("fixture object id for %s is %q, not git's", name, id)
		}
	}

	t.Run("small", func(t *testing.T) {
		before := liveHeap()
		image, listing := listingImage(t, ctx, root, "small.txt", ids["small.txt"], listingFiller)
		retained := liveHeap() - before
		runtime.KeepAlive(image)
		checkImage(t, "small.txt", image, small, "", true)
		t.Logf("review listing heap: case=small file=small.txt listing_bytes=%d filler_entries=%d retained_bytes=%+d mode=%s size=%d blob=%q content_bytes=%d",
			listing, listingFiller, retained, image.Mode, image.Size, image.Blob, len(image.Content))
	})
	t.Run("oversized", func(t *testing.T) {
		before := liveHeap()
		image, listing := listingImage(t, ctx, root, "large.bin", ids["large.bin"], listingFiller)
		retained := liveHeap() - before
		runtime.KeepAlive(image)
		checkImage(t, "large.bin", image, large, ids["large.bin"], false)
		t.Logf("review listing heap: case=oversized file=large.bin listing_bytes=%d filler_entries=%d retained_bytes=%+d mode=%s size=%d blob=%q content_bytes=%d",
			listing, listingFiller, retained, image.Mode, image.Size, image.Blob, len(image.Content))
	})
}
