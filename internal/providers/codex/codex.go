// Package codex separates Codex exec JSONL events from the final message.
package codex

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Adapter struct{}

func (Adapter) Spec() providers.Specification {
	return providers.Specification{Binary: "codex", Key: "CODEX_API_KEY", Help: []string{"exec", "--help"}, Login: []string{"login", "status"},
		Flags: []string{"--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--sandbox", "-c", "--json", "--output-schema", "--output-last-message"},
		// The auth of the owner's sign-in lives in CODEX_HOME, and so do the
		// global instructions: no flag or setting leaves them out.
		ConfigEnv: "CODEX_HOME", ConfigDefault: ".codex", Instructions: []string{"AGENTS.md", "AGENTS.override.md"}}
}

func (Adapter) Isolate([]string) []string { return nil }

func (Adapter) LoggedOut(out runner.Output) bool { return status(out, "Not logged in") }

// status reports whether one line of the output is exactly the given state.
// Codex may add unrelated warning lines, for example about PATH aliases.
func status(out runner.Output, state string) bool {
	found := false
	for line := range strings.Lines(string(out.Stdout) + "\n" + string(out.Stderr)) {
		switch line = strings.TrimSpace(line); {
		case line == state:
			found = true
		case strings.HasPrefix(line, "Logged in") || strings.HasPrefix(line, "Not logged in"):
			return false // Another or a second login state: not this one.
		}
	}
	return found
}

func (Adapter) LoggedIn(out runner.Output) bool { return status(out, "Logged in using ChatGPT") }

func (Adapter) Args(p config.Profile, dir string, schema []byte) ([]string, error) {
	path := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(path, schema, 0600); err != nil {
		return nil, err
	}
	args := []string{"exec", "--ephemeral", "--ignore-user-config", "--skip-git-repo-check", "--sandbox", "read-only"}
	for _, setting := range []string{`approval_policy="never"`, `web_search="disabled"`, "features.shell_tool=false", "features.apps=false", "features.view_image=false", "features.multi_agent=false", "features.goals=false",
		"features.memories=false", "features.hooks=false", "features.plugins=false", "skills.include_instructions=false", "project_doc_max_bytes=0"} {
		args = append(args, "-c", setting)
	}
	if p.Model != "default" {
		args = append(args, "--model", p.Model)
	}
	return append(args, "--json", "--output-schema", path, "--output-last-message", filepath.Join(dir, "final.json"), "-"), nil
}

func (Adapter) Parse(raw []byte, dir string, limit int) (providers.Completion, error) {
	var result providers.Completion
	bad := func() (providers.Completion, error) { return providers.Completion{}, providers.ErrInvalid }
	started, completed, thread := false, false, false
	var message string
	for line := range bytes.Lines(raw) {
		var fields map[string]json.RawMessage
		var event struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Usage struct {
				Input  *int `json:"input_tokens"`
				Output *int `json:"output_tokens"`
			} `json:"usage"`
		}
		if completed || schemas.Decode(line, &fields) != nil || json.Unmarshal(line, &event) != nil || fields["error"] != nil || fields["refusal"] != nil {
			return bad()
		}
		switch event.Type {
		case "thread.started":
			if thread || started {
				return bad()
			}
			thread = true
		case "turn.started":
			if started {
				return bad()
			}
			started = true
		case "item.started", "item.completed":
			if !started || event.Item.Type != "agent_message" && event.Item.Type != "reasoning" {
				return bad()
			}
			if event.Type == "item.completed" && event.Item.Type == "agent_message" {
				if message != "" || !json.Valid([]byte(event.Item.Text)) {
					return bad()
				}
				message = event.Item.Text
			}
		case "turn.completed":
			if !started {
				return bad()
			}
			completed = true
			if event.Usage.Input != nil && event.Usage.Output != nil {
				result.Tokens = new(*event.Usage.Input + *event.Usage.Output)
			}
		default: // Includes turn.failed, error and undeclared tool events.
			return bad()
		}
	}
	if !completed {
		return bad()
	}
	f, err := os.OpenFile(filepath.Join(dir, "final.json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return bad()
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return bad()
	}
	result.Result, err = io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(result.Result) > limit || len(bytes.TrimSpace(result.Result)) == 0 {
		return bad()
	}
	if message != "" && !bytes.Equal(bytes.TrimSpace([]byte(message)), bytes.TrimSpace(result.Result)) {
		return bad()
	}
	return result, nil
}
