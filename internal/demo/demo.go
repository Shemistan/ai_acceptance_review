// Package demo materializes individual synthetic projects for offline experiments.
package demo

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"regexp"
	"strings"
)

type Repository struct {
	Path    string
	BaseSHA string
	SHA     string
}

var topic = regexp.MustCompile(`^topic-[a-z]+$`)

// Generate reads a trusted testdata/projects tree. The caller owns the returned
// temporary directory. Each repository contains only base and the selected head.
func Generate(ctx context.Context, projects fs.FS, project, variant string) (Repository, error) {
	if !fs.ValidPath(project) || project == "." || strings.Contains(project, "/") || (variant != "base" && !topic.MatchString(variant)) {
		return Repository{}, fmt.Errorf("unsupported project or variant: %q %q", project, variant)
	}
	base, err := fs.Sub(projects, path.Join(project, "base"))
	if err != nil {
		return Repository{}, err
	}
	dir, err := os.MkdirTemp("", "taskcheck-demo-*")
	if err != nil {
		return Repository{}, err
	}
	repo, err := populate(ctx, dir, base, projects, project, variant)
	if err != nil {
		os.RemoveAll(dir)
		return Repository{}, fmt.Errorf("%s/%s: %w", project, variant, err)
	}
	return repo, nil
}

func populate(ctx context.Context, dir string, base, projects fs.FS, project, variant string) (Repository, error) {
	repo := Repository{Path: dir}
	if err := os.CopyFS(dir, base); err != nil {
		return repo, err
	}
	git := func(input []byte, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{
			"PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
			"GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=dev@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
			"GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=dev@example.invalid", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
		}
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w: %s", args[0], err, stderr.String())
		}
		return strings.TrimSpace(string(out)), nil
	}
	if _, err := git(nil, "init", "-q", "--template=", "-b", "base"); err != nil {
		return repo, err
	}
	commit := func(message string) (string, error) {
		if _, err := git(nil, "add", "--all"); err != nil {
			return "", err
		}
		if _, err := git(nil, "commit", "-qm", message); err != nil {
			return "", err
		}
		return git(nil, "rev-parse", "HEAD")
	}
	var err error
	repo.BaseSHA, err = commit("Initial revision")
	if err != nil {
		return repo, err
	}
	repo.SHA = repo.BaseSHA
	if variant == "base" {
		return repo, nil
	}
	patch, err := fs.ReadFile(projects, path.Join(project, "patches", variant+".patch"))
	if err != nil {
		return repo, err
	}
	if _, err := git(nil, "switch", "-qc", variant); err != nil {
		return repo, err
	}
	if _, err := git(patch, "apply", "--index", "-"); err != nil {
		return repo, err
	}
	repo.SHA, err = commit("Update application")
	return repo, err
}
