package main

import (
	"go/ast"
	"testing"
)

func parsedFiles(f *ast.File) []*ast.File { return []*ast.File{f} }

func loaderForTest(t *testing.T) *loader {
	t.Helper()
	ld, err := newLoader("time", "encoding/json")
	if err != nil {
		t.Fatal(err)
	}
	return ld
}
