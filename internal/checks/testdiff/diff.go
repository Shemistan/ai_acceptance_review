// Package testdiff reports advisory test changes before review. It never
// executes a snapshot or establishes a product defect.
package testdiff

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/policy"
)

type Location struct {
	Path, Name    string
	Line, EndLine int
	Digest        string
}

type Change struct {
	Kind          string // removed, skipped, disabled, tautology, empty, renamed or risk
	Before, After *Location
}

type test struct {
	Location
	language                                  string
	skipped, disabled, weak, empty, uncertain bool
}

func fingerprint(body string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(body))) }

// Compare accepts snapshot-relative names. Locations allow callers to
// associate both sides with a criterion without retaining private source.
func Compare(base, candidate map[string][]byte) []Change {
	before, after := index(base), index(candidate)
	matches := make(map[int]int)
	used := map[int]bool{}
	// Match stable identities before looking for unambiguous moves.
	for i, old := range before {
		for j, newer := range after {
			if !used[j] && old.Path == newer.Path && old.Name == newer.Name {
				matches[i], used[j] = j, true
				break
			}
		}
	}
	var changes []Change
	for i, old := range before {
		j, ok := matches[i]
		if !ok {
			candidates := []int{}
			for k, next := range after {
				if used[k] || old.language != next.language {
					continue
				}
				if old.Digest == next.Digest || old.Name == next.Name {
					candidates = append(candidates, k)
				}
			}
			if len(candidates) != 1 {
				kind := "removed"
				if len(candidates) > 1 || old.uncertain || slices.ContainsFunc(after, func(t test) bool { return t.Path == old.Path && t.uncertain }) {
					kind = "risk"
				}
				changes = append(changes, Change{kind, &old.Location, nil})
				continue
			}
			j = candidates[0]
			used[j] = true
		}
		next := after[j]
		add := func(kind string) { changes = append(changes, Change{kind, &old.Location, &next.Location}) }
		if old.Digest == next.Digest && old.Name == next.Name && old.Path == next.Path && old.skipped == next.skipped {
			continue
		}
		if next.skipped && !old.skipped {
			add("skipped")
		}
		if next.disabled && !old.disabled {
			add("disabled")
		}
		if next.empty && !old.empty {
			add("empty")
		}
		if next.weak && !old.weak {
			add("tautology")
		}
		if next.Digest == old.Digest {
			if next.Name != old.Name || next.Path != old.Path {
				add("renamed")
			}
		} else if !next.weak && !next.disabled && !next.skipped && !next.empty {
			add("risk")
		}
	}
	return changes
}

func index(files map[string][]byte) []test {
	var out []test
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if policy.Excluded(name, nil) {
			continue
		}
		b := files[name]
		switch {
		case strings.HasSuffix(name, "_test.go"):
			out = append(out, goTests(name, b)...)
		case slices.Contains([]string{".js", ".ts", ".jsx", ".tsx", ".mjs", ".cjs"}, path.Ext(name)):
			out = append(out, jsTests(name, b)...)
		}
	}
	return out
}

func source(f *token.FileSet, n ast.Node) string {
	var b bytes.Buffer
	format.Node(&b, f, n)
	return b.String()
}
func constant(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return v.Name == "true" || v.Name == "false" || v.Name == "nil"
	}
	return false
}
func goTests(name string, data []byte) []test {
	f := token.NewFileSet()
	tree, err := parser.ParseFile(f, name, data, parser.SkipObjectResolution)
	if err != nil {
		return []test{{Location: Location{Path: name, Digest: fingerprint(string(data))}, language: "go", uncertain: true}}
	}
	var out []test
	for _, decl := range tree.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Body == nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}
		t := test{Location: Location{name, fn.Name.Name, f.Position(fn.Pos()).Line, f.Position(fn.End()).Line, fingerprint(source(f, fn.Body))}, language: "go", empty: len(fn.Body.List) == 0}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.IfStmt:
				if source(f, x.Cond) == "false" {
					t.disabled = true
				}
				if constant(x.Cond) {
					t.weak = true
				}
			case *ast.BinaryExpr:
				switch x.Op {
				case token.EQL, token.NEQ, token.GEQ, token.GTR, token.LSS, token.LEQ:
					if source(f, x.X) == source(f, x.Y) || constant(x.X) && constant(x.Y) {
						t.weak = true
					}
				}
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				switch sel.Sel.Name {
				case "Skip", "Skipf", "SkipNow":
					t.skipped = true
				case "Equal", "EqualValues", "NotEqual", "DeepEqual", "Exactly":
					args := x.Args
					if len(args) > 2 {
						args = args[1:]
					}
					if len(args) >= 2 && (source(f, args[0]) == source(f, args[1]) || constant(args[0]) && constant(args[1])) {
						t.weak = true
					}
				case "True", "False":
					if len(x.Args) > 1 && constant(x.Args[1]) {
						t.weak = true
					}
				}
			}
			return true
		})
		out = append(out, t)
	}
	return out
}

// SelectedGo returns the normalized body of one unambiguous, non-stub test
// as a digest. A changed implementation cannot inherit an earlier control.
func SelectedGo(files map[string][]byte, name string) string {
	var hash string
	for _, v := range index(files) {
		if v.language != "go" || v.Name != name {
			continue
		}
		if hash != "" || v.empty || v.disabled || v.weak {
			return ""
		}
		hash = v.Digest
	}
	return hash
}
