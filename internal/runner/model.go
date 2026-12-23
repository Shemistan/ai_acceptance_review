package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Executor keeps the environment and both output streams explicit. Unlike
// Process, it has no default PATH, HOME, working directory or credentials.
type Executor interface {
	Execute(context.Context, Command) (Output, error)
}

type Command struct {
	Path, Dir string
	Args, Env []string
	Input     []byte
	Limit     int
}

type Output struct {
	Stdout, Stderr []byte
}

func Outside(project, path string) bool {
	root, err := filepath.EvalSymlinks(project)
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || !filepath.IsAbs(resolved) {
		return false
	}
	rel, err := filepath.Rel(abs, resolved)
	return err == nil && !filepath.IsLocal(rel)
}

func TrustedBinary(project, name string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil || !Outside(project, path) {
		return "", errors.New("untrusted executable")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return "", errors.New("untrusted executable")
	}
	return path, nil
}

func (Local) Execute(ctx context.Context, spec Command) (Output, error) {
	if !filepath.IsAbs(spec.Path) || !filepath.IsAbs(spec.Dir) || len(spec.Env) == 0 || spec.Limit < 1 {
		return Output{}, errors.New("invalid isolated process")
	}
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	cmd.Dir, cmd.Env, cmd.Stdin = spec.Dir, spec.Env, bytes.NewReader(spec.Input)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out, diag := &limited{max: spec.Limit}, &limited{max: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, diag
	err := cmd.Run()
	if ctx.Err() != nil {
		return Output{}, ctx.Err()
	}
	return Output{out.buf.Bytes(), diag.buf.Bytes()}, err
}
