package discovery_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

func fixture(t *testing.T, name string) discovery.Result {
	t.Helper()
	root := os.DirFS("../../testdata/discovery/" + name)
	s := snapshot.Snapshot{ID: strings.Repeat("a", 64)}
	err := fs.WalkDir(root, ".", func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(root, p)
		if err != nil {
			return err
		}
		s.Files = append(s.Files, snapshot.File{Path: p, Data: b})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	r := discovery.Index(s)
	if _, err := os.Stat("executed"); !os.IsNotExist(err) {
		t.Fatal("executed project configuration")
	}
	slices.Reverse(s.Files)
	if !reflect.DeepEqual(r, discovery.Index(s)) {
		t.Fatal("unstable order")
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = schemas.Validate("discovery", raw); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestT79_Monorepo(t *testing.T) {
	r := fixture(t, "mono")
	if len(r.Apps) != 3 || len(r.Executed)+len(r.Approved) != 0 {
		t.Fatal(r)
	}
	kinds := map[string]bool{}
	for _, s := range r.Signals {
		kinds[s.Kind] = true
		if s.Target != "" {
			kinds["local"] = true
		}
	}
	for _, kind := range []string{"test", "storage", "package", "test_tool", "entry", "request", "page", "local", "infrastructure", "workspace"} {
		if !kinds[kind] {
			t.Error(kind)
		}
	}
	if !slices.ContainsFunc(r.Units, func(u discovery.Unit) bool { return u.Name == "common" && u.Kind == "library" }) {
		t.Fatal(r.Units)
	}
	routes := map[string]string{}
	for _, v := range r.Interfaces {
		if v.Path == "/items" && v.Method == "GET" && v.Handler != "" {
			routes[v.Service] = v.ID
		}
	}
	if len(routes) != 2 || len(r.Interfaces) != 3 || r.Interfaces[0].ID == r.Interfaces[1].ID {
		t.Fatal(r.Interfaces)
	}
	if len(r.Gaps) < 2 {
		t.Fatal(r.Gaps)
	}
}
func TestT80_DraftChoice(t *testing.T) {
	r := fixture(t, "mono")
	_, err := registry.Draft(r, "")
	if err == nil || !strings.Contains(err.Error(), "--id") {
		t.Fatal(err)
	}
	for _, id := range r.Apps {
		if !strings.Contains(err.Error(), id) {
			t.Fatal(err)
		}
		d, e := registry.Draft(r, id)
		if e != nil || d.ID != id || len(d.Unresolved) == 0 || d.Validate() == nil {
			t.Fatal(d, e)
		}
		for _, v := range d.Interfaces {
			if v.Service != id {
				t.Fatal("merged services")
			}
		}
	}
}
func TestT83_UnknownRoot(t *testing.T) {
	r := fixture(t, "unknown")
	if len(r.Apps) != 1 || r.Units[0].Stack != "unknown" || r.Units[0].Root != "." || r.Apps[0] != discovery.Index(snapshot.Snapshot{}).Apps[0] {
		t.Fatal(r)
	}
	d, err := registry.Draft(r, "")
	if err != nil || len(d.Interfaces) != 1 || d.Checks[0].Operations[0].Surface != "http_json" || d.Processes[0].Ready != "" {
		t.Fatal(d, err)
	}
}
func TestT79_Excluded(t *testing.T) {
	r := discovery.Index(snapshot.Snapshot{Files: []snapshot.File{{Path: "private/main.go", Omitted: "symlink"}, {Path: "secrets/routes.ts", Data: []byte("app.get('/secret', cb)")}, {Path: "../outside.go"}}})
	if len(r.Interfaces) != 0 || len(r.Gaps) != 4 {
		t.Fatal(r)
	}
}

func TestT79_SharedModule(t *testing.T) {
	source := []byte("package main\nfunc main(){ r.MethodFunc(http.MethodGet, \"/info\", info) }")
	r := discovery.Index(snapshot.Snapshot{Files: []snapshot.File{
		{Path: "go.mod", Data: []byte("module example.test")},
		{Path: "cmd/a/main.go", Data: source},
		{Path: "cmd/b/main.go", Data: source},
	}})
	if len(r.Apps) != 2 || len(r.Interfaces) != 2 || r.Interfaces[0].Service == r.Interfaces[1].Service || r.Interfaces[0].ID == r.Interfaces[1].ID {
		t.Fatal(r)
	}
}
