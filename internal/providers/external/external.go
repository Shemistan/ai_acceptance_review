// Package external implements the local external-json-v1 model protocol.
package external

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

var _ providers.Provider = (*Adapter)(nil)

type probeResponse struct {
	Version      int      `json:"protocol_version"`
	Models       []string `json:"models"`
	Capabilities []string `json:"capabilities"`
}

type response struct {
	Version int             `json:"protocol_version"`
	Job     string          `json:"job_id"`
	Status  string          `json:"status"`
	Model   string          `json:"effective_model"`
	Result  json.RawMessage `json:"result"`
	Usage   struct {
		Tokens *int     `json:"tokens"`
		Cost   *float64 `json:"estimated_cost_usd"`
	} `json:"usage"`
	Error *string `json:"error"`
}

var results = map[string]string{
	"extract": "criteria", "audit": "requirements_audit", "plan": "planner_response",
	"review": "review_result", "skeptic": "adjudication", "arbiter": "adjudication",
}

func (a *Adapter) Probe(ctx context.Context, p config.Profile) (providers.Capabilities, error) {
	_, _, err := a.probe(ctx, p)
	if err != nil {
		return providers.Capabilities{}, err
	}
	return providers.Capabilities{Text: true, Structured: true, Local: true}, nil
}

// Probe without task data on every attempt, including direct calls to Run.
func (a *Adapter) probe(ctx context.Context, p config.Profile) (exchange, []string, error) {
	if p.Adapter != "external-json-v1" || p.Auth != "cli" || p.APIKeyEnv != "" ||
		strings.TrimSpace(p.Model) == "" || policy.Sensitive(p.Model) ||
		!slices.Contains(p.Capabilities, "text") || !slices.Contains(p.Capabilities, "structured") {
		return nil, nil, providers.ErrIncompatible
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	send, err := a.transport(ctx)
	if err != nil {
		return nil, nil, err
	}
	raw, err := send(ctx, "probe", []byte(`{"protocol_version":1}`), 256<<10)
	if err != nil {
		return nil, nil, err
	}
	var reply probeResponse
	if schemas.Decode(raw, &reply) != nil || schemas.Validate("external_json_v1_probe_response", raw) != nil ||
		!slices.Contains(reply.Capabilities, "text") || !slices.Contains(reply.Capabilities, "structured") ||
		(p.Model != "default" && !slices.Contains(reply.Models, p.Model)) {
		return nil, nil, providers.ErrIncompatible
	}
	return send, reply.Models, nil
}

func (a *Adapter) Run(ctx context.Context, req providers.Invocation) (providers.Completion, error) {
	var zero providers.Completion
	p, ok := a.Config.Profiles[req.Profile]
	if !ok || !slices.Contains(a.Config.Privacy.AllowedProfiles, req.Profile) {
		return zero, providers.ErrIncompatible
	}
	name := results[req.Purpose]
	if name == "" {
		return zero, providers.ErrUnsupported
	}
	limits := a.Config.Limits
	timeout, err := time.ParseDuration(limits.JobTimeout)
	if err != nil || timeout.Milliseconds() < 1 || limits.OutputBytes < 1 {
		return zero, providers.ErrIncompatible
	}
	input, err := json.Marshal(req)
	if err != nil || len(input) > limits.InputBytes || schemas.Decode(input, new(providers.Invocation)) != nil ||
		schemas.Validate("invocation", input) != nil || policy.SensitiveJSON(input) {
		return zero, providers.ErrInvalid
	}
	if !p.Allows(req.Purpose, len(input)) {
		return zero, providers.ErrIncompatible
	}
	schema, err := schemas.ModelResponse(name, req.Job)
	if err != nil {
		return zero, err
	}
	maxInput := limits.InputBytes
	if p.ContextBytes > 0 {
		maxInput = min(maxInput, p.ContextBytes)
	}
	payload, err := json.Marshal(map[string]any{
		"protocol_version": 1, "job_id": req.Job, "purpose": req.Purpose, "model": p.Model,
		"input": json.RawMessage(input), "schema_id": name, "schema": json.RawMessage(schema),
		"limits": map[string]any{"max_input_bytes": maxInput, "max_output_bytes": limits.OutputBytes, "timeout_ms": timeout.Milliseconds()},
	})
	if err != nil || schemas.Validate("external_json_v1_run_request", payload) != nil {
		return zero, providers.ErrInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	send, models, err := a.probe(ctx, p)
	if err != nil {
		return zero, err
	}
	raw, err := send(ctx, "run", payload, limits.OutputBytes)
	if err != nil {
		return zero, err
	}
	var reply response
	if schemas.Decode(raw, &reply) != nil || schemas.Validate("external_json_v1_run_response", raw) != nil ||
		reply.Job != req.Job || reply.Status != "ok" || !slices.Contains(models, reply.Model) ||
		(p.Model != "default" && reply.Model != p.Model) || strings.TrimSpace(reply.Model) == "" ||
		schemas.Validate(name, reply.Result) != nil || policy.SensitiveJSON(raw) {
		return zero, providers.ErrInvalid
	}
	return providers.Completion{Result: reply.Result, Model: reply.Model, Tokens: reply.Usage.Tokens, EstimatedCost: reply.Usage.Cost}, nil
}

var errUnavailable = errors.New("external-json-v1: unavailable")
