package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func main() {
	if len(os.Args) != 3 || !filepath.IsAbs(os.Args[2]) || !strings.Contains(filepath.Base(os.Args[2]), "witness") {
		log.Fatal("usage: history-fixture seed|read /absolute/witness-root")
	}
	root := os.Args[2]
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	home, err := homes.Open(root, logger)
	check(err)
	memories, err := palace.Open(ctx, filepath.Join(root, "memory"), "gormlin", logger)
	check(err)
	store := library.NewStore(home, memories)
	if os.Args[1] == "seed" {
		var visits []seam.BrowserHistoryEntry
		for _, kind := range []string{"ordinary", "secure"} {
			visits = append(visits, seam.BrowserHistoryEntry{
				ID: "legacy-" + kind, Title: "Legacy " + kind, URL: "http://localhost/" + kind,
				ObservedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
			})
		}
		check(store.SaveHistory(ctx, visits))
	} else if os.Args[1] != "read" {
		log.Fatal("expected seed or read")
	}
	visits, truncated, err := store.LoadHistory(ctx)
	check(err)
	check(memories.Close())
	if truncated {
		log.Fatal("scratch history unexpectedly truncated")
	}
	raw, err := json.Marshal(visits)
	check(err)
	fmt.Println(string(raw))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
