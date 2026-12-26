// Synthetic check-runner-v1 adapter and a tiny utility in one scratch binary.
// The adapter observes a separate child and reads the store after it exits.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"
)

const (
	protocol  = "external-runner-v1"
	runner    = "fixture-cli"
	component = "example"
	defective = false
)

func main() {
	if len(os.Args) == 3 && os.Args[1] == "write" {
		data := os.Args[2] + "\n"
		if defective {
			data += data
		}
		if os.WriteFile("effects", []byte(data), 0600) != nil {
			os.Exit(2)
		}
		fmt.Println("written")
		return
	}
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	var q map[string]any
	if json.Unmarshal([]byte(os.Args[1]), &q) != nil || q["protocol_version"] != protocol || q["runner_id"] != runner {
		os.Exit(2)
	}
	switch q["message"] {
	case "describe":
		q = map[string]any{"protocol_version": protocol, "runner_id": runner, "message": "description", "contract": "check-runner-v1",
			"operation": "write", "input": "fixture_id", "outputs": []string{"stdout", "stderr", "exit", "effects"},
			"environment": "oci", "identity": "sha256", "kind": "behavior"}
	case "run":
		if q["operation"] != "write" || observe(q) != nil {
			os.Exit(2)
		}
	default:
		os.Exit(2)
	}
	if json.NewEncoder(os.Stdout).Encode(q) != nil {
		os.Exit(2)
	}
}

func observe(q map[string]any) error {
	fixture, ok := q["fixture"].(string)
	timeout, valid := q["timeout_ms"].(float64)
	if !ok || !valid || timeout < 1 || timeout > 600000 {
		return fmt.Errorf("invalid input")
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		return err
	}
	q["component"], q["build_digest"] = component, fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	dir, err := os.MkdirTemp("", "fixture-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeout)*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "write", fixture)
	var out, stderr bytes.Buffer
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, []string{"GOCOVERDIR=" + dir}, &out, &stderr
	if err := cmd.Run(); err != nil && (cmd.ProcessState == nil || !cmd.ProcessState.Exited()) {
		return err
	}
	data, err := os.ReadFile(dir + "/effects")
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	count := 0
	for _, line := range bytes.Split(data, []byte("\n")) {
		if string(line) == fixture {
			count++
		}
	}
	q["message"], q["skip_reason"] = "observed", ""
	q["observations"] = map[string]any{"stdout": out.String(), "stderr": stderr.String(), "exit": cmd.ProcessState.ExitCode(), "effects": count}
	q["artifacts"] = []any{map[string]any{"name": "effect.txt", "media_type": "text/plain", "text": string(data), "size": len(data)}}
	return nil
}
