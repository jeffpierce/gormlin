// Command wiregen writes frontend/src/bridge/generated/<surface>.gen.ts from
// the named Go wire types of each registered surface. It fails hard, naming
// the type and field, on anything it cannot map to TypeScript.
//
//	go run ./tools/wiregen                 regenerate every surface
//	go run ./tools/wiregen -surface alerts regenerate one surface
//	go run ./tools/wiregen -check          fail if a committed file is stale
package main

import (
	"flag"
	"fmt"
	"go/importer"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
)

const outDir = "frontend/src/bridge/generated"

// sourceFset is the file set the source importer parses into; constsOf orders
// constants by file name and offset with it, because the importer parses files
// concurrently and raw token.Pos order is not stable across runs.
var sourceFset *token.FileSet

func main() {
	only := flag.String("surface", "", "generate only this surface")
	check := flag.Bool("check", false, "compare instead of writing")
	flag.Parse()
	root, err := moduleRoot()
	if err != nil {
		fail(err)
	}
	if err := os.Chdir(root); err != nil {
		fail(err)
	}
	fset := token.NewFileSet()
	sourceFset = fset
	imp := importer.ForCompiler(fset, "source", nil)
	var all []*built
	for _, s := range surfaces {
		pkg, err := imp.Import(s.Pkg)
		if err != nil {
			fail(fmt.Errorf("wiregen: surface %s: load %s: %w", s.Name, s.Pkg, err))
		}
		b, err := build(s, pkg)
		if err != nil {
			fail(err)
		}
		all = append(all, b)
	}
	shared, err := sharedTypes(all)
	if err != nil {
		fail(err)
	}
	emitFile := func(name, src string) {
		path := filepath.Join(outDir, name+".gen.ts")
		if *check {
			old, _ := os.ReadFile(path)
			if string(old) != src {
				fail(fmt.Errorf("wiregen: %s is stale; run go run ./tools/wiregen", path))
			}
			return
		}
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			fail(err)
		}
		fmt.Printf("wiregen: wrote %s (%d bytes)\n", path, len(src))
	}
	ran := 0
	for _, b := range all {
		if *only != "" && *only != b.surface.Name {
			continue
		}
		ran++
		if b.surface.Name == "config" {
			config, general := b.renderConfig(shared)
			emitFile("config", config)
			emitFile("configGeneral", general)
		} else {
			emitFile(b.surface.Name, b.render(shared))
		}
	}
	if *only == "" && len(shared) > 0 {
		emitFile(commonName, renderCommon(shared))
	}
	if ran == 0 {
		fail(fmt.Errorf("wiregen: no surface named %q", *only))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func moduleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("wiregen: no go.mod above the working directory")
		}
		dir = parent
	}
}

var _ = types.Universe
