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
	"strconv"
	"strings"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/discovery"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/report"
	"github.com/Shemistan/taskcheck/internal/runner"
	"github.com/Shemistan/taskcheck/internal/snapshot"
)

// serviceCommand uses the same options and exit convention as execute.
// The standalone discover path can also show owner-approved service IDs.
func serviceCommand(ctx context.Context, o options, in io.Reader, out io.Writer, proc runner.Process) (int, error) {
	if os.Getenv("TASKCHECK_CHILD") == "1" || o.has("config") || o.get("format") == "host-summary" {
		return 2, errors.New("policy_denied: используйте доверенную пользовательскую конфигурацию")
	}
	s := session{options: o, in: in, out: out, proc: proc, now: time.Now}
	repo, err := canonical(o.get("repo"))
	if err != nil {
		return 2, err
	}
	var service registry.Service
	if o.command == "service validate" || o.command == "service approve" {
		file := o.get("file")
		if policy.Excluded(filepath.ToSlash(file), nil) {
			return 2, errors.New("policy_denied: excluded file")
		}
		raw, err := config.ReadFile(ctx, file)
		if err != nil {
			return 2, err
		}
		service, err = registry.Decode(raw)
		if err != nil {
			return 2, err
		}
		if o.command == "service validate" {
			return s.write(repo, "", map[string]any{"valid": true, "registry_digest": service.Digest()}, "Контракт корректен. "+service.Digest(), report.Summary{}, 0)
		}
	}
	c, err := config.Load(ctx, "", false)
	if err != nil {
		return 2, err
	}
	c, err = policy.Effective(ctx, repo, c)
	if err != nil {
		return 2, err
	}
	settings := domain.Digest([]any{c.Checks, c.Privacy.Exclude, c.PolicyID})
	if o.command == "init" && o.has("service") || o.command == "discover" {
		snap, err := snapshot.Capture(ctx, proc, snapshot.Options{Repo: repo, Scope: "worktree", Exclude: c.Privacy.Exclude, IncludeUntracked: o.has("include-untracked")})
		if err != nil {
			return 3, err
		}
		index := discovery.Index(snap)
		if o.command == "discover" {
			return s.discoverServices(ctx, repo, index, settings)
		}
		return s.initService(repo, index)
	}
	store, err := registry.Open(repo)
	if err != nil {
		return 2, err
	}
	switch o.command {
	case "service approve":
		if !s.terminal() {
			return 2, errors.New("policy_denied: нужен доверенный терминал владельца")
		}
		approved, err := registry.Approve(ctx, store, service, store.Project(), settings, strconv.Itoa(os.Getuid()), s.now, s.confirm)
		if err != nil {
			return 2, err
		}
		return s.write(repo, "", map[string]any{"service_id": service.ID, "version": service.Revision, "registry_digest": approved.Digest}, "Утверждена версия "+approved.Digest, report.Summary{}, 0)
	case "service probe":
		if _, err := store.Load(ctx, o.get("id")); err != nil {
			return 2, err
		}
		snap, err := snapshot.Capture(ctx, proc, snapshot.Options{Repo: repo, Scope: "worktree", Exclude: c.Privacy.Exclude})
		if err != nil {
			return 3, err
		}
		result, probeErr := registry.Probe(ctx, store, o.get("id"), snap.ID, "oci-unavailable", settings, c.Checks, nil)
		if probeErr != nil && result.Version == 0 {
			return 2, probeErr
		}
		code := 0
		if probeErr != nil {
			code = 2
		}
		var md strings.Builder
		for _, v := range result.Capabilities {
			fmt.Fprintf(&md, "%s %s (%s) %s\n", v.ID, v.Status, v.Reason, v.Remedy)
		}
		return s.write(repo, "service_probe", result, md.String(), report.Summary{}, code)
	}
	return 2, errors.New("unsupported: service command")
}

func (s *session) discoverServices(ctx context.Context, repo string, d discovery.Result, settings string) (int, error) {
	store, err := registry.Open(repo)
	if err != nil {
		return 2, err
	}
	for _, id := range d.Apps {
		a, err := store.Load(ctx, id)
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil || a.Settings != settings:
			d.Gaps = append(d.Gaps, id+": registry unavailable or settings changed")
		default:
			d.Approved = append(d.Approved, id)
		}
	}
	if err := ctx.Err(); err != nil {
		return 130, err
	}
	var md strings.Builder
	fmt.Fprintf(&md, "# Карта проекта\n\nСнимок %s\n", d.Snapshot)
	for _, unit := range d.Units {
		fmt.Fprintf(&md, "- %s — %s в %q (%s)\n", unit.Service, unit.Stack, unit.Root, unit.Kind)
	}
	for _, gap := range d.Gaps {
		fmt.Fprintf(&md, "- %q\n", gap)
	}
	return s.write(repo, "discovery", d, md.String(), report.Summary{}, 0)
}

func (s *session) initService(repo string, d discovery.Result) (int, error) {
	id := s.get("id")
	if id == "" && len(d.Apps) > 1 && s.terminal() {
		for _, u := range d.Units {
			fmt.Fprintf(os.Stderr, "%s %q (%s)\n", u.Service, u.Root, u.Kind)
		}
		fmt.Fprint(os.Stderr, "Выберите service_id: ")
		line, err := bufio.NewReader(s.in).ReadString('\n')
		if err != nil {
			return 2, err
		}
		id = strings.TrimSpace(line)
	}
	draft, err := registry.Draft(d, id)
	if err != nil {
		return 2, err
	}
	dest := s.get("out")
	if dest == "" {
		if config.Dir() == "" {
			return 4, errors.New("нет пользовательского каталога")
		}
		parent := filepath.Join(config.Dir(), "drafts")
		if _, err = registry.Open(repo); err != nil {
			return 4, err
		}
		if err = os.MkdirAll(parent, 0700); err != nil {
			return 4, err
		}
		dest = filepath.Join(parent, draft.ID+".yaml")
	}
	file, err := openExport(repo, dest, !s.has("out"))
	if err != nil {
		return 4, err
	}
	if err = errors.Join(registry.WriteDraft(file, draft), file.Close()); err != nil {
		return 4, err
	}
	if s.get("format") == "json" {
		err = json.NewEncoder(s.out).Encode(map[string]any{"service_id": draft.ID, "draft": dest, "unresolved": draft.Unresolved})
	} else {
		_, err = fmt.Fprintf(s.out, "Черновик %q. Не заполнено: %s\n", dest, strings.Join(draft.Unresolved, ", "))
	}
	if err != nil {
		return 4, err
	}
	return 0, nil
}
