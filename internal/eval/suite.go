// Package eval compares fixed experimental strategies outside working reviews.
package eval

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/internal/planner"
	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/registry"
	"github.com/Shemistan/taskcheck/internal/snapshot"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type suite struct {
	Version, Repeats int
	Seed             int64
	Pairs            []pair
	Gaps             []gap
}
type pair struct {
	ID, Family, Project, Task string
	Variants                  []string
}
type gap struct{ Pair, Variant, Condition string }
type sample struct {
	pair
	variant, condition string
	repeat             int
}

func (s suite) order() ([]sample, error) {
	seen := map[string]pair{}
	var cases []sample
	for _, p := range s.Pairs {
		if seen[p.ID].ID != "" || strings.TrimSpace(p.Task) == "" || policy.Sensitive(p.Task) || strings.Contains(p.Task, "TASKCHECK-SEALED-ANSWER") || strings.Contains(p.Task, "topic-") {
			return nil, errors.New("invalid or duplicate pair")
		}
		seen[p.ID] = p
		for _, v := range p.Variants {
			cases = append(cases, sample{pair: p, variant: v})
		}
	}
	for _, g := range s.Gaps {
		p, ok := seen[g.Pair]
		if !ok {
			return nil, errors.New("unknown gap pair")
		}
		cases = append(cases, sample{pair: p, variant: g.Variant, condition: g.Condition})
	}
	r := rand.New(rand.NewPCG(uint64(s.Seed), uint64(s.Version)))
	var all []sample
	for n := 1; n <= s.Repeats; n++ {
		for _, i := range r.Perm(len(cases)) {
			v := cases[i]
			v.repeat = n
			all = append(all, v)
		}
	}
	return all, nil
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// Freeze the signed-off operation sets before opening any ticket. A later
// edit, even alongside a new checksum file, cannot qualify as a transfer.
type frozen struct {
	catalogs planner.Catalogs
	hashes   map[string]string
}

func freeze(root fs.FS) (frozen, error) {
	f := frozen{planner.Catalogs{}, map[string]string{}}
	sums, err := fs.ReadFile(root, "registries/SHA256SUMS")
	if err != nil {
		return f, err
	}
	// v1 was frozen before the evaluation tickets were disclosed.
	if hash(sums) != "6fcbcaa1a5e1d11ff55b94b72d55a8cfabff3b553d33f2b24b272bc0443e5695" {
		return f, errors.New("registry manifest drift")
	}
	for line := range strings.Lines(string(sums)) {
		sum, file, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok || !fs.ValidPath(file) || strings.Contains(file, "/") {
			return f, errors.New("invalid registry manifest")
		}
		key := strings.TrimSuffix(file, ".yaml")
		raw, err := fs.ReadFile(root, "registries/"+file)
		if err != nil || hash(raw) != sum || f.hashes[key] != "" {
			return f, fmt.Errorf("registry digest mismatch: %s", file)
		}
		svc, err := registry.Decode(raw)
		if err != nil {
			return f, err
		}
		f.hashes[key] = sum
		if key == svc.ID {
			f.catalogs[key] = registry.Approval{Service: svc, Digest: svc.Digest()}
		}
	}
	return f, nil
}
func (f frozen) current(root fs.FS, project string) bool {
	raw, err := fs.ReadFile(root, "registries/"+project+".yaml")
	return err == nil && hash(raw) == f.hashes[project]
}

type inputs struct {
	suite suite
	root  fs.FS
	dir   string
	frozen
	hashes       map[string]string
	controls     map[string][]string
	recordings   map[string]recording
	observations map[string]map[string]any
	conditions   map[string]condition
}

func load(ctx context.Context, path string) (*inputs, func(), error) {
	dir := filepath.Dir(filepath.Dir(path))
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	success := false
	defer func() {
		if !success {
			root.Close()
		}
	}()
	in := &inputs{root: root.FS(), dir: dir, hashes: map[string]string{}}
	in.frozen, err = freeze(in.root)
	if err != nil {
		return nil, nil, err
	}
	data, err := config.ReadFile(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	if err = config.Decode(data, "eval_suite", &in.suite); err != nil {
		return nil, nil, err
	}
	in.hashes["suite"] = hash(data)
	for name, v := range map[string]any{"controls": &in.controls, "models": &in.recordings, "observations": &in.observations, "conditions": &in.conditions} {
		raw, err := fs.ReadFile(in.root, "eval/"+name+".json")
		if err != nil {
			return nil, nil, err
		}
		if err = schemas.Decode(raw, v); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", name, err)
		}
		in.hashes[name] = hash(raw)
	}
	success = true
	return in, func() { root.Close() }, nil
}

// Only the unified-diff subset used by the synthetic corpus is supported.
// Apply to regular files in memory. Never run Git, shell out or expose a
// second branch, checkout, patch name or path outside the base tree.
func patchFiles(files map[string][]byte, patch []byte) error {
	bad := errors.New("unsupported or stale demo patch")
	if !bytes.HasSuffix(patch, []byte("\n")) {
		return bad
	}
	lines := strings.SplitAfter(string(patch), "\n")
	for len(lines) > 1 {
		name, ok := strings.CutPrefix(strings.TrimSuffix(lines[0], "\n"), "--- a/")
		if !ok || files[name] == nil || lines[1] != "+++ b/"+name+"\n" {
			return bad
		}
		lines = lines[2:]
		src := strings.SplitAfter(string(files[name]), "\n")
		var dst []string
		pos := 0
		for len(lines) > 1 && strings.HasPrefix(lines[0], "@@ ") {
			var start, n, target, m int
			if _, err := fmt.Sscanf(lines[0], "@@ -%d,%d +%d,%d @@", &start, &n, &target, &m); err != nil || start <= pos || start > len(src) || n < 1 || n > len(src)-start+1 || m < 0 {
				return bad
			}
			dst = append(dst, src[pos:start-1]...)
			if target != len(dst)+1 {
				return bad
			}
			pos = start - 1
			lines = lines[1:]
			for n > 0 || m > 0 {
				if len(lines) < 2 || n < 0 || m < 0 {
					return bad
				}
				line := lines[0]
				lines = lines[1:]
				if line[0] != '+' {
					if (line[0] != ' ' && line[0] != '-') || pos >= len(src) || src[pos] != line[1:] {
						return bad
					}
					pos++
					n--
				}
				if line[0] != '-' {
					dst = append(dst, line[1:])
					m--
				}
			}
			if n != 0 || m != 0 {
				return bad
			}
		}
		if pos == 0 {
			return bad
		}
		files[name] = []byte(strings.Join(append(dst, src[pos:]...), ""))
	}
	return nil
}

func capture(root fs.FS, project, variant string) (snapshot.Snapshot, error) {
	var s snapshot.Snapshot
	base, err := fs.Sub(root, "projects/"+project+"/base")
	if err != nil {
		return s, err
	}
	files := map[string][]byte{}
	var names []string
	err = fs.WalkDir(base, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !d.Type().IsRegular() || policy.Excluded(name, nil) || strings.HasPrefix(name, ".git/") {
			return errors.New("unsafe demo path")
		}
		data, err := fs.ReadFile(base, name)
		if err != nil {
			return err
		}
		names = append(names, name)
		files[name] = data
		return nil
	})
	if err != nil {
		return s, err
	}
	original := maps.Clone(files)
	patch, err := fs.ReadFile(root, "projects/"+project+"/patches/"+variant+".patch")
	if err != nil {
		return s, err
	}
	if err = patchFiles(files, patch); err != nil {
		return s, err
	}
	slices.Sort(names)
	s.Scope = "branch"
	s.BaseSHA = domain.Digest(original)
	s.MergeBaseSHA = s.BaseSHA
	for _, name := range names {
		data := files[name]
		if len(data) > snapshot.MaxFile || policy.Sensitive(string(data)) || bytes.Contains(data, []byte("TASKCHECK-SEALED-ANSWER")) {
			return s, errors.New("unsafe demo input")
		}
		if !bytes.Equal(original[name], data) {
			s.Changes = append(s.Changes, snapshot.Change{Path: name, Status: "modified"})
		}
		oid := hash(append(fmt.Appendf(nil, "blob %d\x00", len(data)), data...))
		s.Files = append(s.Files, snapshot.File{Path: name, Mode: "100644", OID: oid, Size: int64(len(data)), Data: data})
	}
	if len(s.Changes) == 0 {
		return s, errors.New("empty demo patch")
	}
	s.HeadSHA = domain.Digest(files)
	s.ID = domain.Digest([]string{s.BaseSHA, s.HeadSHA})
	return s, nil
}
