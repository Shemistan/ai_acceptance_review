package roles

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Shemistan/taskcheck/internal/runner"
)

func readRoles(ctx context.Context, opt Options, base map[string]Role) (map[string]Role, error) {
	files := map[string]Role{}
	add := func(name string, raw []byte, project bool) error {
		r, err := parse(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if r.Stage != "" {
			return fmt.Errorf("%s: stage reserved for built-ins", name)
		}
		if project && opt.ApprovedProject[r.ID] != r.Hash {
			return fmt.Errorf("%s: project role not approved", name)
		}
		_, custom := files[r.ID]
		_, existing := base[r.ID]
		if (custom || existing) && opt.Replacements[r.ID] != r.Hash {
			return fmt.Errorf("%s: duplicate role %s", name, r.ID)
		}
		files[r.ID] = r
		return nil
	}
	if opt.UserDir != "" {
		if !filepath.IsAbs(opt.UserDir) {
			return nil, errors.New("expected absolute user role directory")
		}
		info, err := os.Lstat(opt.UserDir)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil {
			if !info.IsDir() || (opt.Project != "" && !runner.Outside(opt.Project, opt.UserDir)) {
				return nil, errors.New("untrusted user role directory")
			}
			if err := readDir(ctx, opt.UserDir, ".", false, add); err != nil {
				return nil, err
			}
		}
	}
	if opt.Project != "" {
		if err := readDir(ctx, opt.Project, ".taskcheck/roles", true, add); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// Anchor lookup in the supplied root, even if a project directory changes
// during the read. Reject links and special files before reading any bytes.
func readDir(ctx context.Context, root, dir string, project bool, add func(string, []byte, bool) error) error {
	tree, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer tree.Close()
	if project {
		for _, path := range []string{".taskcheck", dir} {
			info, err := tree.Lstat(path)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("%s: expected directory", path)
			}
		}
	}
	entries, err := fs.ReadDir(tree.FS(), dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		name := filepath.Join(dir, entry.Name())
		raw, err := readFile(tree, name)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := add(name, raw, project); err != nil {
			return err
		}
	}
	return nil
}

func readFile(tree *os.Root, name string) ([]byte, error) {
	info, err := tree.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxFileBytes {
		return nil, errors.New("invalid role file or size")
	}
	f, err := tree.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, errors.New("role source changed")
	}
	return io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
}
