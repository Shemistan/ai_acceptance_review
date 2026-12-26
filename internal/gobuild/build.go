// Package gobuild compiles a single package from a sanitized snapshot.
// The resulting Linux executable is data. It must only run in the sandbox.
package gobuild

import (
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Request struct {
	Snapshot, Package, Arch string
	Test                    bool
}

type Binary struct {
	Data              []byte
	Digest, Toolchain string
}

type Process interface {
	Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error)
}

type Builder struct {
	Process Process
	// ModCache is the trusted, pre-populated module cache.
	ModCache string
}

func (b Builder) Build(ctx context.Context, req Request) (Binary, error) {
	machine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[req.Arch]
	if machine == 0 {
		return Binary{}, errors.New("unsupported: Docker architecture")
	}
	pkg := strings.TrimPrefix(req.Package, "./")
	if !filepath.IsLocal(pkg) || filepath.Clean(pkg) != pkg || strings.ContainsAny(pkg, "@\\\x00\r\n") || strings.Contains(pkg, "...") {
		return Binary{}, errors.New("expected one local Go package")
	}
	if b.Process == nil {
		proc, err := resolveGo(req.Snapshot)
		if err != nil {
			return Binary{}, err
		}
		b.Process = proc
	}
	if b.ModCache == "" {
		b.ModCache = defaultModCache()
	}
	if !filepath.IsAbs(b.ModCache) {
		return Binary{}, errors.New("GOMODCACHE must be absolute")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	tmp, err := os.MkdirTemp("", "taskcheck-go-*")
	if err != nil {
		return Binary{}, err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "src")
	if err := copySnapshot(ctx, req.Snapshot, dir); err != nil {
		return Binary{}, err
	}
	env := []string{
		"PATH=/usr/bin:/bin", "HOME=" + tmp, "TMPDIR=" + tmp, "GOCACHE=" + filepath.Join(tmp, "cache"),
		"GOMODCACHE=" + b.ModCache, "GOENV=off", "GOWORK=off", "GOFLAGS=-mod=readonly",
		"GOTOOLCHAIN=local", "GOPROXY=off", "GOVCS=*:off", "GOAUTH=off",
		"GOOS=linux", "GOARCH=" + req.Arch, "CGO_ENABLED=0",
	}
	raw, err := b.Process.Run(ctx, dir, env, "env", "GOVERSION")
	if err != nil {
		return Binary{}, err
	}
	toolchain := strings.TrimSpace(string(raw))
	if !version.IsValid(toolchain) {
		return Binary{}, errors.New("unsupported: unknown Go toolchain")
	}
	// Parse the module with Go's grammar before resolving any dependencies.
	raw, err = b.Process.Run(ctx, dir, env, "mod", "edit", "-json", "go.mod")
	if err != nil {
		return Binary{}, err
	}
	if err := validateModule(raw, toolchain); err != nil {
		return Binary{}, err
	}
	out := filepath.Join(tmp, "candidate")
	args := []string{"build"}
	if req.Test {
		args = []string{"test", "-c"}
	}
	args = append(args, "-buildvcs=false", "-trimpath", "-o", out, "./"+pkg)
	if _, err := b.Process.Run(ctx, dir, env, args...); err != nil {
		return Binary{}, err
	}
	f, err := os.Open(out)
	if req.Test && errors.Is(err, os.ErrNotExist) {
		return Binary{}, errors.New("unsupported: no Go test files")
	}
	if err != nil {
		return Binary{}, err
	}
	defer f.Close()
	const maxBinary = 128 << 20
	data, err := io.ReadAll(io.LimitReader(f, maxBinary+1))
	if err != nil {
		return Binary{}, err
	}
	if len(data) > maxBinary {
		return Binary{}, errors.New("Go binary size limit exceeded")
	}
	exe, err := elf.NewFile(bytes.NewReader(data))
	if err != nil || exe.Machine != machine || exe.Type != elf.ET_EXEC {
		return Binary{}, errors.New("unsupported: expected a Linux executable")
	}
	return Binary{Data: data, Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data)), Toolchain: toolchain}, nil
}

func validateModule(raw []byte, local string) error {
	var mod struct {
		Go, Toolchain string
		Replace       []struct {
			New struct{ Path, Version string }
		}
	}
	if err := json.Unmarshal(raw, &mod); err != nil {
		return err
	}
	for _, v := range []string{"go" + mod.Go, mod.Toolchain} {
		if v != "" && v != "go" && v != "default" && (!version.IsValid(v) || version.Compare(v, local) > 0) {
			return fmt.Errorf("unsupported: go.mod requires toolchain %q, local %s, downloads disabled", v, local)
		}
	}
	for _, r := range mod.Replace {
		if r.New.Version == "" && !filepath.IsLocal(r.New.Path) {
			return errors.New("unsupported: go.mod replace outside snapshot")
		}
	}
	return nil
}

func defaultModCache() string {
	if cache := os.Getenv("GOMODCACHE"); cache != "" {
		return cache
	}
	gopath, _, _ := strings.Cut(os.Getenv("GOPATH"), string(os.PathListSeparator))
	if gopath == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		gopath = filepath.Join(home, "go")
	}
	return filepath.Join(gopath, "pkg", "mod")
}

type localGo struct{ bin string }

func resolveGo(snapshot string) (Process, error) {
	bin, err := exec.LookPath("go")
	if err != nil || !filepath.IsAbs(bin) {
		return nil, errors.New("unsupported: local Go unavailable")
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return nil, err
	}
	src, err := filepath.Abs(snapshot)
	if err != nil {
		return nil, err
	}
	src, err = filepath.EvalSymlinks(src)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(src, bin); err != nil || filepath.IsLocal(rel) {
		return nil, errors.New("untrusted Go executable inside snapshot")
	}
	return localGo{bin: bin}, nil
}

type output struct{ buf bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if o.buf.Len()+len(p) > 4<<20 {
		return 0, errors.New("Go output limit exceeded")
	}
	return o.buf.Write(p)
}

func (g localGo) Run(ctx context.Context, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, g.bin, args...)
	cmd.Dir, cmd.Env = dir, env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	var stdout, stderr output
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Compiler diagnostics can contain arbitrary source text and host paths.
		return nil, fmt.Errorf("go %s (local toolchain, offline): %w", args[0], err)
	}
	return stdout.buf.Bytes(), nil
}
