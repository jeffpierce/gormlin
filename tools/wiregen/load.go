package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

type listed struct {
	ImportPath string
	Dir        string
	GoFiles    []string
	Export     string
}

// loader type-checks wire packages from source and resolves their imports
// from compiler export data, with one `go list -export -deps` call.
type loader struct {
	fset    *token.FileSet
	listing map[string]listed
	imp     types.Importer
}

func newLoader(patterns ...string) (*loader, error) {
	args := append([]string{"list", "-e", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export"}, patterns...)
	cmd := exec.Command("go", args...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("wiregen: go list failed: %w\n%s", err, errb.String())
	}
	l := &loader{fset: token.NewFileSet(), listing: map[string]listed{}}
	dec := json.NewDecoder(&out)
	for {
		var p listed
		if err := dec.Decode(&p); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("wiregen: decode go list output: %w", err)
		}
		l.listing[p.ImportPath] = p
	}
	l.imp = importer.ForCompiler(l.fset, "gc", func(path string) (io.ReadCloser, error) {
		p, ok := l.listing[path]
		if !ok || p.Export == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(p.Export)
	})
	return l, nil
}

// source type-checks one listed package from its Go files.
func (l *loader) source(path string) (*types.Package, error) {
	p, ok := l.listing[path]
	if !ok {
		return nil, fmt.Errorf("wiregen: package %s was not listed", path)
	}
	var files []*ast.File
	for _, name := range p.GoFiles {
		f, err := parser.ParseFile(l.fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return l.check(path, files)
}

func (l *loader) check(path string, files []*ast.File) (*types.Package, error) {
	conf := types.Config{Importer: l.imp}
	return conf.Check(path, l.fset, files, nil)
}
