package discovery

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Shemistan/taskcheck/internal/openapi"
)

var mainPackage = regexp.MustCompile(`(?m)^\s*package\s+main\b`)
var methods = []string{"GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS", "TRACE", "CONNECT"}

func (x *index) addInterface(i int, v Interface) {
	if len(x.Interfaces) >= 50000 {
		x.gap(v.Source + ": interface_limit")
		return
	}
	if x.Units[i].Kind == "library" {
		x.Units[i].Kind = "service"
	}
	x.Interfaces = append(x.Interfaces, v)
}
func (x *index) route(i int, file string, line int, method, route, handler string) {
	if !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || strings.ContainsAny(route, "\r\n$?#") || len(route) > 2048 {
		x.gap(fmt.Sprintf("%s:%d: unresolved route", file, line))
		return
	}
	u := x.Units[i]
	op := openapi.Operation{ID: openapi.LocalID(u.Service, method, route), Method: method, Path: route, Security: []map[string][]string{}}
	x.addInterface(i, Interface{u.Service, u.ID, file, line, "inferred", handler, op})
}

func literal(e ast.Expr) string {
	if v, ok := e.(*ast.BasicLit); ok && v.Kind == token.STRING {
		s, _ := strconv.Unquote(v.Value)
		return s
	}
	return ""
}
func ident(e ast.Expr) string {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.SelectorExpr:
		return v.Sel.Name
	case *ast.FuncLit:
		return "anonymous"
	}
	return ""
}
func (x *index) goFile(i int, file string, data []byte) {
	fs := token.NewFileSet()
	tree, err := parser.ParseFile(fs, file, data, parser.SkipObjectResolution)
	if err != nil {
		x.gap(file + ": invalid Go source")
		return
	}
	line := func(n ast.Node) int { return fs.PositionFor(n.Pos(), false).Line }
	x.signal(i, "package", tree.Name.Name, file, line(tree), "declared")
	for _, imp := range tree.Imports {
		x.signal(i, "import", literal(imp.Path), file, line(imp), "declared")
	}
	if bytes.Contains(data, []byte("//go:build")) {
		x.gap(file + ": conditional build")
	}
	withMethod := map[*ast.CallExpr]string{}
	ast.Inspect(tree, func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.FuncDecl:
			kind := "symbol"
			if v.Name.Name == "main" && tree.Name.Name == "main" {
				kind = "entry"
			}
			if strings.HasPrefix(v.Name.Name, "Test") && strings.HasSuffix(file, "_test.go") {
				kind = "test"
			}
			x.signal(i, kind, v.Name.Name, file, line(v), "declared")
		case *ast.TypeSpec:
			x.signal(i, "type", v.Name.Name, file, line(v), "declared")
		case *ast.CallExpr:
			if fn, ok := v.Fun.(*ast.Ident); ok {
				x.signal(i, "call", fn.Name, file, line(v), "inferred")
			}
			sel, ok := v.Fun.(*ast.SelectorExpr)
			if !ok || len(v.Args) == 0 {
				return true
			}
			name := sel.Sel.Name
			if name == "Methods" {
				if call, ok := sel.X.(*ast.CallExpr); ok {
					withMethod[call] = strings.ToUpper(literal(v.Args[0]))
				}
				return true
			}
			method := strings.ToUpper(name)
			route := literal(v.Args[0])
			switch name {
			case "Handle", "HandleFunc", "Any", "All", "Route":
				method = "ANY"
				if m, p, ok := strings.Cut(route, " "); ok {
					method, route = m, strings.TrimSpace(p)
				}
				if m, ok := withMethod[v]; ok {
					method = m
				}
				if name == "Route" {
					x.gap(fmt.Sprintf("%s:%d: nested route prefix", file, line(v)))
					return true
				}
			case "Method", "MethodFunc":
				if len(v.Args) < 3 {
					return true
				}
				method = strings.ToUpper(literal(v.Args[0]))
				if sel, ok := v.Args[0].(*ast.SelectorExpr); ok && ident(sel.X) == "http" {
					method = strings.ToUpper(strings.TrimPrefix(sel.Sel.Name, "Method"))
				}
				route = literal(v.Args[1])
			default:
				if !slices.Contains(methods, method) || len(v.Args) < 2 {
					return true
				}
			}
			if method != "ANY" && !slices.Contains(methods, method) {
				x.gap(fmt.Sprintf("%s:%d: unresolved method", file, line(v)))
				return true
			}
			x.route(i, file, line(v), method, route, ident(v.Args[len(v.Args)-1]))
		}
		return true
	})
}

