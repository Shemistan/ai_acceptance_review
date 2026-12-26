package evidence

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"syscall"
)

// Files uses an owner-selected, private directory outside the snapshot.
type Files struct {
	Root   *os.Root
	Prefix string
}

var fileName = regexp.MustCompile(`^[a-f0-9]{64}\.json$`)

func (s Files) Put(ctx context.Context, ref string, b []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.Root == nil || !fileName.MatchString(ref) || digest(b)[7:]+".json" != ref {
		return errors.New("invalid artifact")
	}
	f, err := s.Root.OpenFile(s.Prefix+ref, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err = errors.Join(err, f.Close()); err != nil {
		_ = s.Root.Remove(s.Prefix + ref)
	}
	return err
}
func (s Files) Get(ctx context.Context, ref string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.Root == nil || !fileName.MatchString(ref) {
		return nil, errors.New("invalid artifact reference")
	}
	f, err := s.Root.OpenFile(s.Prefix+ref, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 192<<20 {
		return nil, errors.New("invalid artifact file")
	}
	return io.ReadAll(io.LimitReader(f, info.Size()+1))
}
