package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/app"
	"github.com/Shemistan/taskcheck/internal/providers"
)

const (
	selection = " repo base head scope pr include-untracked bundle"
	sources   = " task jira spec contract design context criteria ci diff-only"
	settings  = " mode orchestrator reviewers roles only-roles max-parallel timeout max-calls checks"
)

var commands = map[string]string{
	"init": "service id repo", "discover": "repo include-untracked", "doctor": "live repo", "profiles list": "",
	"service validate": "file", "service approve": "file", "service probe": "id",
	"requirements approve": "task design contract repo",
	"plan":                 "dry-run explain revise patch request-id task-authority demo" + selection + sources + settings,
	"review":               "plan request-id task-authority demo" + selection + sources + settings,
	"status":               "request-id", "report": "finding", "cancel": "", "resume": "retry-unknown",
	"recheck": "full request-id" + selection + settings,
	"eval":    "suite live", "feedback": "decision reason assertion criterion", "stats": "by",
	"configure": "preset login", "config validate": "show-effective repo",
	"memory list": "", "memory approve": "", "memory forget": "", "purge": "run",
}

type options struct {
	transport    http.RoundTripper
	now          func() time.Time
	newID        func() string
	execution    app.Execution
	demoProvider providers.Provider
	diag         io.Writer
	parent       string
	hostDigest   string
	autoChecks   bool
	command      string
	flags        map[string][]string
	args         []string
}