// JS matches are hints. No import resolution through node or evaluation of
// scripts, template expressions, Playwright or bundler configuration.
var webCall = regexp.MustCompile("(?i)\\b(fetch|axios(?:\\.(?:get|post|put|delete|patch))?|(?:router|app|server)\\.(?:get|post|put|delete|patch)|page\\.goto)\\s*\\(\\s*([\"'\x60])?([^\"'\x60\\s),]*)")
var webImport = regexp.MustCompile(`(?:from\s+|require\s*\(\s*|import\s*)["']([^'"]+)["']`)
var page = regexp.MustCompile(`\bpath\s*[:=]\s*["'](/[^"']*)["']`)
var stores = regexp.MustCompile(`(?i)\b(postgres(?:ql)?|redis|sqlite3?|mysql|mongodb|indexedDB|localStorage|database/sql|prisma)\b`)
var directive = regexp.MustCompile(`(?i)^\s*(FROM|EXPOSE|HEALTHCHECK|CMD|ENTRYPOINT|ports|healthcheck|depends_on|build|image|services|runs-on|run|command)\b`)
var portHint = regexp.MustCompile(`(?i)^\s*(?:EXPOSE\s+|[- ]*["']?[0-9]{1,5}:)([0-9]{1,5})\b`)
var healthHint = regexp.MustCompile(`(?i)https?://(?:localhost|127\.0\.0\.1)(?::[0-9]+)?(/[a-z0-9_/-]+)`)
var textRoute = regexp.MustCompile(`^\s*(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/[^\s]*)`)

func (x *index) web(i int, file string, data []byte) {
	base := path.Base(file)
	if strings.HasPrefix(base, "playwright.config.") {
		x.signal(i, "test_tool", "playwright", file, 1, "declared")
		return
	}
	if strings.Contains(base, ".config.") {
		return
	}
	if strings.HasPrefix(base, "main.") || strings.HasPrefix(base, "App.") || strings.HasPrefix(base, "page.") || bytes.Contains(data, []byte("createRoot(")) {
		x.signal(i, "entry", base, file, 1, "inferred")
		if x.Units[i].Stack == "js" {
			x.Units[i].Kind = "client"
		}
	}
	n := 0
	for raw := range bytes.Lines(data) {
		n++
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("//")) {
			continue
		}
		for _, m := range webImport.FindAllSubmatch(raw, 32) {
			x.signal(i, "import", string(m[1]), file, n, "inferred")
		}
		for _, m := range page.FindAllSubmatch(raw, 32) {
			x.signal(i, "page", string(m[1]), file, n, "inferred")
		}
		for _, m := range webCall.FindAllSubmatch(raw, 32) {
			fn, route := strings.ToLower(string(m[1])), string(m[3])
			if len(m[2]) == 0 || !strings.HasPrefix(route, "/") || strings.Contains(route, "$") || strings.HasPrefix(route, "//") {
				x.gap(fmt.Sprintf("%s:%d: dynamic or external request", file, n))
				continue
			}
			if fn == "fetch" || strings.HasPrefix(fn, "axios") || fn == "page.goto" {
				x.signal(i, "request", route, file, n, "inferred")
				continue
			}
			_, method, _ := strings.Cut(fn, ".")
			x.route(i, file, n, strings.ToUpper(method), route, "")
		}
	}
}

func (x *index) hints(i int, file string, data []byte) {
	base := path.Base(file)
	if strings.Contains("/"+file, "/tests/") || strings.Contains("/"+file, "/test/") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.HasSuffix(base, "_test.go") {
		x.signal(i, "test_file", base, file, 1, "inferred")
	}
	infra := base == "Dockerfile" || strings.Contains(base, "compose.") || strings.Contains(file, ".github/workflows/") || base == ".gitlab-ci.yml"
	seen := map[string]bool{}
	n := 0
	for raw := range bytes.Lines(data) {
		n++
		if infra {
			if m := directive.FindSubmatch(raw); m != nil {
				x.signal(i, "infrastructure", string(m[1]), file, n, "inferred")
			}
			if m := portHint.FindSubmatch(raw); m != nil {
				x.signal(i, "port", string(m[1]), file, n, "inferred")
			}
			if m := healthHint.FindSubmatch(raw); m != nil {
				x.signal(i, "readiness_candidate", string(m[1]), file, n, "inferred")
			}
		}
		if m := stores.FindSubmatch(raw); m != nil && !seen[string(m[1])] {
			seen[string(m[1])] = true
			x.signal(i, "storage", string(m[1]), file, n, "inferred")
		}
		if i >= 0 && path.Ext(file) != ".go" {
			if m := textRoute.FindSubmatch(raw); m != nil {
				x.route(i, file, n, string(m[1]), string(m[2]), "")
			}
		}
	}
}
