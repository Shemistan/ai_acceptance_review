package gobuild

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func module(t *testing.T, extra string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod":       "module example.test/fixture\n\ngo 1.24\n" + extra,
		"main.go":      "package main\nfunc main() { panic(\"must not run\") }\n",
		"main_test.go": "package main\nimport \"testing\"\nfunc TestFixture(t *testing.T) { panic(\"must not run\") }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestT24_BuildLinuxBinaries(t *testing.T) {
	t.Setenv("GOFLAGS", "-toolexec=/missing")
	t.Setenv("GOWORK", "/missing")
	dir := module(t, "")
	for _, test := range []bool{false, true} {
		b, err := (Builder{}).Build(t.Context(), Request{Snapshot: dir, Package: ".", Arch: "arm64", Test: test})
		if err != nil {
			t.Fatal(err)
		}
		if len(b.Data) == 0 || b.Digest != fmt.Sprintf("sha256:%x", sha256.Sum256(b.Data)) || !strings.HasPrefix(b.Toolchain, "go1.") {
			t.Fatal("missing binary metadata")
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatalf("snapshot changed: %v, %v", files, err)
	}
}

type inspector struct {
	t        *testing.T
	src, dir string
}

func (i *inspector) Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	if dir == i.src {
		i.t.Fatal("building in snapshot")
	}
	i.dir = dir
	tmp := filepath.Dir(dir)
	for _, kv := range []string{"HOME=" + tmp, "GOCACHE=" + filepath.Join(tmp, "cache"), "GOENV=off", "GOWORK=off", "GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=-mod=readonly", "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0", "GOMODCACHE=/trusted/cache"} {
		if !slices.Contains(env, kv) {
			i.t.Fatalf("missing %s", kv)
		}
	}
	for _, s := range env {
		if strings.Contains(s, "SECRET") || strings.Contains(s, "toolexec") {
			i.t.Fatal("inherited environment")
		}
	}
	switch args[0] {
	case "env":
		return []byte("go1.27.5"), nil
	case "mod":
		return []byte("{}"), nil
	}
	if !slices.Equal(args[:2], []string{"test", "-c"}) {
		i.t.Fatal(args)
	}
	return nil, context.Canceled
}

func TestT24_PrivateBuild(t *testing.T) {
	t.Setenv("SECRET", "SECRET")
	dir := module(t, "")
	p := &inspector{t: t, src: dir}
	b := Builder{Process: p, ModCache: "/trusted/cache"}
	_, err := b.Build(t.Context(), Request{Snapshot: dir, Package: ".", Arch: "amd64", Test: true})
	if err != context.Canceled || p.dir == "" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(p.dir)); !os.IsNotExist(err) {
		t.Fatal("build directory leaked")
	}
}

func TestT24_RejectUnsafeInputs(t *testing.T) {
	for _, tc := range []struct{ extra, pkg, want string }{
		{"toolchain go1.99.0\n", ".", "toolchain"},
		{"replace example.test/m => ../outside\n", ".", "replace"},
		{"", "../outside", "local Go package"},
		{"", "-x/../../outside", "local Go package"},
	} {
		_, err := (Builder{}).Build(t.Context(), Request{Snapshot: module(t, tc.extra), Package: tc.pkg, Arch: "amd64"})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	dir := module(t, "")
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err := (Builder{}).Build(t.Context(), Request{Snapshot: dir, Package: ".", Arch: "amd64"}); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatal(err)
	}
}

func TestT24_RejectHostInputs(t *testing.T) {
	for _, tc := range []struct{ name, want string }{
		{"unexpected.s", "assembly"},
		{"go", "untrusted Go executable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := module(t, "")
			if err := os.WriteFile(filepath.Join(dir, tc.name), []byte("fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			_, err := (Builder{}).Build(t.Context(), Request{Snapshot: dir, Package: ".", Arch: "amd64"})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
		})
	}
}
