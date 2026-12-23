package snapshot

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"

	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/runner"
)

func Capture(ctx context.Context, proc runner.Process, opt Options) (Snapshot, error) {
	if opt.Repo == "" {
		opt.Repo = "."
	}
	if opt.Head == "" {
		opt.Head = "HEAD"
	}
	if opt.Scope == "" {
		opt.Scope = "branch"
	}
	if opt.Scope == "branch" && opt.Base == "" {
		return Snapshot{}, ErrBase
	}
	g := git{proc, opt}
	prefix, err := g.run(ctx, nil, "rev-parse", "--show-prefix")
	if err != nil {
		return Snapshot{}, err
	}
	if len(strings.TrimSpace(string(prefix))) > 0 {
		return Snapshot{}, errors.New("--repo: укажите корень репозитория")
	}
	for range 2 {
		s, err := g.capture(ctx)
		if !errors.Is(err, ErrChanged) {
			return s, err
		}
	}
	return Snapshot{}, ErrChanged
}

func (g git) capture(ctx context.Context) (Snapshot, error) {
	s := Snapshot{Scope: g.Scope, Outside: []string{}, Files: []File{}}
	head, err := g.resolve(ctx, g.Head)
	if err != nil {
		return s, err
	}
	s.HeadSHA, s.BaseSHA, s.MergeBaseSHA = head, head, head
	if g.Scope == "branch" {
		s.BaseSHA, err = g.resolve(ctx, g.Base)
		if err != nil {
			return s, err
		}
		b, err := g.run(ctx, nil, "merge-base", "--all", s.BaseSHA, head)
		if err != nil || !oidPattern.MatchString(strings.TrimSpace(string(b))) {
			return s, ErrBase
		}
		s.MergeBaseSHA = strings.TrimSpace(string(b))
	}
	base, err := g.list(ctx, s.MergeBaseSHA)
	if err != nil {
		return s, err
	}
	index, err := g.list(ctx, "")
	if err != nil {
		return s, err
	}
	files := index
	if g.Scope == "branch" {
		files, err = g.list(ctx, head)
		if err != nil {
			return s, err
		}
	}
	if g.Scope != "staged" {
		others, err := g.others(ctx)
		if err != nil {
			return s, err
		}
		work, err := g.worktree(ctx, index, others, len(head))
		if err != nil {
			return s, err
		}
		if g.Scope == "worktree" {
			files = work
			if !g.IncludeUntracked {
				s.Outside = append(s.Outside, others...)
			}
		} else {
			local, err := g.list(ctx, "HEAD")
			if err != nil {
				return s, err
			}
			outside := map[string]bool{}
			for _, ch := range append(changes(local, index), changes(index, work)...) {
				outside[ch.Path] = true
				if ch.OldPath != "" {
					outside[ch.OldPath] = true
				}
			}
			for _, name := range others {
				outside[name] = true
			}
			s.Outside = slices.AppendSeq(s.Outside, maps.Keys(outside))
			slices.Sort(s.Outside)
		}
	}
	if g.Scope != "worktree" {
		files = maps.Clone(files)
		if err := g.blobs(ctx, files); err != nil {
			return s, err
		}
	}
	again, err := g.list(ctx, "")
	if err != nil {
		return s, err
	}
	if !same(index, again) {
		return s, ErrChanged
	}
	if g.Scope == "worktree" {
		others, err := g.others(ctx)
		if err != nil {
			return s, err
		}
		second, err := g.worktree(ctx, again, others, len(head))
		if err != nil {
			return s, err
		}
		if !same(files, second) {
			return s, ErrChanged
		}
	}
	if now, err := g.resolve(ctx, g.Head); err != nil || now != head {
		return s, ErrChanged
	}
	if g.Scope == "branch" {
		if now, err := g.resolve(ctx, g.Base); err != nil || now != s.BaseSHA {
			return s, ErrChanged
		}
	}
	s.Changes = changes(base, files)
	for _, name := range keys(files) {
		s.Files = append(s.Files, files[name])
	}
	// Outside paths and in-memory bytes do not participate in identity.
	digest := sha256.New()
	err = json.NewEncoder(digest).Encode([]any{"manifest-v1", s.Scope, s.BaseSHA, s.MergeBaseSHA, s.HeadSHA, s.Files})
	if err != nil {
		return s, err
	}
	s.ID = fmt.Sprintf("%x", digest.Sum(nil))
	return s, nil
}

