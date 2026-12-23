// Package runner isolates read-only subprocesses from the caller's environment.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"syscall"
	"time"
)

type Process interface {
	Run(ctx context.Context, dir, name string, input []byte, args ...string) ([]byte, error)
}

type Local struct{}

type limited struct {
	buf bytes.Buffer
	max int
}

func (b *limited) Write(p []byte) (int, error) {
	if len(p) > b.max-b.buf.Len() {
		return 0, errors.New("process output limit exceeded")
	}
	return b.buf.Write(p)
}

func (Local) Run(ctx context.Context, dir, name string, input []byte, args ...string) ([]byte, error) {
	bin, err := exec.LookPath(name)
	if err != nil {
		return nil, err
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil || !filepath.IsAbs(bin) {
		return nil, errors.New("untrusted executable")
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if rel, err := filepath.Rel(root, bin); err != nil || filepath.IsLocal(rel) {
		return nil, errors.New("executable inside project")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = root
	cmd.Stdin = bytes.NewReader(input)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "TASKCHECK_CHILD=1"}
	if name != "git" {
		home, err := os.MkdirTemp("", "taskcheck-doctor-*")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(home)
		cmd.Dir = home
		cmd.Env = append(cmd.Env, "HOME="+home, "CODEX_HOME="+home, "CLAUDE_CONFIG_DIR="+home, "DISABLE_TELEMETRY=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	out := &limited{max: 16 << 20}
	cmd.Stdout = out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out.buf.Bytes(), nil
}
