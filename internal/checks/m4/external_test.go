package m4

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/sandbox"
	schemas "github.com/Shemistan/taskcheck/schemas/v1"
)

func cli(image string) CLI {
	return CLI{RunnerID: "fixture-cli", Image: image, Operation: "write", MaxBytes: 4096, Expected: CLIValues{Stdout: "written\n", Effects: 1}}
}

func TestT87_ExternalCLI(t *testing.T) {
	for _, tc := range []struct{ name, status, reason string }{
		{"ok", "satisfied", ""}, {"duplicate", "violated", "product_mismatch"}, {"exit", "violated", "product_mismatch"},
		{"stdout", "violated", "product_mismatch"}, {"stderr", "violated", "product_mismatch"},
		{"component", "invalid", "binding_mismatch"}, {"build", "invalid", "binding_mismatch"}, {"attempt", "invalid", "binding_mismatch"},
		{"sample", "invalid", "binding_mismatch"}, {"version", "invalid", "contract_drift"}, {"extra message", "invalid", "contract_drift"},
		{"unknown key", "invalid", "contract_drift"}, {"bad describe", "invalid", "contract_drift"}, {"duplicate key", "invalid", "contract_drift"},
		{"path", "invalid", "contract_drift"}, {"format", "invalid", "contract_drift"}, {"size", "invalid", "contract_drift"},
		{"too large", "invalid", "contract_drift"}, {"empty", "invalid", "contract_drift"}, {"missing", "not_verified", "unsupported"},
		{"adapter exit", "not_verified", "environment_error"}, {"skip", "not_verified", "missing_operation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, target, e := setup(t)
			c := cli(digest([]byte("cli")))
			e.missing = tc.name == "missing"
			e.run = func(s sandbox.ContainerSpec) (string, int, error) {
				if s.NetworkMode != "none" || s.Image != c.Image || len(s.Args) != 1 {
					t.Fatal(s)
				}
				var m map[string]any
				if err := schemas.Decode([]byte(s.Args[0]), &m); err != nil {
					t.Fatal(err)
				}
				if len(e.specs) == 1 {
					if m["message"] != "describe" {
						t.Fatal(m)
					}
					m["message"], m["contract"], m["operation"], m["input"] = "description", "check-runner-v1", "write", "fixture_id"
					m["environment"], m["identity"], m["kind"] = "oci", "sha256", "behavior"
					m["outputs"] = []string{"stdout", "stderr", "exit", "effects"}
					if tc.name == "bad describe" {
						m["identity"] = "tag"
					}
					raw, _ := json.Marshal(m)
					return string(raw), 0, nil
				}
				if m["message"] != "run" || m["component"] != target.Subject || m["attempt_id"] != target.Attempt || m["fixture"] != target.Fixture {
					t.Fatal(m)
				}
				m["message"] = "observed"
				got := map[string]any{"stdout": "written\n", "stderr": "", "exit": 0, "effects": 1}
				artifact := map[string]any{"name": "effect.txt", "media_type": "text/plain", "size": 7, "text": "sample\n"}
				m["observations"], m["skip_reason"], m["artifacts"] = got, "", []any{artifact}
				switch tc.name {
				case "duplicate":
					got["effects"] = 2
				case "stdout":
					got["stdout"] = "unexpected"
				case "stderr":
					got["stderr"] = "diagnostic"
				case "exit":
					got["exit"] = 3
				case "component":
					m["component"] = "other"
				case "build":
					m["build_digest"] = digest([]byte("foreign"))
				case "attempt":
					m["attempt_id"] = "old"
				case "sample":
					m["sample"] = "control"
				case "version":
					m["protocol_version"] = "unknown"
				case "unknown key":
					m["verdict"] = "accepted"
				case "path":
					artifact["name"] = "../effect.txt"
				case "size":
					artifact["size"] = 3
				case "format":
					artifact["media_type"] = "application/octet-stream"
				case "too large":
					got["stdout"] = strings.Repeat("x", c.MaxBytes)
				case "empty":
					delete(got, "effects")
				case "adapter exit":
					return "failed", 1, nil
				case "skip":
					m["observations"], m["skip_reason"], m["artifacts"] = nil, "missing_operation", []any{}
				}
				raw, _ := json.Marshal(m)
				if tc.name == "extra message" {
					return string(raw) + "\n{}", 0, nil
				}
				if tc.name == "duplicate key" {
					return `{"sample":"candidate",` + string(raw[1:]), 0, nil
				}
				return string(raw), 0, nil
			}
			result := r.External(t.Context(), target, c)
			check(t, result, tc.status, tc.reason)
			if e.missing {
				if len(e.specs) > 0 {
					t.Fatal("ran missing image")
				}
				return
			}
			if e.reaps != 1 || e.networks != 0 || e.images != 0 {
				t.Fatal("unexpected lifecycle")
			}
			if result.Observation.Confirmed {
				data, _ := json.Marshal(result.Evidence)
				if strings.Contains(string(data), "diagnostic") || strings.Contains(string(data), "written") {
					t.Fatal("raw stream retained")
				}
			}
		})
	}
}