func same(a, b tree) bool {
	return maps.EqualFunc(a, b, func(x, y File) bool {
		return x.Mode == y.Mode && x.OID == y.OID && x.Omitted == y.Omitted && x.Size == y.Size
	})
}

func (g git) worktree(ctx context.Context, index tree, others []string, oidLen int) (tree, error) {
	root, err := os.OpenRoot(g.Repo)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files := maps.Clone(index)
	if g.IncludeUntracked {
		for _, name := range others {
			files[name] = File{Path: name}
		}
	}
	if len(files) > maxFiles {
		return nil, errors.New("worktree: file limit exceeded")
	}
	var total int64
	for _, name := range keys(files) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		f := files[name]
		if f.Omitted == "excluded" || policy.Excluded(name, g.Exclude) {
			f.Omitted = "excluded"
			files[name] = f
			continue
		}
		if strings.Count(name, "/") > 64 {
			f.Omitted = "depth_limit"
			files[name] = f
			continue
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			delete(files, name)
			continue
		}
		if err != nil {
			return nil, err
		}
		f.Size = info.Size()
		f.Omitted = ""
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			f.Mode = "120000"
			f.Omitted = "symlink"
			link, err := root.Readlink(name)
			if err != nil {
				return nil, ErrChanged
			}
			h := blobHash(oidLen, int64(len(link)))
			io.WriteString(h, link)
			f.OID = fmt.Sprintf("%x", h.Sum(nil))
		case info.IsDir() && f.Mode == "160000":
			f.Omitted = "submodule"
		case info.IsDir():
			delete(files, name)
			continue
		case !info.Mode().IsRegular():
			f.Omitted = "special"
			f.OID = ""
		default:
			f.Mode = "100644"
			if info.Mode()&0111 != 0 {
				f.Mode = "100755"
			}
			if f.Size > maxTotal-total {
				f.Omitted = "total_limit"
				f.OID = ""
				break
			}
			total += f.Size
			if err := readFile(root, info, &f, oidLen); err != nil {
				return nil, err
			}
		}
		files[name] = f
	}
	return files, nil
}

// Use Git's repository object format for comparison with ls-tree/ls-files.
func blobHash(oidLen int, size int64) hash.Hash {
	var h hash.Hash = sha256.New()
	if oidLen == 40 {
		h = sha1.New()
	}
	fmt.Fprintf(h, "blob %d\x00", size)
	return h
}

func readFile(root *os.Root, before os.FileInfo, f *File, oidLen int) error {
	file, err := root.OpenFile(f.Path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ELOOP) {
			return ErrChanged
		}
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() != f.Size {
		return ErrChanged
	}
	h := blobHash(oidLen, f.Size)
	r := io.LimitReader(file, f.Size+1)
	var n int64
	if f.Size > MaxFile {
		f.Omitted = "size_limit"
		n, err = io.Copy(h, r)
	} else {
		var data []byte
		data, err = io.ReadAll(io.TeeReader(r, h))
		n = int64(len(data))
		classify(f, data)
	}
	if err != nil {
		return err
	}
	if n != f.Size {
		return ErrChanged
	}
	f.OID = fmt.Sprintf("%x", h.Sum(nil))
	return nil
}

func changes(base, files tree) []Change {
	removed := map[string][]string{}
	for _, name := range keys(base) {
		if _, ok := files[name]; !ok {
			oid := base[name].OID
			removed[oid] = append(removed[oid], name)
		}
	}
	result := []Change{}
	for _, name := range keys(files) {
		f := files[name]
		old, found := base[name]
		if found {
			if old.Mode != f.Mode || old.OID != f.OID {
				result = append(result, Change{Status: "modified", Path: name})
			}
		} else if from := removed[f.OID]; len(from) > 0 && f.OID != "" {
			result = append(result, Change{Status: "renamed", Path: name, OldPath: from[0]})
			removed[f.OID] = from[1:]
		} else {
			result = append(result, Change{Status: "added", Path: name})
		}
	}
	for _, names := range removed {
		for _, name := range names {
			result = append(result, Change{Status: "deleted", Path: name})
		}
	}
	slices.SortFunc(result, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return result
}
