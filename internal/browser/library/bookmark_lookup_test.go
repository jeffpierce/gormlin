package library_test

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
)

// Bookmarking a page that is already bookmarked keeps the bookmark, both for a
// bookmark older than the loaded page of 100 and for an address with '&'
// (stored JSON writes it as &, which a raw-address search never found).
func TestBookmarkingABookmarkedPageKeepsIt(t *testing.T) {
	ctx := context.Background()
	p, err := palace.Open(ctx, t.TempDir(), "prime", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	s := library.NewStore(h, p)
	oldest := "https://video.example/watch?v=abc&t=10"
	if _, added, err := s.AddBookmark(ctx, oldest, "Video"); err != nil || !added {
		t.Fatal(added, err)
	}
	for i := 0; i < 100; i++ {
		if _, _, err := s.AddBookmark(ctx, fmt.Sprintf("https://a.example/%d", i), ""); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := s.Load(ctx)
	if err != nil || !snap.BookmarksTruncated {
		t.Fatal("the oldest bookmark must be outside the loaded page", snap.BookmarksTruncated, err)
	}
	for _, m := range snap.Bookmarks {
		if m.URL == oldest {
			t.Fatal("the oldest bookmark must be outside the loaded page")
		}
	}
	if on, err := s.IsBookmarked(ctx, oldest); err != nil || !on {
		t.Fatal("a bookmark outside the loaded page reads as bookmarked", on, err)
	}
	if _, added, err := s.AddBookmark(ctx, oldest, "Video"); err != nil || added {
		t.Fatal("bookmarking a bookmarked page keeps it", added, err)
	}
	if on, err := s.IsBookmarked(ctx, oldest); err != nil || !on {
		t.Fatal("the kept bookmark is still there", on, err)
	}
	if _, err := s.RemoveBookmark(ctx, oldest); err != nil {
		t.Fatal(err)
	}
	if on, err := s.IsBookmarked(ctx, oldest); err != nil || on {
		t.Fatal("removed by name, the bookmark is gone", on, err)
	}
}
