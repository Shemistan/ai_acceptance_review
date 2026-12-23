package gobuild

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/policy"
)

func copySnapshot(ctx context.Context, src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("expected a snapshot directory, not a link")
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer root.Close()
	mod, err := root.Lstat("go.mod")
	if err != nil || !mod.Mode().IsRegular() {
		return errors.New("unsupported: expected go.mod in snapshot root")
	}
	remaining := int64(128 << 20)
	entries := 50000
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		entries--
		if entries < 0 || strings.Count(name, "/") > 64 || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 || policy.Excluded(name, nil) {
			return errors.New("unsafe or oversized Go snapshot")
		}
		target := filepath.Join(dst, name)
		if d.IsDir() {
			return os.Mkdir(target, 0700)
		}
		if !d.Type().IsRegular() {
			return errors.New("Go snapshot contains a link or special file")
		}
		// The Go assembler can open absolute #include paths on the host.
		if strings.EqualFold(filepath.Ext(name), ".s") {
			return errors.New("unsupported: candidate assembly in host build")
		}
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > remaining {
			return errors.New("invalid or oversized snapshot file")
		}
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		n, err := io.Copy(out, io.LimitReader(f, info.Size()+1))
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if n != info.Size() {
			return errors.New("Go snapshot changed")
		}
		remaining -= n
		return closeErr
	})
}
