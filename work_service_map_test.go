package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestServiceMapCoversEveryServiceDirectory is the regression guard for a
// real bug found and fixed 2026-08-12 (plan 084): group-intelligence (a
// fully-built, fully-tested service — plans 049/053/056/060) had a go.work
// entry and its own cmd/main.go, but was never added to main()'s
// all := map[string]Service{...} — the single dispatch table every
// deployment mode (Dockerfile, docker-compose.yml, every k8s Deployment)
// actually uses. It had never once run as part of the live system despite
// being marked DONE across several subsequent plans, because nothing ever
// checked the map's keys against the real services/ directory.
//
// This test closes that gap the same way: it doesn't construct main()'s map
// (which needs live NATS/Redis/Postgres/Mongo) — instead it statically
// parses work.go's own source for the map literal's string keys, and
// cross-references those against every services/*/cmd directory (the
// standalone-binary convention every real service follows). A future
// service added under services/ but never wired into work.go — or a
// key in the map with no matching directory (a typo, or a removed
// service left dangling) — fails this test immediately, at `go test`
// time, instead of silently shipping for weeks.
func TestServiceMapCoversEveryServiceDirectory(t *testing.T) {
	mapKeys, err := parseServiceMapKeys("work.go")
	if err != nil {
		t.Fatalf("parsing work.go's service map: %v", err)
	}
	if len(mapKeys) == 0 {
		t.Fatal("found zero string keys in work.go's service map — parser logic is broken, not the map itself")
	}

	dirServices, err := serviceDirectories("services")
	if err != nil {
		t.Fatalf("listing services/ directory: %v", err)
	}
	if len(dirServices) == 0 {
		t.Fatal("found zero services/*/cmd directories — test environment is wrong, not the map itself")
	}

	for name := range dirServices {
		if !mapKeys[name] {
			t.Errorf("services/%s/cmd exists but %q is missing from work.go's service map — this service will never run in any deployment mode", name, name)
		}
	}
	for name := range mapKeys {
		if !dirServices[name] {
			t.Errorf("work.go's service map has key %q but services/%s/cmd does not exist — stale entry or typo", name, name)
		}
	}
}

// parseServiceMapKeys extracts every string literal key from the first
// composite literal assigned to a variable named "all" in the given Go
// source file — matching work.go's `all := map[string]Service{...}` shape
// without needing to construct or import it.
func parseServiceMapKeys(path string) (map[string]bool, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return nil, err
	}

	keys := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
			return true
		}
		ident, ok := assign.Lhs[0].(*ast.Ident)
		if !ok || ident.Name != "all" {
			return true
		}
		lit, ok := assign.Rhs[0].(*ast.CompositeLit)
		if !ok {
			return true
		}
		for _, elt := range lit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			keyLit, ok := kv.Key.(*ast.BasicLit)
			if !ok || keyLit.Kind != token.STRING {
				continue
			}
			keys[strings.Trim(keyLit.Value, `"`)] = true
		}
		return true
	})
	return keys, nil
}

// serviceDirectories returns the name of every services/<name> directory
// that has its own cmd/main.go — the standalone-binary convention every
// real service in this codebase follows (confirmed for all 14 current
// services via the same build sweep this test itself guards).
func serviceDirectories(servicesDir string) (map[string]bool, error) {
	entries, err := os.ReadDir(servicesDir)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(servicesDir, e.Name(), "cmd", "main.go")); err == nil {
			out[e.Name()] = true
		}
	}
	return out, nil
}
