package jadeview

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestBackendExports(t *testing.T) {
	targets := []struct {
		os, arch string
		cgo      bool
	}{
		{"windows", "amd64", false}, {"windows", "386", false}, {"windows", "arm64", false},
		{"linux", "amd64", false}, {"linux", "arm64", false}, {"linux", "amd64", true},
	}
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var baseline []string
	for i, target := range targets {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = target.os, target.arch, target.cgo
		ctx.BuildTags = nil
		if target.cgo {
			ctx.BuildTags = []string{"jadeview_cgo"}
		}
		var names []string
		for _, entry := range files {
			name := entry.Name()
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				continue
			}
			ok, err := ctx.MatchFile(".", name)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.IsExported() {
					names = append(names, fn.Name.Name)
				}
			}
		}
		slices.Sort(names)
		if i == 0 {
			baseline = names
			continue
		}
		if !slices.Equal(baseline, names) {
			t.Errorf("%s/%s cgo=%t: missing %v, extra %v", target.os, target.arch, target.cgo,
				exportDifference(baseline, names), exportDifference(names, baseline))
		}
	}
}

func exportDifference(left, right []string) []string {
	var diff []string
	for _, name := range left {
		if !slices.Contains(right, name) {
			diff = append(diff, name)
		}
	}
	return diff
}
