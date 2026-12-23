package snapshot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Shemistan/taskcheck/internal/policy"
	"github.com/Shemistan/taskcheck/internal/runner"
)

// Export materializes only captured bytes. Never fill missing files from HEAD
// or the working tree. A partial build input cannot identify the candidate.
func Export(ctx context.Context, s Snapshot, repo string) (string, error) {
	if s.ID == "" || !runner.Outside(repo, os.TempDir()) {
		return "", errors.New("unsafe export root")
	}
	dir, err := os.MkdirTemp("", "taskcheck-snapshot-")
	if err != nil {
		return "", err
	}
	if err = writeSnapshot(ctx, dir, s); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func writeSnapshot(ctx context.Context, dir string, s Snapshot) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range s.Files {
		if err = ctx.Err(); err != nil {
			return err
		}
		if f.Omitted == "excluded" {
			continue
		}
		if f.Omitted != "" || !validPath(f.Path) || policy.Excluded(f.Path, nil) || f.Mode != "100644" && f.Mode != "100755" || int64(len(f.Data)) != f.Size || policy.Sensitive(string(f.Data)) {
			return errors.New("unsupported: incomplete or unsafe snapshot")
		}
		h := blobHash(len(f.OID), f.Size)
		h.Write(f.Data)
		if fmt.Sprintf("%x", h.Sum(nil)) != f.OID {
			return ErrChanged
		}
		if err = root.MkdirAll(filepath.Dir(f.Path), 0700); err != nil {
			return err
		}
		file, err := root.OpenFile(f.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		_, err = file.Write(f.Data)
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
	}
	return nil
}
