//go:build palacescale

package palace_test

// scale_seed: builds one seed Palace per N, once, and reuses it. Two pokedex
// memories, the small personal database and one link are written through the
// real API (MutateMemory, automatic embedding, MutateGraph); ScaleReplicate
// then copies those exact record shapes for the other N-2 rows and
// checkpoints with the product's own writer. The seed is reopened once so the
// citation sweep settles its clean point, as a cleanly closed app leaves it.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	scaleDB       = "pokedex"
	scalePersonal = "scale_personal"
	scaleProfile  = "scale"
	scaleAgent    = "agent:scale:main"
	scaleSeedVer  = "v1"
)

// scaleSeed is a built seed directory and what it holds.
type scaleSeed struct {
	N          int     `json:"n"`
	Dir        string  `json:"dir"`
	GobBytes   int64   `json:"gob_bytes"`
	WalBytes   int64   `json:"wal_bytes"`
	DirBytes   int64   `json:"dir_bytes"`
	Memories   int     `json:"memories"`
	EdgeRows   int     `json:"edge_rows"`
	BuildMS    float64 `json:"build_ms"`
	Version    string  `json:"generator_version"`
	BuiltAt    string  `json:"built_at"`
	BuiltBy    string  `json:"built_by_commit"`
	Reused     bool    `json:"reused"`
	SeedRandom uint64  `json:"seed"`
}

// scaleWriter is the writer stamp of an in-app agent turn, as the Palace
// memory tool stamps a save.
func scaleWriter(op string) context.Context {
	return seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: scaleAgent, OperationID: op})
}

func ensureScaleSeed(cfg scaleConfig, emb *scaleEmbedder, n int) (scaleSeed, error) {
	dir := filepath.Join(cfg.seedRoot, fmt.Sprintf("seed-%s-N%d", scaleSeedVer, n))
	var seed scaleSeed
	if raw, err := os.ReadFile(filepath.Join(dir, "seed.json")); err == nil && json.Unmarshal(raw, &seed) == nil && !cfg.reseed {
		seed.Reused = true
		return seed, nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return seed, err
	}
	started := time.Now()
	if err := buildScaleSeed(cfg, emb, dir, n); err != nil {
		return seed, fmt.Errorf("build seed N=%d: %w", n, err)
	}
	seed = scaleSeed{N: n, Dir: dir, BuildMS: msSince(started), Version: scaleSeedVer, BuiltAt: time.Now().UTC().Format(time.RFC3339), BuiltBy: cfg.commit, SeedRandom: cfg.seed}
	store, err := palace.Open(context.Background(), dir, scalePersonal, slog.New(slog.DiscardHandler))
	if err != nil {
		return seed, err
	}
	seed.Memories, seed.EdgeRows, err = palace.ScaleCounts(store, scaleDB)
	_ = store.Close()
	if err != nil {
		return seed, err
	}
	seed.GobBytes, seed.WalBytes, seed.DirBytes = fileSize(filepath.Join(dir, scaleDB+".gob")), fileSize(filepath.Join(dir, scaleDB+".gob.wal")), dirSize(dir)
	raw, _ := json.MarshalIndent(seed, "", "  ")
	return seed, os.WriteFile(filepath.Join(dir, "seed.json"), raw, 0o600)
}

func buildScaleSeed(cfg scaleConfig, emb *scaleEmbedder, dir string, n int) error {
	ctx := context.Background()
	watch := &scaleWatch{}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	logFile, err := os.Create(dir + "-build.jsonl") // beside the seed, not in it
	if err != nil {
		return err
	}
	defer logFile.Close()
	log := scaleLogger(logFile, watch)
	store, err := palace.Open(ctx, dir, scalePersonal, log)
	if err != nil {
		return err
	}
	defer store.Close()
	store.ConfigureEmbedding(emb.config())
	index := palace.NewIndexService(ctx, store)
	save := func(database string, row palace.ScaleRow, op string) (int64, error) {
		mark := watch.mark()
		receipt, err := store.MutateMemory(scaleWriter(op), seam.PalaceMemoryMutation{CommandID: op, Database: database, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: row.MemoryType, Subject: row.Subject, Content: row.Content, Keywords: row.Keywords, Tags: row.Tags}})
		if err != nil {
			return 0, err
		}
		if _, ok := watch.waitFor(mark, scaleMsgAuto, receipt.Memory.ID, "indexed", 2*time.Minute); !ok {
			return 0, fmt.Errorf("automatic embedding of %s:%d did not settle", database, receipt.Memory.ID)
		}
		return receipt.Memory.ID, nil
	}
	for i := range 12 {
		e := scaleRow(cfg.seed^0xfeed, i)
		e.Row.MemoryType, e.Row.Tags = "note", []string{"trainer-notes"}
		if _, err := save(scalePersonal, e.Row, fmt.Sprintf("scale-seed-personal-%d", i)); err != nil {
			return err
		}
	}
	first, err := save(scaleDB, scaleRow(cfg.seed, 0).Row, "scale-seed-0")
	if err != nil {
		return err
	}
	second, err := save(scaleDB, scaleRow(cfg.seed, 1).Row, "scale-seed-1")
	if err != nil {
		return err
	}
	strength := 0.8
	if _, err := store.MutateGraph(scaleWriter("scale-seed-link"), seam.PalaceGraphMutation{CommandID: "scale-seed-link", Database: scaleDB,
		Action: "link", SourceID: first, TargetID: second, RelationType: "relates_to", Strength: &strength}); err != nil {
		return err
	}
	if err := index.Close(); err != nil {
		return err
	}
	rows := make([]palace.ScaleRow, 0, n-2)
	var edges [][2]int
	for i := 2; i < n; i++ {
		rows = append(rows, scaleRow(cfg.seed, i).Row)
		if i%3 == 0 { // an evolution-line link to an earlier row, about one row in three
			edges = append(edges, [2]int{i - 2, (i * 7919) % (i - 2)})
		}
	}
	if _, err := palace.ScaleReplicate(store, scaleDB, first, rows, edges); err != nil {
		return err
	}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: scaleProfile, Databases: []string{scalePersonal, scaleDB},
		Roles: &seam.PalaceBootstrapScope{Personal: scalePersonal, Project: scaleDB}}}); err != nil {
		return err
	}
	if err := store.Close(); err != nil {
		return err
	}
	settle, err := palace.Open(ctx, dir, scalePersonal, slog.New(slog.DiscardHandler)) // the citation sweep settles the clean point
	if err != nil {
		return err
	}
	return settle.Close()
}

// copyScaleSeed copies the seed's files into a fresh work directory.
// keepTimes preserves modification times, so the copy looks like the same
// cleanly closed Palace; without it every database file looks written since
// the citation clean point, as after a session that wrote.
func copyScaleSeed(seedDir, workRoot, name string, keepTimes bool) (string, error) {
	dir := filepath.Join(workRoot, name)
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(seedDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || entry.Name() == "seed.json" {
			continue
		}
		src, dst := filepath.Join(seedDir, entry.Name()), filepath.Join(dir, entry.Name())
		if err := copyScaleFile(src, dst); err != nil {
			return "", err
		}
		if info, err := entry.Info(); err == nil && keepTimes {
			_ = os.Chtimes(dst, info.ModTime(), info.ModTime())
		}
	}
	return dir, nil
}

func copyScaleFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func fileSize(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

func dirSize(dir string) int64 {
	var total int64
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func msSince(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }
