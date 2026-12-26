package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// A host Bash call is limited to minutes, a run takes longer. The host starts
// review and plan with TASKCHECK_DETACH naming the result file: TaskCheck
// starts a copy of itself in a new session and answers at once with the
// request id. The copy runs the command and saves "exit code\nsummary" in
// the result file, which status reads. The owner is not involved until then.

var requestKey = regexp.MustCompile(`^[a-z0-9]{26}$`)

// detachable is a review or plan run for a host, bound to a request id.
func detachable(args []string) (string, bool) {
	if len(args) == 0 || args[0] != "review" && args[0] != "plan" || slices.Contains(args, "--dry-run") {
		return "", false
	}
	format, key := "", ""
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--format":
			format = args[i+1]
		case "--request-id":
			key = args[i+1]
		}
	}
	return key, format == "host-summary" && requestKey.MatchString(key)
}

// resultPath accepts only "<key>.result" inside an existing directory owned
// by this user, outside any repository the run may read.
func resultPath(path, key string) bool {
	if !filepath.IsAbs(path) || filepath.Base(path) != key+".result" {
		return false
	}
	info, err := os.Lstat(filepath.Dir(path))
	if err != nil || !info.IsDir() {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid() && info.Mode().Perm()&0022 == 0
}

// detach starts the run in the background and prints the start summary.
func detach(args []string, path string, stdin *os.File, out io.Writer) int {
	key, ok := detachable(args)
	if !ok || !resultPath(path, key) {
		fmt.Fprintln(out, `{"reason":"error","exit_code":2}`)
		return 2
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintln(out, `{"reason":"error","exit_code":4}`)
		return 4
	}
	env := []string{"TASKCHECK_RESULT=" + path}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TASKCHECK_DETACH=") && !strings.HasPrefix(kv, "TASKCHECK_RESULT=") {
			env = append(env, kv)
		}
	}
	cmd := exec.Command(self, args...)
	cmd.Env, cmd.Stdin = env, stdin
	// A new session: the host may end its process group when the call returns.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err = cmd.Start(); err != nil {
		fmt.Fprintln(out, `{"reason":"error","exit_code":4}`)
		return 4
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	_ = writeAtomic(strings.TrimSuffix(path, ".result")+".pid", []byte(pid+"\n"))
	_ = cmd.Process.Release()
	fmt.Fprintf(out, "{\"state\":\"started\",\"request_id\":%q,\"exit_code\":0}\n", key)
	return 0
}

// saveResult stores the exit code and the one-line summary of a detached run.
func saveResult(path string, code int, summary []byte) error {
	if len(summary) == 0 || bytes.Count(summary, []byte("\n")) > 1 {
		code = failedCode(code)
		summary = []byte(hostError(errors.New("no summary"), code) + "\n")
	}
	return writeAtomic(path, append([]byte(strconv.Itoa(code)+"\n"), summary...))
}

func failedCode(code int) int {
	if code == 0 {
		return 4
	}
	return code
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
