package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	schemas "github.com/Shemistan/taskcheck/schemas/v1"
)

// The only child is this trusted synthetic test program.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "write" {
		main()
		return
	}
	os.Exit(m.Run())
}
func TestT87_SyntheticCLI(t *testing.T) {
	q := map[string]any{"protocol_version": protocol, "runner_id": runner, "message": "run", "operation": "write", "fixture": "sample",
		"timeout_ms": float64(10000), "max_bytes": 4096, "run_id": "run", "scenario_id": "scenario", "attempt_id": "attempt", "unit_id": "app",
		"sample": "candidate", "snapshot_id": "snap", "revision": "head", "component": "wrong", "build_digest": "wrong"}
	if err := observe(q); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	if err = schemas.Validate("external_runner_v1", data); err != nil {
		t.Fatal(err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	obs := q["observations"].(map[string]any)
	if q["component"] != component || q["build_digest"] != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) ||
		obs["stdout"] != "written\n" || obs["stderr"] != "" || obs["exit"] != 0 || obs["effects"] != 1 {
		t.Fatal(q)
	}
}
