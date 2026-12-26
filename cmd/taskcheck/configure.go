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
	"strconv"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/providers"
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

func preset(name string) ([]byte, error) { return presetLogin(name, nil) }

// presetLogin builds a preset whose CLI profiles keep the sign-in mode chosen
// for their adapter. The owner's own sign-in is the default.
func presetLogin(name string, login map[string]string) ([]byte, error) {
	c := config.Defaults()
	c.Profiles = map[string]config.Profile{}
	add := func(id, family, adapter string) {
		mode := login[adapter]
		if mode == providers.LoginOwner {
			mode = ""
		}
		c.Profiles[id] = config.Profile{Family: family, Adapter: adapter, Model: "default", Auth: "cli", Capabilities: []string{"text", "structured"}, MaxParallel: 1, Login: mode}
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
		// Both clients work in every run, planning included: Codex audits
		// the requirements Claude extracted.
		o.Mode = "matrix"
		o.Auditor = "codex"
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
	dir := config.Dir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return 4, err
	}
	if !runner.Outside(".", dir) {
		return 2, errors.New("policy_denied: untrusted config directory")
	}
	path := filepath.Join(dir, "config.yaml")
	existing, err := config.ReadFile(ctx, path)
	switch {
	case err == nil:
		// Another way of checking: switch the preset only, keep the rest.
		data, err := switchPreset(existing, name, o.get("login"))
		if err != nil {
			return 2, err
		}
		if string(data) != string(existing) {
			if err = replaceFile(dir, path, data); err != nil {
				return 4, err
			}
		}
	case errors.Is(err, os.ErrNotExist):
		login := map[string]string{}
		if mode := o.get("login"); mode != "" {
			login["claude-code"], login["codex-cli"] = mode, mode
		}
		data, err := presetLogin(name, login)
		if err != nil {
			return 2, err
		}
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
	default:
		return 2, err
	}
	if o.has("format") && o.get("format") != "md" {
		_, err = fmt.Fprintln(out, `{"state":"configured","exit_code":0}`)
	} else {
		_, err = fmt.Fprintln(out, "Сохранена конфигурация", name, path)
	}
	return 0, err
}

// switchPreset replaces what a preset owns in an existing configuration:
// the profiles, their grant in privacy.allowed_profiles and the orchestration.
// Everything else, comments included, stays as the owner left it. Limits
// only grow to what the preset needs. Each adapter keeps its sign-in mode
// unless login names a new one.
func switchPreset(existing []byte, name, login string) ([]byte, error) {
	current, err := config.Parse(existing)
	if err != nil {
		return nil, fmt.Errorf("config.yaml не читается, исправьте его вручную: %w", err)
	}
	modes := map[string]string{}
	for _, p := range current.Profiles {
		if p.Auth == "cli" && p.Login != "" {
			modes[p.Adapter] = p.Login
		}
	}
	if login != "" {
		modes["claude-code"], modes["codex-cli"] = login, login
	}
	data, err := presetLogin(name, modes)
	if err != nil {
		return nil, err
	}
	want, err := config.Parse(data)
	if err != nil {
		return nil, err
	}
	var doc, fresh yaml.Node
	if err = yaml.Unmarshal(existing, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("config.yaml: ожидается отображение YAML")
	}
	if err = yaml.Unmarshal(data, &fresh); err != nil {
		return nil, err
	}
	root, from := doc.Content[0], fresh.Content[0]
	for _, key := range []string{"profiles", "orchestration"} {
		setKey(root, key, lookup(from, key))
	}
	setKey(section(root, "privacy"), "allowed_profiles", lookup(lookup(from, "privacy"), "allowed_profiles"))
	limits := section(root, "limits")
	for key, need := range map[string]int{"parallel": want.Limits.Parallel, "max_calls": want.Limits.MaxCalls} {
		have := map[string]int{"parallel": current.Limits.Parallel, "max_calls": current.Limits.MaxCalls}[key]
		if need > have {
			setKey(limits, key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(need)})
		}
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	if _, err = config.Parse(out); err != nil {
		return nil, err
	}
	return out, nil
}

func lookup(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// section returns the mapping under key, creating it when it is missing.
func section(m *yaml.Node, key string) *yaml.Node {
	if v := lookup(m, key); v != nil && v.Kind == yaml.MappingNode {
		return v
	}
	v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	setKey(m, key, v)
	return v
}

func setKey(m *yaml.Node, key string, value *yaml.Node) {
	if value == nil {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			m.Content[i+1] = value
			return
		}
	}
	m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
}

// replaceFile writes data next to path and renames it into place, so a
// reader sees either the old or the new configuration, never a partial one.
func replaceFile(dir, path string, data []byte) error {
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chmod(0600), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
