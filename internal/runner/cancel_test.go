package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

// Re-execute this test as a synthetic provider and its long-lived child.
// The readiness file is written by the descendant after it has started.
func TestT18_ProcessGroup(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestT18_ProcessGroup$"}
	switch os.Getenv("TASKCHECK_PROCESS_FIXTURE") {
	case "parent":
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"TASKCHECK_PROCESS_FIXTURE=child"}
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		return
	case "child":
		if err := os.WriteFile("ready", []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Second)
		return
	}
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := (Local{}).Execute(ctx, Command{Path: bin, Dir: dir, Args: args, Env: []string{"TASKCHECK_PROCESS_FIXTURE=parent"}, Limit: 1024})
		done <- err
	}()
	var pid int
	for pid == 0 {
		select {
		case err := <-done:
			t.Fatalf("early termination %v", err)
		case <-time.After(10 * time.Millisecond):
			data, _ := os.ReadFile(filepath.Join(dir, "ready"))
			pid, _ = strconv.Atoi(string(data))
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for range 200 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("descendant survived cancellation")
}
