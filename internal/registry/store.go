package registry

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/domain"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Approval struct {
	Service  Service   `json:"registry"`
	Digest   string    `json:"registry_digest"`
	Project  string    `json:"project"`
	Settings string    `json:"settings_digest"`
	Author   string    `json:"author"`
	At       time.Time `json:"approved_at"`
}
type Store interface {
	Load(context.Context, string) (Approval, error)
	Save(context.Context, Approval) error
}
type Files struct{ dir, project string }

var validID = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]{0,127}$`)

func Open(repo string) (Files, error) {
	root, err := filepath.Abs(repo)
	if err != nil {
		return Files{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Files{}, err
	}
	dir := config.Dir()
	if !filepath.IsAbs(dir) {
		return Files{}, errors.New("config: missing user directory")
	}
	// Check the existing parent before creating anything, including via symlinks.
	for p := dir; ; p = filepath.Dir(p) {
		resolved, e := filepath.EvalSymlinks(p)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil {
			return Files{}, e
		}
		rel, e := filepath.Rel(root, resolved)
		if e != nil || filepath.IsLocal(rel) {
			return Files{}, errors.New("config: registry inside project")
		}
		break
	}
	project := domain.Digest(root)
	return Files{filepath.Join(dir, "services", project), project}, nil
}
func (f Files) Project() string { return f.project }
func (f Files) filename(id string) (string, error) {
	if !validID.MatchString(id) || f.project == "" {
		return "", errors.New("invalid service_id or registry")
	}
	return domain.Digest(id) + ".json", nil
}
func (f Files) directory(create bool) (*os.Root, error) {
	// Never follow services/ or project links into an untrusted checkout.
	for _, dir := range []string{filepath.Dir(filepath.Dir(f.dir)), filepath.Dir(f.dir), f.dir} {
		if create {
			if err := os.MkdirAll(dir, 0700); err != nil {
				return nil, err
			}
		}
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || info.Mode().Perm()&0022 != 0 {
			return nil, fmt.Errorf("unsafe registry directory %q", dir)
		}
	}
	return os.OpenRoot(f.dir)
}
func (f Files) Load(ctx context.Context, id string) (Approval, error) {
	var a Approval
	name, err := f.filename(id)
	if err != nil {
		return a, err
	}
	if err = ctx.Err(); err != nil {
		return a, err
	}
	return f.load(name, id)
}
func (f Files) load(name, id string) (Approval, error) {
	var a Approval
	root, err := f.directory(false)
	if err != nil {
		return a, err
	}
	defer root.Close()
	info, err := root.Lstat(name)
	if err != nil {
		return a, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 2*config.MaxBytes {
		return a, errors.New("unsafe registry record")
	}
	data, err := root.ReadFile(name)
	if err != nil {
		return a, err
	}
	if err = schemas.Decode(data, &a); err != nil {
		return Approval{}, err
	}
	expected, err := f.filename(a.Service.ID)
	if err != nil || expected != name || a.Project != f.project || id != "" && a.Service.ID != id || a.Digest != a.Service.Digest() || a.Author == "" || a.At.IsZero() || a.Settings == "" {
		return Approval{}, errors.New("registry binding mismatch")
	}
	return a, a.Service.Validate()
}
func (f Files) Save(ctx context.Context, a Approval) error {
	name, err := f.filename(a.Service.ID)
	if err != nil {
		return err
	}
	if a.Project != f.project || a.Digest != a.Service.Digest() {
		return errors.New("registry binding mismatch")
	}
	if err = a.Service.Validate(); err != nil {
		return err
	}
	root, err := f.directory(true)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := rand.Text()
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	err = json.NewEncoder(file).Encode(a)
	if err = errors.Join(err, file.Sync(), file.Close(), ctx.Err()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

// Approve shows the exact previous and proposed rights. Never reopen a
// candidate after confirmation or share mutable draft maps with the store.
func Approve(ctx context.Context, store Store, s Service, project, settings, author string, now func() time.Time, confirm func(string) bool) (Approval, error) {
	if err := s.Validate(); err != nil {
		return Approval{}, err
	}
	if project == "" || settings == "" || author == "" || now == nil || confirm == nil {
		return Approval{}, errors.New("owner approval required")
	}
	old, err := store.Load(ctx, s.ID)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Approval{}, err
	}
	if err == nil && s.Revision <= old.Service.Revision {
		return Approval{}, errors.New("version: must increase")
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return Approval{}, err
	}
	var frozen Service
	if err = schemas.Decode(raw, &frozen); err != nil {
		return Approval{}, err
	}
	a := Approval{frozen, frozen.Digest(), project, settings, author, now().UTC()}
	diff, err := json.MarshalIndent(map[string]any{"previous": old, "proposed": a}, "", "  ")
	if err != nil {
		return Approval{}, err
	}
	if !confirm(string(diff)) {
		return Approval{}, errors.New("approval denied")
	}
	if err = store.Save(ctx, a); err != nil {
		return Approval{}, err
	}
	return a, nil
}

func WriteDraft(w io.Writer, s Service) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}

// Approved includes custom service IDs as well as discovery-generated IDs.
// Each file must still match its project, hashed filename and active grants.
func (f Files) Approved(ctx context.Context, settings string) []Approval {
	root, err := f.directory(false)
	if err != nil {
		return nil
	}
	defer root.Close()
	entries, err := os.ReadDir(root.Name())
	if err != nil {
		return nil
	}
	var list []Approval
	for _, entry := range entries {
		if ctx.Err() != nil {
			break
		}
		if len(entry.Name()) != 69 || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		a, err := f.load(entry.Name(), "")
		if err == nil && a.Settings == settings {
			list = append(list, a)
		}
	}
	return list
}
