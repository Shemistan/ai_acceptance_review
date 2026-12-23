package recheck

import (
	"errors"
	"os"
	"path/filepath"
)

// OpenEvidence is read-only and never recreates purged directories.
func OpenEvidence(root, run string) (*os.Root, error) {
	if !filepath.IsLocal(run) || filepath.Base(run) != run || run == "." {
		return nil, errors.New("invalid run id")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"runs", run, "evidence"} {
		info, e := dir.Lstat(name)
		if e != nil || !info.IsDir() {
			dir.Close()
			return nil, errors.New("artifact_lost: evidence directory")
		}
		child, e := dir.OpenRoot(name)
		dir.Close()
		if e != nil {
			return nil, e
		}
		dir = child
	}
	return dir, nil
}
