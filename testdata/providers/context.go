// A synthetic CLI. Its transport is a private pipe, never a model endpoint.
// Only presence bits and tool names cross the observation boundary.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
)

func main() {
	args := os.Args[1:]
	if !slices.Contains(args, "read-only") || !slices.Contains(args, `approval_policy="never"`) || args[len(args)-1] != "-" {
		os.Exit(2)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(2)
	}
	home := os.Getenv("CODEX_HOME")
	observed := struct {
		Stdin    bool     `json:"stdin"`
		External []string `json:"external_sources"`
		Tools    []string `json:"tools"`
	}{bytes.Contains(input, []byte(os.Getenv("STDIN_MARK"))), []string{}, []string{}}
	for _, file := range []string{"AGENTS.override.md", "AGENTS.md", "sessions/neighbor", "other.png", "connector"} {
		data, _ := os.ReadFile(filepath.Join(home, file))
		if bytes.Contains(data, []byte(os.Getenv("CONTEXT_MARK"))) {
			observed.External = append(observed.External, file)
		}
	}
	for _, feature := range []string{"shell_tool", "apps", "view_image", "multi_agent", "goals"} {
		if !slices.Contains(args, "features."+feature+"=false") {
			observed.Tools = append(observed.Tools, feature)
		}
	}
	if err = json.NewEncoder(os.Stdout).Encode(observed); err != nil {
		os.Exit(2)
	}
}
