package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The test binary stands in for the installed CLI: a detached copy of it
// runs main, as the real binary would.
func TestMain(m *testing.M) {
	if os.Getenv("TASKCHECK_TEST_MAIN") == "1" {
		// A slow run: the detached copy starts its work a second later.
		time.Sleep(time.Second)
		main()
		return
	}
	os.Exit(m.Run())
}

func TestDetachedRun(t *testing.T) {
	t.Setenv("TASKCHECK_TEST_MAIN", "1")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // No configuration: setup_required.
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("TASKCHECK_CHILD", "")
	dir := t.TempDir()
	key := strings.Repeat("a", 26)
	path := filepath.Join(dir, key+".result")
	// The task comes on stdin, which the detached copy inherits.
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	args := []string{"review", "--task", "-", "--task-authority", "host", "--head", "HEAD", "--request-id", key, "--format", "host-summary"}
	var out bytes.Buffer
	start := time.Now()
	if code := detach(args, path, r, &out); code != 0 || out.String() != `{"state":"started","request_id":"`+key+`","exit_code":0}`+"\n" {
		t.Fatal(code, out.String())
	}
	if time.Since(start) > 900*time.Millisecond {
		t.Fatal("detach waited for the run")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("result before the run ended", err)
	}
	if _, err := os.Stat(filepath.Join(dir, key+".pid")); err != nil {
		t.Fatal("pid file", err)
	}
	if _, err = w.WriteString("synthetic task\n"); err != nil {
		t.Fatal(err)
	}
	w.Close()
	deadline := time.Now().Add(30 * time.Second)
	var data []byte
	for time.Now().Before(deadline) {
		if data, err = os.ReadFile(path); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	lines := strings.SplitN(string(data), "\n", 2)
	if len(lines) != 2 || lines[0] != "2" || !strings.HasPrefix(lines[1], `{"state":"setup_required"`) {
		t.Fatalf("result %q, %v", data, err)
	}
	// Only a review or plan for a host, bound to a request id, is detached,
	// and the result goes only to "<key>.result" in a private directory.
	for _, bad := range []struct {
		args []string
		path string
	}{
		{[]string{"status", "--request-id", key, "--format", "host-summary"}, path},
		{[]string{"review", "--request-id", key, "--format", "json"}, path},
		{[]string{"plan", "--dry-run", "--request-id", key, "--format", "host-summary"}, path},
		{args, filepath.Join(dir, "other.result")},
		{args, "relative/" + key + ".result"},
	} {
		out.Reset()
		if code := detach(bad.args, bad.path, r, &out); code == 0 || strings.Contains(out.String(), "started") {
			t.Fatal(bad, out.String())
		}
	}
}
