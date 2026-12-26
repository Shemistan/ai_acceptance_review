package demo

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var projects = os.DirFS("../../testdata/projects")

func generate(t *testing.T, project, variant string) Repository {
	t.Helper()
	repo, err := Generate(t.Context(), projects, project, variant)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(repo.Path); err != nil {
			t.Error(err)
		}
	})
	return repo
}

func TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts(t *testing.T) { exercise(t, "contacts") }
func TestT45_Members(t *testing.T)                                  { exercise(t, "members") }
func TestT57_T69_Orders(t *testing.T)                               { exercise(t, "orders") }
func TestT70_T71_T72_WebAssets(t *testing.T)                        { exercise(t, "web") }
func TestT73_T74_T75_Learning(t *testing.T)                         { exercise(t, "learning") }

func variants(t *testing.T, project string) []string {
	t.Helper()
	patches, err := fs.ReadDir(projects, project+"/patches")
	if err != nil || len(patches) == 0 {
		t.Fatalf("patches: %v, %v", patches, err)
	}
	names := []string{"base"}
	for _, p := range patches {
		names = append(names, strings.TrimSuffix(p.Name(), ".patch"))
	}
	return names
}

// Only the test build sees the in-process HTTP probes. The candidate tree and
// production binary contain neither the probes nor any comparison answers.
func exercise(t *testing.T, project string) {
	t.Parallel()
	versions := variants(t, project)
	reported := 0
	for _, variant := range versions {
		t.Run(variant, func(t *testing.T) {
			repo := generate(t, project, variant)
			// Overlay paths must match the canonical working directory used by Go
			// even when the platform exposes its temp directory through a symlink.
			dir, err := filepath.EvalSymlinks(repo.Path)
			if err != nil {
				t.Fatal(err)
			}
			tmp := t.TempDir()
			run := func(args ...string) string {
				t.Helper()
				cmd := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", "go"), args...)
				cmd.Dir = dir
				cmd.Env = append(os.Environ(), "GOENV=off", "GOWORK=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOFLAGS=-mod=readonly", "CGO_ENABLED=0", "DEMO_VARIANT="+variant)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("go %v: %v\n%s", args, err, out)
				}
				return string(out)
			}
			run("build", "-o", filepath.Join(tmp, "server"), ".")
			replace := map[string]string{}
			for _, name := range []string{"common", project} {
				probe, err := filepath.Abs(filepath.Join("testdata", name+"_test.go"))
				if err != nil {
					t.Fatal(err)
				}
				replace[filepath.Join(dir, "probe_"+name+"_test.go")] = probe
			}
			overlay, err := json.Marshal(map[string]any{"Replace": replace})
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(tmp, "overlay.json")
			if err := os.WriteFile(file, overlay, 0600); err != nil {
				t.Fatal(err)
			}
			out := run("test", "-v", "-count=1", "-overlay", file, "./...")
			if !strings.Contains(out, "--- PASS: TestHTTP (") {
				t.Fatalf("missing HTTP probe: %s", out)
			}
			reported++
			t.Logf("base=%s head=%s HTTP passed", repo.BaseSHA, repo.SHA)
		})
	}
	if !t.Failed() && reported == len(versions) {
		checkAnswers(t, project)
	}
}
