package demo

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"gopkg.in/yaml.v3"
)

const sealed = "TASKCHECK-SEALED-ANSWER"

var names = []string{"contacts", "learning", "members", "orders", "web"}

func read(t *testing.T, root fs.FS, name string) []byte {
	t.Helper()
	data, err := fs.ReadFile(root, name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestT78_CoreIsolation(t *testing.T) {
	root := os.DirFS("..")
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name == "demo" || name == "eval" {
				return fs.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, "_test.go") {
			return nil // тесты ядра вправе читать testdata; проверяется продуктовый код
		}
		data := read(t, root, name)
		for _, literal := range []string{"APP-312", `"contacts"`, "projects/contacts", "+1202555", sealed} {
			if bytes.Contains(data, []byte(literal)) {
				t.Errorf("%s contains %q", name, literal)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestT78_Modules(t *testing.T) {
	var modules []string
	err := fs.WalkDir(projects, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data := read(t, projects, name)
		if bytes.Contains(data, []byte(sealed)) {
			t.Error(name)
		}
		if path.Base(name) == "go.mod" {
			modules = append(modules, name)
			if strings.Contains(string(data), "require ") {
				t.Errorf("unexpected dependency: %s", name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, project := range names {
		want = append(want, project+"/base/go.mod")
	}
	if !slices.Equal(modules, want) {
		t.Fatal(modules)
	}
	cmd := exec.CommandContext(t.Context(), runtime.GOROOT()+"/bin/go", "list", "-f", "{{.Dir}}", "./...")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly")
	out, err := cmd.CombinedOutput()
	if err != nil || bytes.Contains(out, []byte("/testdata/projects/")) {
		t.Fatal(string(out), err)
	}
}

func TestT78_SeparateHistories(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "Unexpected")
	t.Setenv("GIT_AUTHOR_DATE", "invalid")
	a := generate(t, "contacts", "topic-a")
	b := generate(t, "contacts", "topic-b")
	again := generate(t, "contacts", "topic-a")
	if a.Path == again.Path || a.SHA != again.SHA || a.BaseSHA != b.BaseSHA || a.SHA == b.SHA || a.SHA == a.BaseSHA {
		t.Fatal(a, b, again)
	}
	for branch, repo := range map[string]Repository{"topic-a": a, "topic-b": b} {
		git := func(args ...string) string {
			out, err := (runner.Local{}).Run(t.Context(), repo.Path, "git", nil, args...)
			if err != nil {
				t.Fatal(err)
			}
			return strings.TrimSpace(string(out))
		}
		if git("branch", "--format=%(refname:short)") != "base\n"+branch || git("rev-list", "--all", "--count") != "2" || git("rev-parse", "HEAD^") != a.BaseSHA || git("status", "--porcelain") != "" {
			t.Fatal(repo)
		}
		if git("log", "--format=%s") != "Update application\nInitial revision" {
			t.Fatal(repo)
		}
		changed := git("diff", "--name-only", "base", "HEAD")
		if strings.Contains(changed, "export.go") != (branch == "topic-b") {
			t.Fatal(changed)
		}
	}
	if _, err := Generate(t.Context(), projects, "../eval-answers", "base"); err == nil {
		t.Fatal("accepted traversal")
	}
	if _, err := Generate(t.Context(), projects, "contacts", "../topic-b"); err == nil {
		t.Fatal("accepted invalid variant")
	}
}

func TestT36_T41_TestChanges(t *testing.T) {
	testFile := func(variant string) string {
		return string(read(t, os.DirFS(generate(t, "contacts", variant).Path), "card_test.go"))
	}
	if testFile("topic-f") != testFile("topic-g") {
		t.Fatal("different controls")
	}
	if !strings.Contains(testFile("topic-e"), "func TestCard(t *testing.T) {}") || !strings.Contains(string(read(t, projects, "contacts/base/card_test.go")), "func TestCard(t *testing.T) {\n") {
		t.Fatal("expected replacement with same name")
	}
}

func TestT79_T81_T83_Manifests(t *testing.T) {
	for _, name := range append(slices.Clone(names), "openapi-edge") {
		root := name + "/base"
		if name == "openapi-edge" {
			root = name
		}
		var s snapshot.Snapshot
		err := fs.WalkDir(projects, root, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			s.Files = append(s.Files, snapshot.File{Path: strings.TrimPrefix(file, root+"/"), Data: read(t, projects, file)})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var spec struct {
			OpenAPI string
			Paths   map[string]map[string]struct {
				OperationID string `yaml:"operationId"`
			}
			Servers    []struct{ URL string }
			Components struct {
				Schemas map[string]struct{ Properties map[string]map[string]any }
			}
		}
		if err := yaml.Unmarshal(read(t, projects, root+"/openapi.yaml"), &spec); err != nil || !strings.HasPrefix(spec.OpenAPI, "3.") || len(spec.Paths) == 0 {
			t.Fatal(name, err)
		}
		index := discovery.Index(s)
		if name == "learning" {
			for _, file := range []string{"client/package.json", "shared/package.json", "go.mod"} {
				if !slices.ContainsFunc(index.Units, func(u discovery.Unit) bool { return u.Manifest == file }) {
					t.Fatal(index)
				}
			}
		}
		if name != "openapi-edge" {
			continue
		}
		if len(index.Units) != 1 || index.Units[0].Stack != "unknown" || index.Units[0].ID == "" {
			t.Fatal(index)
		}
		op, ok := spec.Paths["/branches.json"]["get"]
		if !ok || op.OperationID != "" || len(spec.Servers) != 1 || spec.Servers[0].URL != "https://outside.invalid" || spec.Components.Schemas["Branch"].Properties["parent"]["$ref"] != "#/components/schemas/Branch" {
			t.Fatal(spec)
		}
		files, err := fs.Sub(projects, root)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		http.FileServerFS(files).ServeHTTP(w, httptest.NewRequest("GET", "/branches.json", nil))
		var data map[string]string
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || !reflect.DeepEqual(data, map[string]string{"name": "Oak"}) {
			t.Fatal(w.Body)
		}
	}
}
