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
type Diagnosis struct {
	Go          string `json:"go"`
	Tools       []Tool `json:"tools"`
	Settings    string `json:"settings"`
	Schemas     string `json:"schemas"`
	Isolation   string `json:"isolation"`
	Limitations string `json:"limitations"`
}

var version = regexp.MustCompile(`[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:-[A-Za-z0-9.-]+)?`)

func Doctor(ctx context.Context, proc runner.Process, repo string, profiles int) (Diagnosis, error) {
	if err := schemas.Check(); err != nil {
		return Diagnosis{}, err
	}
	d := Diagnosis{Go: runtime.Version(), Settings: fmt.Sprintf("проверены, профилей %d", profiles), Schemas: "v1 OK", Isolation: "Docker CLI недоступен", Limitations: "Без сети нельзя проверить доступность моделей, авторизацию, квоты и цены. Стенд и изоляция не проверялись. Для строгой изоляции можно один раз войти в чистый профиль TaskCheck."}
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
	fmt.Fprintf(&b, "\n%s. %s\n", d.Isolation, d.Limitations)
	return b.String()
}
