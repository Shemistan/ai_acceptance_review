package app

import (
	"context"
	"fmt"
	"regexp"
	"runtime"
	"strings"

	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Tool struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Missing []string `json:"missing_flags"`
}

// Login is the sign-in check of one CLI profile: the client, the mode
// (owner's sign-in or the dedicated clean profile), whether it is signed in,
// and the isolation the model calls will have. No model call is made.
type Login struct {
	Profile   string `json:"profile_id"`
	Client    string `json:"client"`
	Mode      string `json:"login"`
	SignedIn  bool   `json:"signed_in"`
	Isolation string `json:"model_isolation,omitempty"`
	Command   string `json:"login_command,omitempty"`
	Error     string `json:"error,omitempty"`
}
type Diagnosis struct {
	Go          string  `json:"go"`
	Tools       []Tool  `json:"tools"`
	Logins      []Login `json:"logins"`
	Settings    string  `json:"settings"`
	Schemas     string  `json:"schemas"`
	Isolation   string  `json:"isolation"`
	Limitations string  `json:"limitations"`
}

var version = regexp.MustCompile(`[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:-[A-Za-z0-9.-]+)?`)

func Doctor(ctx context.Context, proc runner.Process, repo string, profiles int) (Diagnosis, error) {
	if err := schemas.Check(); err != nil {
		return Diagnosis{}, err
	}
	d := Diagnosis{Go: runtime.Version(), Settings: fmt.Sprintf("проверены, профилей %d", profiles), Schemas: "v1 OK", Isolation: "Docker CLI недоступен", Logins: []Login{}, Limitations: "Без сети нельзя проверить доступность моделей, квоты и цены. Стенд не проверялся. Вход проверен локально, без вызова модели."}
	for _, name := range []string{"git", "docker", "claude", "codex"} {
		tool := Tool{Name: name, Version: "unavailable", Missing: []string{}}
		raw, err := proc.Run(ctx, repo, name, nil, "--version")
		if err == nil {
			tool.Version = version.FindString(string(raw))
			if tool.Version == "" {
				tool.Version = "unknown"
			}
			if name == "docker" {
				d.Isolation = "Docker CLI найден, готовность OCI неизвестна"
			}
			var flags []string
			args := []string{"--help"}
			switch name {
			case "docker":
				flags = strings.Fields("--network --read-only --memory --pids-limit --cpus")
				args = []string{"run", "--help"}
			case "claude":
				flags = strings.Fields("--restricted --no-session-persistence --output-format --json-schema --tools --strict-mcp-config --permission-mode")
			case "codex":
				flags = strings.Fields("--ephemeral --ignore-user-config --sandbox --json --output-schema --output-last-message")
				args = []string{"exec", "--help"}
			}
			if len(flags) > 0 {
				help, err := proc.Run(ctx, repo, name, nil, args...)
				for _, flag := range flags {
					if err != nil || !regexp.MustCompile(`(^|[^a-zA-Z0-9-])`+regexp.QuoteMeta(flag)+`([^a-zA-Z0-9-]|$)`).Match(help) {
						tool.Missing = append(tool.Missing, flag)
					}
				}
			}
		}
		if ctx.Err() != nil {
			return Diagnosis{}, ctx.Err()
		}
		d.Tools = append(d.Tools, tool)
	}
	return d, nil
}

func (d Diagnosis) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Диагностика TaskCheck\n\nGo %s, схемы %s, настройки %s.\n", d.Go, d.Schemas, d.Settings)
	for _, t := range d.Tools {
		fmt.Fprintf(&b, "- %s — %s", t.Name, t.Version)
		if len(t.Missing) > 0 {
			fmt.Fprintf(&b, ", не подтверждены %s", strings.Join(t.Missing, ", "))
		}
		b.WriteByte('\n')
	}
	if len(d.Logins) > 0 {
		b.WriteString("\nВход в CLI:\n")
	}
	for _, l := range d.Logins {
		switch {
		case l.SignedIn:
			fmt.Fprintf(&b, "- %s (%s) — вход есть, %s, model_isolation=%s", l.Profile, l.Client, l.Mode, l.Isolation)
			if l.Isolation == "owner_profile" {
				b.WriteString(" — пониженная изоляция: глобальные инструкции владельца могут попасть к модели")
			}
		case l.Command != "":
			fmt.Fprintf(&b, "- %s (%s) — нет входа, выполните: %s", l.Profile, l.Client, l.Command)
		default:
			fmt.Fprintf(&b, "- %s (%s) — недоступен: %s", l.Profile, l.Client, l.Error)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "\n%s. %s\n", d.Isolation, d.Limitations)
	return b.String()
}
