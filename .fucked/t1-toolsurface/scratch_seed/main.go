package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func main() {
	ctx := seam.WithWriter(context.Background(), seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "seed"})
	p, err := palacestore.Open(ctx, filepath.Join(os.Args[2], "memory"), os.Args[3], slog.New(slog.DiscardHandler))
	if err != nil {
		panic(err)
	}
	defer p.Close()
	if err := p.EnsureAgentsDatabase(ctx); err != nil {
		panic(err)
	}
	if os.Args[1] == "seed" {
		set := func(t, s, c string) int64 {
			m, err := p.Set(ctx, palacestore.AgentsDatabase, seam.PalaceMemory{MemoryType: t, Subject: s, Content: c})
			if err != nil {
				panic(err)
			}
			return m.ID
		}
		so := set("soul", "scout soul", "You are Scout.")
		ro := set("role", "scout role", "tools[4]: fs,web_fetch,standing_agent,goals\nScout watches the web.")
		in := set("agent_instructions", "scout instr", "Be brief.")
		set("agent_def", "scout", fmt.Sprintf("name: \"Scout\"\nenabled: true\nstanding: true\nsoul: %d\nrole: %d\nagent_instructions: %d\n", so, ro, in))
	}
	for id := int64(1); id < 20; id++ {
		if m, err := p.Get(ctx, palacestore.AgentsDatabase, id); err == nil && m.MemoryType == "role" {
			fmt.Printf("role entry #%d content:\n%q\n", id, m.Content)
		}
	}
}
