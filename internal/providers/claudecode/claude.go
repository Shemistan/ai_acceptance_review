// Package claudecode implements the non-interactive Claude Code protocol.
package claudecode

import (
	"encoding/json"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Adapter struct{}

func (Adapter) Spec() providers.Specification {
	return providers.Specification{Binary: "claude", Key: "ANTHROPIC_API_KEY", Help: []string{"--help"}, Login: []string{"auth", "status"},
		Flags: []string{"-p", "--restricted", "--no-session-persistence", "--output-format", "--json-schema", "--tools", "--disallowedTools", "--strict-mcp-config", "--permission-mode"}}
}
func (Adapter) LoggedIn(out runner.Output) bool {
	var auth struct {
		LoggedIn bool   `json:"loggedIn"`
		Method   string `json:"authMethod"`
	}
	return json.Unmarshal(out.Stdout, &auth) == nil && auth.LoggedIn && auth.Method == "claude.ai"
}
func (Adapter) Args(p config.Profile, _ string, schema []byte) ([]string, error) {
	args := []string{"-p", "--restricted", "--no-session-persistence", "--output-format", "json",
		"--json-schema", string(schema), "--tools", "", "--disallowedTools", "mcp__*", "--strict-mcp-config", "--permission-mode", "dontAsk"}
	if p.Auth == "api" {
		args = append(args, "--bare")
	}
	if p.Model != "default" {
		args = append(args, "--model", p.Model)
	}
	return args, nil
}

func (Adapter) Parse(raw []byte, _ string, _ int) (providers.Completion, error) {
	// CLI metadata is extensible. Enforce unique keys before projecting it.
	var fields map[string]json.RawMessage
	var r struct {
		Type       string          `json:"type"`
		Subtype    string          `json:"subtype"`
		Error      *bool           `json:"is_error"`
		Stop       string          `json:"stop_reason"`
		Structured json.RawMessage `json:"structured_output"`
		Cost       *float64        `json:"total_cost_usd"`
		Model      string          `json:"model"`
		Usage      struct {
			Input  *int `json:"input_tokens"`
			Output *int `json:"output_tokens"`
		} `json:"usage"`
	}
	if schemas.Decode(raw, &fields) != nil || json.Unmarshal(raw, &r) != nil || r.Type != "result" || r.Subtype != "success" ||
		r.Error == nil || *r.Error || r.Stop != "" && r.Stop != "end_turn" || len(r.Structured) == 0 || r.Structured[0] != '{' {
		return providers.Completion{}, providers.ErrInvalid
	}
	for _, key := range []string{"refusal", "tool_use", "tool_calls", "error"} {
		if _, ok := fields[key]; ok {
			return providers.Completion{}, providers.ErrInvalid
		}
	}
	result := providers.Completion{Result: r.Structured, EstimatedCost: r.Cost, Model: r.Model}
	if r.Usage.Input != nil && r.Usage.Output != nil {
		result.Tokens = new(*r.Usage.Input + *r.Usage.Output)
	}
	return result, nil
}