func (o options) get(k string) string {
	if v := o.flags[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}
func (o options) has(keys string) bool {
	for k := range strings.FieldsSeq(keys) {
		if o.get(k) != "" {
			return true
		}
	}
	return false
}
func (o options) only(keys string) bool {
	allowed := strings.Fields(keys)
	for k := range o.flags {
		if !slices.Contains(allowed, k) {
			return false
		}
	}
	return true
}

func parse(args []string) (options, error) {
	o := options{flags: map[string][]string{}}
	if len(args) == 0 {
		return o, errors.New("укажите команду taskcheck")
	}
	o.command, args = args[0], args[1:]
	if len(args) > 0 {
		if _, ok := commands[o.command+" "+args[0]]; ok {
			o.command += " " + args[0]
			args = args[1:]
		}
	}
	spec, ok := commands[o.command]
	if !ok {
		return o, errors.New("неизвестная команда или подкоманда")
	}
	allowed := strings.Fields(spec + " config format out non-interactive")
	booleans := strings.Fields("service dry-run explain diff-only include-untracked full retry-unknown non-interactive show-effective")
	for len(args) > 0 {
		token := args[0]
		args = args[1:]
		if !strings.HasPrefix(token, "-") {
			o.args = append(o.args, token)
			continue
		}
		key, val, inline := strings.Cut(strings.TrimPrefix(token, "--"), "=")
		if !strings.HasPrefix(token, "--") || !slices.Contains(allowed, key) {
			return o, errors.New("неизвестный флаг для " + o.command)
		}
		if slices.Contains(booleans, key) || key == "live" && o.command == "eval" {
			if inline {
				return o, fmt.Errorf("--%s не принимает значение", key)
			}
			val = "true"
		} else if !inline {
			if len(args) == 0 || strings.HasPrefix(args[0], "--") {
				return o, fmt.Errorf("--%s требует значение", key)
			}
			val, args = args[0], args[1:]
		}
		if strings.TrimSpace(val) == "" || o.has(key) && key != "task" && key != "ci" {
			return o, fmt.Errorf("--%s: пустое или повторное значение", key)
		}
		o.flags[key] = append(o.flags[key], val)
	}
	return o, o.validate()
}

var id = regexp.MustCompile("^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$")

func (o options) validate() error {
	has, get := o.has, o.get
	for k, values := range map[string]string{"login": "owner clean", "format": "md json host-summary html fix-prompt", "mode": "auto hybrid matrix manual budget", "checks": "off sandbox", "scope": "staged worktree"} {
		if has(k) && !slices.Contains(strings.Fields(values), get(k)) {
			return fmt.Errorf("--%s: недопустимое значение", k)
		}
	}
	for _, key := range []string{"max-calls", "max-parallel", "pr"} {
		if has(key) {
			if n, err := strconv.ParseInt(get(key), 10, 32); err != nil || n <= 0 {
				return fmt.Errorf("--%s: ожидается положительное число", key)
			}
		}
	}
	if has("timeout") {
		if d, err := time.ParseDuration(get("timeout")); err != nil || d <= 0 {
			return errors.New("--timeout: некорректный интервал")
		}
	}
	for _, k := range []string{"roles", "only-roles", "reviewers", "orchestrator", "finding", "plan", "revise", "request-id"} {
		if !has(k) {
			continue
		}
		values := strings.Split(get(k), ",")
		if len(values) > 1 && !slices.Contains([]string{"roles", "only-roles", "reviewers"}, k) {
			return fmt.Errorf("--%s: нужен один ID", k)
		}
		seen := map[string]bool{}
		for _, v := range values {
			if !id.MatchString(v) || seen[v] {
				return fmt.Errorf("--%s: некорректный или повторный ID", k)
			}
			if k == "roles" || k == "only-roles" {
				switch v {
				case "requirements-extractor", "requirements-auditor", "planner", "skeptic", "arbiter":
					return fmt.Errorf("--%s: служебная функция", k)
				}
			}
			seen[v] = true
		}
	}
	if has("scope") && has("base head pr") || has("pr") && has("base head") || has("bundle") && has("repo base head scope pr include-untracked") ||
		has("include-untracked") && get("scope") != "worktree" && o.command != "discover" {
		return errors.New("конфликт параметров области Git")
	}
	if has("roles") && has("only-roles") {
		only := strings.Split(get("only-roles"), ",")
		for _, role := range strings.Split(get("roles"), ",") {
			if !slices.Contains(only, role) {
				return errors.New("конфликт --roles и --only-roles")
			}
		}
	}
	if has("demo") && o.command == "plan" && !has("explain") {
		return errors.New("--demo требует plan --explain или review")
	}
	if has("diff-only") && has("task jira spec design contract criteria ci plan") || has("criteria") && !has("task jira") {
		return errors.New("конфликт источников требований")
	}
	if has("dry-run") && has("explain revise") || has("explain") && has("revise") || has("patch") != has("revise") {
		return errors.New("конфликт режима plan или отсутствует --patch")
	}
	const display = " format out non-interactive"
	if has("plan") && !o.only("plan request-id"+display) || has("revise") && !o.only("revise patch request-id config"+display) {
		return errors.New("нельзя подменить входы плана")
	}
	if get("format") == "fix-prompt" && o.command != "report" || has("finding") != (get("format") == "fix-prompt") || get("format") == "html" && o.command != "report" {
		return errors.New("формат отчёта и --finding несовместимы")
	}
	stdin := 0
	for _, ref := range o.flags["task"] {
		if ref == "-" {
			stdin++
		}
	}
	if get("spec") == "-" || get("context") == "-" || get("design") == "-" || get("contract") == "-" || get("criteria") == "-" || get("bundle") == "-" {
		return errors.New("stdin доступен только с --task -")
	}
	if stdin > 1 {
		return errors.New("--task - допускается один раз")
	}
	want := 0
	switch o.command {
	case "review", "plan":
		if has("task-authority") && (get("task-authority") != "host" || get("format") != "host-summary" ||
			len(o.flags["task"]) != 1 || has("spec design contract criteria jira context pr bundle ci")) {
			return errors.New("policy_denied: expected one explicit host task")
		}
		if !has("plan revise task spec jira design contract diff-only") {
			return errors.New("укажите --task или --diff-only")
		}
		if o.command == "plan" && has("request-id") && !has("explain revise") {
			return errors.New("--request-id несовместим с dry-run")
		}
	case "report", "resume", "cancel", "recheck", "memory approve", "memory forget":
		want = 1
	case "status":
		if !has("request-id") {
			want = 1
		}
	case "feedback":
		want = 2
		if has("assertion criterion") || get("decision") == "missed" {
			want = 1
		}
		if has("assertion") && has("criterion") || !has("decision") || !has("reason") {
			return errors.New("нужны однозначная цель, --decision и --reason")
		}
	case "service validate", "service approve":
		if !has("file") {
			return errors.New("требуется --file")
		}
	case "service probe":
		if !has("id") {
			return errors.New("требуется --id")
		}
	case "requirements approve":
		if !has("task design contract") {
			return errors.New("требуется источник")
		}
	case "eval":
		if !has("suite") {
			return errors.New("требуется --suite")
		}
	case "purge":
		if !has("run") {
			return errors.New("требуется --run")
		}
	}
	if len(o.args) != want {
		return errors.New("неверное число позиционных аргументов")
	}
	return nil
}
