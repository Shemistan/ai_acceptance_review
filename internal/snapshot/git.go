// Package snapshot compares Git objects and filesystem bytes without invoking
// checkout, diff, clean/smudge filters or worktree refresh.
package snapshot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/runner"
)

const (
	MaxFile  = 1 << 20
	maxFiles = 50000
	maxTotal = 128 << 20
)

var ErrChanged = errors.New("source_changed")
var ErrBase = errors.New("нужна однозначная база сравнения --base или --scope")
var oidPattern = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

type Options struct {
	Repo, Scope, Base, Head string
	IncludeUntracked        bool
	Exclude                 []string
}

type File struct {
	Path    string `json:"path"`
	Mode    string `json:"mode"`
	OID     string `json:"oid"`
	Size    int64  `json:"size"`
	Binary  bool   `json:"binary,omitempty"`
	Omitted string `json:"omitted,omitempty"`
	Data    []byte `json:"-"`
}

type Change struct {
	Status  string `json:"status"`
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
}

type Snapshot struct {
	Subject       string   `json:"subject_id,omitempty"`
	SubjectDigest string   `json:"subject_digest,omitempty"`
	Required      bool     `json:"required,omitempty"`
	Reason        string   `json:"reason,omitempty"`
	Status        string   `json:"scope_status,omitempty"`
	ID            string   `json:"snapshot_id"`
	Scope         string   `json:"scope"`
	BaseSHA       string   `json:"base_sha"`
	MergeBaseSHA  string   `json:"merge_base_sha"`
	HeadSHA       string   `json:"head_sha"`
	Files         []File   `json:"files"`
	Changes       []Change `json:"changes"`
	Outside       []string `json:"outside"`
}

type git struct {
	runner.Process
	Options
}

func (g git) run(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	// These commands do not use the working tree's attributes to transform blobs.
	return g.Run(ctx, g.Repo, "git", input, append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "core.untrackedCache=false"}, args...)...)
}

func (g git) resolve(ctx context.Context, ref string) (string, error) {
	b, err := g.run(ctx, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("недоступна локальная ревизия %q: %w", ref, err)
	}
	sha := strings.TrimSpace(string(b))
	if !oidPattern.MatchString(sha) {
		return "", errors.New("invalid commit id")
	}
	return sha, nil
}

// DefaultBase selects the tracking ref. Capture compares its unique merge
// base with HEAD and keeps both revisions for freshness checks.
func DefaultBase(ctx context.Context, proc runner.Process, repo string) string {
	g := git{proc, Options{Repo: repo}}
	for _, ref := range []string{"refs/remotes/origin/HEAD", "refs/heads/main", "refs/heads/master"} {
		if _, err := g.resolve(ctx, ref); err == nil {
			return ref
		}
	}
	return ""
}

type tree map[string]File

func validPath(name string) bool {
	return filepath.IsLocal(name) && filepath.Clean(name) == name && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) < 0
}

func records(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	if raw[len(raw)-1] != 0 || bytes.Count(raw, []byte{0}) > maxFiles {
		return nil, errors.New("invalid or oversized Git path list")
	}
	return strings.Split(string(raw[:len(raw)-1]), "\x00"), nil
}

func (g git) list(ctx context.Context, sha string) (tree, error) {
	args := []string{"ls-tree", "-rz", "--full-tree", sha}
	if sha == "" {
		args = []string{"ls-files", "--stage", "-z", "--full-name"}
	}
	raw, err := g.run(ctx, nil, args...)
	if err != nil {
		return nil, err
	}
	rows, err := records(raw)
	if err != nil {
		return nil, err
	}
	files := tree{}
	for _, row := range rows {
		meta, name, ok := strings.Cut(row, "\t")
		fields := strings.Fields(meta)
		if !ok || !validPath(name) || len(fields) != 3 {
			return nil, errors.New("invalid Git entry")
		}
		oid := fields[2]
		if sha == "" {
			if fields[2] != "0" {
				return nil, fmt.Errorf("index conflict: %q", name)
			}
			oid = fields[1]
		}
		if !oidPattern.MatchString(oid) {
			return nil, errors.New("invalid object id")
		}
		f := File{Path: name, Mode: fields[0], OID: oid}
		switch {
		case policy.Excluded(name, g.Exclude):
			f.Omitted = "excluded"
		case strings.Count(name, "/") > 64:
			f.Omitted = "depth_limit"
		case f.Mode == "160000":
			f.Omitted = "submodule"
		case f.Mode == "120000":
			f.Omitted = "symlink"
		}
		files[name] = f
	}
	return files, nil
}

func (g git) others(ctx context.Context) ([]string, error) {
	raw, err := g.run(ctx, nil, "ls-files", "--others", "--exclude-standard", "-z", "--full-name")
	if err != nil {
		return nil, err
	}
	names, err := records(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		if !validPath(name) {
			return nil, errors.New("invalid untracked path")
		}
	}
	return names, nil
}

func classify(f *File, data []byte) {
	switch {
	case bytes.HasPrefix(data, []byte("version https://git-lfs.github.com/spec/v1\n")):
		f.Omitted = "lfs"
	case bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data):
		f.Binary = true
		f.Omitted = "binary"
	default:
		f.Data = data
	}
}

// Check size before asking Git for blob bytes. Batch small blobs to bound
// subprocess output even when the tree contains a large binary object.
func (g git) blobs(ctx context.Context, files tree) error {
	names := []string{}
	for _, name := range keys(files) {
		if files[name].Omitted == "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	input := func(names []string) []byte {
		var b bytes.Buffer
		for _, name := range names {
			b.WriteString(files[name].OID)
			b.WriteByte('\n')
		}
		return b.Bytes()
	}
	sizes, err := g.run(ctx, input(names), "cat-file", "--batch-check=%(objectsize)")
	if err != nil {
		return err
	}
	lines := strings.Fields(string(sizes))
	if len(lines) != len(names) {
		return errors.New("unavailable Git blobs")
	}
	var batch []string
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		buf, err := g.run(ctx, input(batch), "cat-file", "--batch")
		if err != nil {
			return err
		}
		for _, name := range batch {
			f := files[name]
			header, body, ok := bytes.Cut(buf, []byte("\n"))
			if !ok || string(header) != fmt.Sprintf("%s blob %d", f.OID, f.Size) || int64(len(body)) <= f.Size || body[f.Size] != '\n' {
				return errors.New("invalid Git blob")
			}
			classify(&f, body[:f.Size:f.Size])
			files[name] = f
			buf = body[f.Size+1:]
		}
		batch = nil
		return nil
	}
	var total, pending int64
	for i, name := range names {
		f := files[name]
		f.Size, err = strconv.ParseInt(lines[i], 10, 64)
		if err != nil || f.Size < 0 {
			return errors.New("invalid Git object size")
		}
		if f.Size > MaxFile || total+f.Size > maxTotal {
			f.Omitted = "size_limit"
		} else {
			if pending+f.Size > 4<<20 {
				if err := flush(); err != nil {
					return err
				}
				pending = 0
			}
			batch = append(batch, name)
			total += f.Size
			pending += f.Size
		}
		files[name] = f
	}
	return flush()
}

func keys(files tree) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
