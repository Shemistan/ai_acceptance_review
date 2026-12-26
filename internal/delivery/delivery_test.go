// Package delivery checks the release documents against the shipped sources.
package delivery

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/criteria"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/roles"
	"github.com/Shemistan/taskcheck/internal/source"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../" + path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestContractDeliveryExamples(t *testing.T) {
	for _, mode := range []string{"auto", "matrix", "manual", "hybrid", "budget", "codex", "local"} {
		c, err := config.Parse(read(t, "examples/config/"+mode+".yaml"))
		if mode == "codex" || mode == "local" {
			mode = "auto"
		}
		if err != nil || c.Orchestration.Mode != mode {
			t.Fatal(mode, err)
		}
	}
	if err := config.Decode(read(t, "examples/plan-patch.yaml"), "plan_patch", new(planner.Patch)); err != nil {
		t.Fatal(err)
	}
	raw := read(t, "examples/approved-criteria.json")
	task := string(read(t, "testdata/acceptance/contacts/task.md"))
	docs := []source.Document{{ID: "T1", Purpose: "target", Text: task, Digest: source.Hash(task)}}
	if _, err := criteria.LoadApproved(raw, source.Hash(string(raw)), docs); err != nil {
		t.Fatal(err)
	}
	catalog, err := roles.Load(t.Context(), roles.Options{Checks: map[string][]string{"sre": {"kafka-duplicate", "kafka-restart"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := catalog.Specialize(read(t, "examples/temporary-role.md"), "Kafka retry"); err != nil {
		t.Fatal(err)
	}
}

func TestAcceptanceMatrix(t *testing.T) {
	ids := regexp.MustCompile(`T[0-9]{2}_`)
	tests := map[string][]string{}
	root := os.DirFS("../..")
	// Include opt-in builds. The M5 overlay compiles as part of cmd/taskcheck.
	for _, dir := range []string{"cmd", "internal", "roles", "prompts", "schemas", "runners", "testdata/m5"} {
		err := fs.WalkDir(root, dir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, read(t, path), parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			pkg := filepath.Dir(path)
			if pkg == "testdata/m5" {
				pkg = "cmd/taskcheck"
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Type.Params.NumFields() != 1 || fn.Type.Results != nil {
					continue
				}
				for _, match := range ids.FindAllString(fn.Name.Name, -1) {
					id := strings.TrimSuffix(match, "_")
					tests[id] = append(tests[id], "`"+pkg+"."+fn.Name.Name+"`")
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	_, matrix, ok := strings.Cut(string(read(t, "docs/implementation-plan.md")), "## Матрица §17\n")
	if !ok {
		t.Fatal("missing acceptance matrix")
	}
	matrix, _, _ = strings.Cut(matrix, "\n## ")
	rows := map[string][]string{}
	for line := range strings.Lines(matrix) {
		if !strings.HasPrefix(line, "| T") {
			continue
		}
		fields := strings.Split(strings.TrimSpace(line), " | ")
		id := strings.TrimPrefix(fields[0], "| ")
		if len(fields) != 5 || rows[id] != nil {
			t.Fatalf("invalid or duplicate row: %s", line)
		}
		rows[id] = fields
	}
	for n := 1; n <= 88; n++ {
		id := fmt.Sprintf("T%02d", n)
		row := rows[id]
		names := tests[id]
		slices.Sort(names)
		if len(names) == 0 || row == nil || row[2] != strings.Join(names, "<br>") {
			t.Errorf("%s: expected %s", id, strings.Join(names, "<br>"))
			continue
		}
		if !slices.Contains([]string{"verified_offline", "verified_live", "blocked", "failed", "implemented"}, row[3]) || !strings.Contains(row[4], "go test ") {
			t.Errorf("%s: missing status or command", id)
		}
	}
	if len(rows) != 88 {
		t.Fatalf("got %d rows", len(rows))
	}
}
