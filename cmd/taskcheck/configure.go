package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/runner"
	"gopkg.in/yaml.v3"
)

func availablePresets(repo string) []string {
	names := []string{}
	for _, name := range []string{"claude", "codex"} {
		if _, err := runner.TrustedBinary(repo, name); err == nil {
			names = append(names, name)
		}
	}
	if len(names) == 2 {
		names = append(names, "pair", "delegate")
	}
	return names
}

func preset(name string) ([]byte, error) {
	c := config.Defaults()
	c.Profiles = map[string]config.Profile{}
	add := func(id, family, adapter string) {
		c.Profiles[id] = config.Profile{Family: family, Adapter: adapter, Model: "default", Auth: "cli", Capabilities: []string{"text", "structured"}, MaxParallel: 1}
		c.Privacy.AllowedProfiles = append(c.Privacy.AllowedProfiles, id)
	}
	o := &c.Orchestration
	switch name {
	case "claude":
		add("solo", "claude", "claude-code")
	case "codex":
		add("solo", "codex", "codex-cli")
	case "pair", "delegate":
		add("claude", "claude", "claude-code")
		add("codex", "codex", "codex-cli")
		c.Limits.Parallel, c.Limits.MaxCalls = 2, 24
	default:
		return nil, errors.New("unsupported: preset")
	}
	o.Orchestrator = c.Privacy.AllowedProfiles[0]
	o.Extractor, o.Auditor = o.Orchestrator, o.Orchestrator
	o.Reviewers = c.Privacy.AllowedProfiles
	if name == "pair" {
		o.Mode = "matrix"
	} else if name == "delegate" {
		o.Reviewers = []string{"codex"}
	}
	c.Privacy.HostOutput = "summary"
	c.Checks.Mode = "auto"
	c.Checks.Allowed = []string{"go-tests", "card-viewer", "csv-viewer", "csv-authorized"}
	// Config's wire names and omission rules are defined by its JSON tags.
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]any
	if err := yaml.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	data, err := yaml.Marshal(fields)
	if err != nil {
		return nil, err
	}
	_, err = config.Parse(data)
	return data, err
}

func setupRequired(out io.Writer, repo string) (int, error) {
	return 2, json.NewEncoder(out).Encode(struct {
		State   string   `json:"state"`
		Presets []string `json:"presets"`
		Exit    int      `json:"exit_code"`
	}{"setup_required", availablePresets(repo), 2})
}

func configure(ctx context.Context, o options, in io.Reader, out io.Writer) (int, error) {
	if o.has("config out") || config.Dir() == "" {
		return 2, errors.New("unsupported: configure uses the user configuration directory")
	}
	names := availablePresets(".")
	name := o.get("preset")
	if name == "" {
		s := session{options: o, in: in}
		if !s.terminal() || len(names) == 0 {
			return 2, errors.New("unsupported: укажите --preset для установленного CLI")
		}
		fmt.Fprintln(o.diag, "Выбранные CLI получат задачу, метаданные и фрагменты кода. Возможны расходы по подписке. Хост получит сводку.")
		fmt.Fprintln(o.diag, "pair — оба ревьюера, delegate — Claude планирует и проверяет требования, Codex делает ревью.")
		fmt.Fprintf(o.diag, "Выберите %s (Enter — отмена) > ", strings.Join(names, ", "))
		answer, err := bufio.NewReader(in).ReadString('\n')
		if err != nil || strings.TrimSpace(answer) == "" {
			return 2, errors.New("настройка отменена")
		}
		name = strings.TrimSpace(answer)
	}
	if !slices.Contains(names, name) {
		return 2, errors.New("unsupported: недоступный пресет")
	}
	data, err := preset(name)
	if err != nil {
		return 2, err
	}
	dir := config.Dir()
	if err = os.MkdirAll(dir, 0700); err != nil {
		return 4, err
	}
	if !runner.Outside(".", dir) {
		return 2, errors.New("policy_denied: untrusted config directory")
	}
	path := filepath.Join(dir, "config.yaml")
	if existing, err := config.ReadFile(ctx, path); err == nil {
		if string(existing) != string(data) {
			return 2, errors.New("config.yaml уже существует")
		}
	} else if errors.Is(err, os.ErrNotExist) {
		f, err := os.CreateTemp(dir, ".config-*")
		if err != nil {
			return 4, err
		}
		defer os.Remove(f.Name())
		_, err = f.Write(data)
		if err = errors.Join(err, f.Close()); err != nil {
			return 4, err
		}
		// A concurrent setup must never replace an owner's existing grants.
		if err = os.Link(f.Name(), path); err != nil {
			return 2, err
		}
	} else {
		return 2, err
	}
	if o.has("format") && o.get("format") != "md" {
		_, err = fmt.Fprintln(out, `{"state":"configured","exit_code":0}`)
	} else {
		_, err = fmt.Fprintln(out, "Сохранена конфигурация", name, path)
	}
	return 0, err
}
