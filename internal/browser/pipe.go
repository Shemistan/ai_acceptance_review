// Package browser implements the narrow CDP operations used by web checks.
package browser

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// CDPTransport carries one JSON object per message. Close must unblock Read.
// The session serializes writes and reads independently.
type CDPTransport interface {
	Write(context.Context, []byte) error
	Read() ([]byte, error)
	Close() error
}

var ErrUnsupported = errors.New("unsupported: OCI browser unavailable")
var ErrLaunch = errors.New("Chrome could not start")

func FindChrome(configured string) (string, error) {
	if configured == "" {
		configured = os.Getenv("TASKCHECK_CHROME")
	}
	names := []string{configured}
	if configured == "" {
		switch runtime.GOOS {
		case "darwin":
			names = []string{"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"}
		case "linux":
			names = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}
		}
	}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil && filepath.IsAbs(path) {
			return path, nil
		}
	}
	return "", fmt.Errorf("%w: executable not found, set TASKCHECK_CHROME", ErrLaunch)
}

type pipe struct {
	cmd     *exec.Cmd
	reader  *bufio.Scanner
	in, out *os.File
	dir     string
	cancel  context.CancelFunc
}

func startPipe(ctx context.Context, bin string) (*pipe, error) {
	dir, err := os.MkdirTemp("", "taskcheck-chrome-*")
	if err != nil {
		return nil, err
	}
	var files []*os.File
	defer func() {
		if err != nil {
			for _, f := range files {
				f.Close()
			}
			os.RemoveAll(dir)
		}
	}()
	childIn, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	files = append(files, childIn, out)
	in, childOut, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	files = append(files, in, childOut)
	ctx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(ctx, bin, "--remote-debugging-pipe", "--headless", "--user-data-dir="+dir,
		"--no-first-run", "--no-default-browser-check", "--disable-background-networking",
		"--disable-component-update", "--disable-sync", "--disable-extensions", "--no-proxy-server",
		"--disable-default-apps", "--disable-breakpad", "--no-startup-window")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin", "LANG=en_US.UTF-8"}
	cmd.ExtraFiles = []*os.File{childIn, childOut}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err = cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	childIn.Close()
	childOut.Close()
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 64<<20)
	scanner.Split(splitMessage)
	return &pipe{cmd: cmd, in: in, out: out, reader: scanner, dir: dir, cancel: cancel}, nil
}

func splitMessage(data []byte, atEOF bool) (int, []byte, error) {
	if i := bytes.IndexByte(data, 0); i >= 0 {
		return i + 1, data[:i], nil
	}
	if atEOF && len(data) > 0 {
		return 0, nil, errors.New("truncated CDP message")
	}
	return 0, nil, nil
}

func (p *pipe) Read() ([]byte, error) {
	if p.reader.Scan() {
		return p.reader.Bytes(), nil
	}
	if err := p.reader.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("Chrome closed CDP pipe")
}

func (p *pipe) Write(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(5 * time.Second)
	}
	if err := p.out.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err := p.out.Write(append(data, 0))
	return err
}

func (p *pipe) Close() error {
	p.cancel()
	p.out.Close()
	p.in.Close()
	p.cmd.Wait() // cancellation deliberately terminates the process group
	return os.RemoveAll(p.dir)
}
