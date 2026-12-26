package m4

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

const maskDir = "../../../testdata/m4exec/mask"

func maskFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	for _, name := range []string{"go.mod", "mask.go", "mask_test.go"} {
		data, err := os.ReadFile(filepath.Join(maskDir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = data
	}
	return files
}

func maskPatch(name string) Mutation {
	return Mutation{File: "mask.go", Before: `return "***"`, After: "return phone", Package: ".", Test: name, Arch: "arm64"}
}

type builder struct {
	t          *testing.T
	dir        string
	buildError bool
}

func (b *builder) Build(_ context.Context, q gobuild.Request) (gobuild.Binary, error) {
	if !q.Test || q.Package != "." || q.Arch != "arm64" || q.Snapshot == maskDir {
		b.t.Fatal(q)
	}
	b.dir = q.Snapshot
	src, err := os.ReadFile(filepath.Join(q.Snapshot, "mask.go"))
	if err != nil {
		b.t.Fatal(err)
	}
	if b.buildError && bytes.Contains(src, []byte("return phone")) {
		return gobuild.Binary{}, errors.New("compile")
	}
	return testBinary(string(src)), nil
}

func TestT56_Mutations(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"disabled", "disabled"}, {"strong", "detected"}, {"weak", "survived"}, {"wrong build", "invalid"},
		{"compile", "build_error"}, {"no engine", "not_observed"}, {"cached", "invalid"}, {"timeout", "timeout"},
		{"no test", "invalid"}, {"bad patch", "invalid"}, {"bad path", "invalid"}, {"original fails", "not_observed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, target, e := setup(t)
			files := maskFiles(t)
			before := domain.Digest(files)
			p := maskPatch("TestStrong")
			p.Enabled = tc.name != "disabled"
			if tc.name == "weak" {
				p.Test = "TestWeak"
			}
			if tc.name == "bad patch" {
				p.Before = "missing"
			}
			if tc.name == "bad path" {
				p.File = "../mask.go"
			}
			if tc.name == "no engine" {
				r.Engine = nil
			}
			b := &builder{t: t, buildError: tc.name == "compile"}
			r.Builder = b
			if tc.name != "wrong build" {
				target.Units["app"] = evidence.Unit{Revision: "head", Digest: digest(files["mask.go"])}
			}
			e.run = func(s sandbox.ContainerSpec) (string, int, error) {
				want := append(gobuild.TestArgs(), "-test.run=^"+p.Test+"$")
				if s.NetworkMode != "none" || !slices.Equal(s.Args, want) {
					t.Fatal(s)
				}
				exit, status := 0, "PASS"
				if tc.name == "original fails" || s.Image != target.Units["app"].Digest && p.Test == "TestStrong" {
					exit, status = 1, "FAIL"
				}
				if tc.name == "no test" {
					return "PASS", 0, nil
				}
				out := fmt.Sprintf("\x16=== RUN   %s\n\x16--- %s: %s (0.00s)\n", p.Test, status, p.Test)
				if tc.name == "cached" {
					out += "(cached)\n"
				}
				return out, exit, nil
			}
			ctx := t.Context()
			if tc.name == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Unix(1, 0))
				defer cancel()
			}
			result := r.Mutate(ctx, target, p, files)
			if result.Outcome != tc.want || result.Sample != "mutant" || result.CleanupFailed {
				t.Fatal(result)
			}
			if result.Outcome == "detected" || result.Outcome == "survived" {
				if result.Snapshot == target.SnapshotID || result.MutantDigest == result.OriginalDigest || e.reaps != 1 || e.images != 2 {
					t.Fatal(result)
				}
			}
			if !p.Enabled && (e.images != 0 || b.dir != "") {
				t.Fatal("mutation ran by default")
			}
			if b.dir != "" {
				if _, err := os.Stat(b.dir); !os.IsNotExist(err) {
					t.Fatal("temporary copy survived")
				}
			}
			if before != domain.Digest(files) || before != domain.Digest(maskFiles(t)) {
				t.Fatal("snapshot or source changed")
			}
		})
	}
}
