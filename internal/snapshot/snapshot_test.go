package snapshot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Shemistan/taskcheck/internal/runner"
)

func gitTest(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "PATH=/usr/bin:/bin", "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.invalid", "GIT_COMMITTER_DATE=2025-01-01T00:00:00Z", "GIT_AUTHOR_DATE=2025-01-01T00:00:00Z"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
}
func put(t *testing.T, dir, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestT03_GitScopes(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) { t.Helper(); gitTest(t, dir, args...) }
	write := func(name, v string) { put(t, dir, name, []byte(v)) }
	git("init", "-q", "-b", "base")
	write("file", "base")
	write("old name", "move")
	write("delete me", "delete")
	write(".gitignore", "ignored\n")
	git("add", ".")
	git("commit", "-qm", "base")
	git("switch", "-qc", "topic")
	write("file", "branch")
	git("commit", "-qam", "topic")
	git("mv", "old name", "new name")
	git("rm", "-q", "delete me")
	write("file", "staged")
	write("added", "added")
	if err := os.Symlink(filepath.Join(t.TempDir(), "outside"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "big.bin", bytes.Repeat([]byte{0}, MaxFile+1))
	put(t, dir, "small.bin", []byte{0, 1})
	git("add", ".")
	write("file", "worktree")
	write("extra name", "untracked")
	write("ignored", "hidden")
	if err := os.Remove(filepath.Join(dir, "added")); err != nil {
		t.Fatal(err)
	}
	capture := func(opt Options) Snapshot {
		t.Helper()
		opt.Repo = dir
		s, err := Capture(t.Context(), runner.Local{}, opt)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	file := func(s Snapshot, name string) File {
		for _, f := range s.Files {
			if f.Path == name {
				return f
			}
		}
		return File{}
	}
	branch := capture(Options{Base: "base", Head: "topic"})
	staged := capture(Options{Scope: "staged"})
	work := capture(Options{Scope: "worktree"})
	all := capture(Options{Scope: "worktree", IncludeUntracked: true})
	if branch.BaseSHA != branch.MergeBaseSHA || branch.HeadSHA == branch.BaseSHA || len(branch.Changes) != 1 || !slices.Contains(branch.Outside, "extra name") {
		t.Fatal(branch)
	}
	if string(file(branch, "file").Data) != "branch" || string(file(staged, "file").Data) != "staged" || string(file(work, "file").Data) != "worktree" {
		t.Fatal("wrong content")
	}
	if file(staged, "added").Path == "" || file(work, "added").Path != "" || file(work, "extra name").Path != "" || file(all, "extra name").Path == "" || file(all, "ignored").Path != "" {
		t.Fatal("scope mismatch")
	}
	for _, s := range []Snapshot{staged, work, all} {
		if !slices.Contains(s.Changes, Change{Status: "renamed", OldPath: "old name", Path: "new name"}) || !slices.Contains(s.Changes, Change{Status: "deleted", Path: "delete me"}) {
			t.Fatal(s.Changes)
		}
		if file(s, "link").Omitted != "symlink" || file(s, "link").Data != nil || file(s, "big.bin").Omitted != "size_limit" || len(file(s, "big.bin").Data) != 0 || !file(s, "small.bin").Binary {
			t.Fatal("unsafe materialization")
		}
	}
	if all.ID == work.ID || work.ID == staged.ID || capture(Options{Scope: "staged"}).ID != staged.ID {
		t.Fatal("unstable snapshot")
	}
	// A clean filter would execute if capture used git diff or git status.
	write(".gitattributes", "file filter=trap\n")
	git("config", "filter.trap.clean", "touch marker && cat")
	capture(Options{Scope: "worktree"})
	if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
		t.Fatal("filter executed")
	}
}

type mutatingGit struct {
	runner.Process
	mutate func()
	reads  int
}

func (m *mutatingGit) Run(ctx context.Context, dir, name string, in []byte, args ...string) ([]byte, error) {
	if slices.Contains(args, "--others") {
		m.reads++
		if m.reads%2 == 0 {
			m.mutate()
		}
	}
	return m.Process.Run(ctx, dir, name, in, args...)
}

func TestT03_SourceChanged(t *testing.T) {
	dir := t.TempDir()
	gitTest(t, dir, "init", "-q")
	put(t, dir, "item", []byte("a"))
	gitTest(t, dir, "add", ".")
	gitTest(t, dir, "commit", "-qm", "base")
	stamp := time.Unix(1700000000, 0)
	change := func(b byte) {
		put(t, dir, "item", []byte{b})
		if err := os.Chtimes(filepath.Join(dir, "item"), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	change('a')
	opt := Options{Repo: dir, Scope: "worktree"}
	proc := &mutatingGit{Process: runner.Local{}}
	proc.mutate = func() { change('b') }
	s, err := Capture(t.Context(), proc, opt)
	if err != nil || proc.reads != 4 || string(s.Files[0].Data) != "b" {
		t.Fatalf("retry: %v %d", err, proc.reads)
	}
	proc.reads = 0
	proc.mutate = func() { change(byte('b' + proc.reads)) }
	if _, err := Capture(t.Context(), proc, opt); !errors.Is(err, ErrChanged) || proc.reads != 4 {
		t.Fatalf("repeated race: %v %d", err, proc.reads)
	}
}
