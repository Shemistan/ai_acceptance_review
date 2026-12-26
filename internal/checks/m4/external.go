package m4

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/policy"
	schemas "github.com/Shemistan/taskcheck/schemas/v1"
)

const Protocol = "external-runner-v1"

type CLI struct {
	RunnerID, Image, Operation string
	MaxBytes                   int
	Expected                   CLIValues
}

type CLIValues struct {
	Stdout  string `json:"stdout"`
	Stderr  string `json:"stderr"`
	Exit    int    `json:"exit"`
	Effects int    `json:"effects"`
}

type header struct {
	Protocol string `json:"protocol_version"`
	Runner   string `json:"runner_id"`
	Message  string `json:"message"`
}

type invocation struct {
	header
	Run       string `json:"run_id"`
	Snapshot  string `json:"snapshot_id"`
	Scenario  string `json:"scenario_id"`
	Attempt   string `json:"attempt_id"`
	Sample    string `json:"sample"`
	Component string `json:"component"`
	Unit      string `json:"unit_id"`
	Revision  string `json:"revision"`
	Build     string `json:"build_digest"`
	Operation string `json:"operation"`
	Fixture   string `json:"fixture"`
	TimeoutMS int64  `json:"timeout_ms"`
	MaxBytes  int    `json:"max_bytes"`
}

type description struct {
	header
	Contract    string   `json:"contract"`
	Operation   string   `json:"operation"`
	Input       string   `json:"input"`
	Outputs     []string `json:"outputs"`
	Environment string   `json:"environment"`
	Identity    string   `json:"identity"`
	Kind        string   `json:"kind"`
}

type reply struct {
	invocation
	Observations *CLIValues `json:"observations"`
	Artifacts    []struct {
		Name string `json:"name"`
		Type string `json:"media_type"`
		Text string `json:"text"`
		Size int    `json:"size"`
	} `json:"artifacts"`
	Skip string `json:"skip_reason"`
}

// Each call is a fresh process. The adapter exit code is never the CLI exit.
func (j *job) exchange(ctx context.Context, c CLI, request, response any) bool {
	data, err := json.Marshal(request)
	if err != nil || len(data) > 8192 || policy.SensitiveJSON(data) || schemas.Validate("external_runner_v1", data) != nil {
		j.fail("invalid", "contract_drift")
		return false
	}
	out, stderr, exit, err := j.invoke(ctx, j.spec(c.Image, string(data)))
	if err != nil || exit != 0 {
		j.fail("not_observed", "environment_error")
		return false
	}
	if len(stderr) != 0 || len(out) > c.MaxBytes || schemas.Decode(out, response) != nil || schemas.Validate("external_runner_v1", out) != nil {
		j.fail("invalid", "contract_drift")
		return false
	}
	return true
}

// External checks a single declared CLI contract. Raw streams are compared
// in memory. Only matched fields and numerical effects enter evidence.
func (r Runner) External(ctx context.Context, t Target, c CLI) Result {
	return r.run(ctx, t, "external_cli", "stdout, stderr, exit and effect match", func(ctx context.Context, j *job) {
		if !identifier.MatchString(c.RunnerID) || len(t.Units) != 1 || len(t.Revisions) != 1 || t.Timeout < time.Millisecond ||
			c.MaxBytes < 1024 || c.MaxBytes > 65536 || c.Expected.Exit < 0 || c.Expected.Exit > 255 || c.Expected.Effects < 0 {
			j.fail("invalid", "binding_mismatch")
			return
		}
		if c.Operation != "write" {
			j.fail("not_observed", "unsupported")
			return
		}
		if !j.present(ctx, c.Image) {
			return
		}
		defer j.cleanup()
		env := &j.record.Environment
		env.ImageDigest, env.Toolchain, env.BuildLocation = c.Image, Protocol, "prebuilt"
		h := header{Protocol, c.RunnerID, "describe"}
		var desc description
		if !j.exchange(ctx, c, h, &desc) {
			return
		}
		h.Message = "description"
		if desc.header != h || desc.Operation != c.Operation {
			j.fail("invalid", "contract_drift")
			return
		}
		h.Message = "run"
		req := invocation{h, t.RunID, t.SnapshotID, t.Scenario, t.Attempt, t.Sample, t.Subject, t.Unit, t.Revision, t.Units[t.Unit].Digest, c.Operation, t.Fixture, t.Timeout.Milliseconds(), c.MaxBytes}
		var ans reply
		if !j.exchange(ctx, c, req, &ans) {
			return
		}
		req.Message = "observed"
		if ans.invocation != req {
			j.fail("invalid", "binding_mismatch")
			return
		}
		if ans.Skip != "" {
			if ans.Observations != nil || len(ans.Artifacts) > 0 {
				j.fail("invalid", "contract_drift")
				return
			}
			j.fail("not_observed", ans.Skip)
			return
		}
		if ans.Observations == nil {
			j.fail("invalid", "contract_drift")
			return
		}
		for _, a := range ans.Artifacts {
			if a.Size != len(a.Text) || a.Size > 4096 || strings.ContainsRune(a.Text, 0) || policy.Sensitive(a.Text) {
				j.fail("invalid", "contract_drift")
				return
			}
			// No path from the wire reaches the file system.
			j.details = struct{ ArtifactDigest string }{digest([]byte(a.Text))}
		}
		got, want := *ans.Observations, c.Expected
		j.record.Actual.Count, j.record.Actual.Exit = got.Effects, &got.Exit
		j.record.Actual.Flags = map[string]bool{"stdout": got.Stdout == want.Stdout, "stderr": got.Stderr == want.Stderr, "exit": got.Exit == want.Exit, "effects": got.Effects == want.Effects}
		j.compare(got == want)
	})
}
