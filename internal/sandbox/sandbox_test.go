package sandbox

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var labels = Labels{RunID: "run-1", JobID: "job-2", Created: time.Unix(100, 0)}
var image = "sha256:" + strings.Repeat("a", 64)

func TestT24_HardenedSpec(t *testing.T) {
	s := HardenedSpec(image, labels)
	if err := s.Validate(); err != nil || s.NetworkMode != "none" {
		t.Fatal(s, err)
	}
	for _, name := range []string{"/home/user", "/worktree", "/var/run/docker.sock"} {
		bad := s
		bad.Mounts = []string{name}
		if bad.Validate() == nil {
			t.Errorf("accepted mount %s", name)
		}
	}
	for name, edit := range map[string]func(*ContainerSpec){
		"image":      func(s *ContainerSpec) { s.Image = "latest" },
		"root":       func(s *ContainerSpec) { s.User = "0" },
		"privileges": func(s *ContainerSpec) { s.NoNewPrivileges = false },
		"caps":       func(s *ContainerSpec) { s.CapDrop = nil },
		"writable":   func(s *ContainerSpec) { s.ReadonlyRootfs = false },
		"bridge":     func(s *ContainerSpec) { s.NetworkMode = "bridge" },
		"host":       func(s *ContainerSpec) { s.NetworkMode = "host" },
		"unbound":    func(s *ContainerSpec) { s.NetworkMode = "internal" },
		"memory":     func(s *ContainerSpec) { s.Memory = 0 },
		"pids":       func(s *ContainerSpec) { s.PidsLimit = -1 },
		"cpu":        func(s *ContainerSpec) { s.NanoCPUs = 0 },
		"disk":       func(s *ContainerSpec) { s.TmpfsBytes = 0 },
		"time":       func(s *ContainerSpec) { s.Timeout = 0 },
		"job":        func(s *ContainerSpec) { s.Labels.JobID = "" },
		"run":        func(s *ContainerSpec) { s.Labels.RunID = "" },
		"created":    func(s *ContainerSpec) { s.Labels.Created = time.Time{} },
	} {
		bad := s
		edit(&bad)
		if bad.Validate() == nil {
			t.Errorf("accepted unsafe %s", name)
		}
	}
}

// fakeEngine is test-only. It shares the production deadline/cleanup path.
type fakeEngine struct {
	resources map[Labels]bool
	events    []string
	done      chan struct{}
}

func (f *fakeEngine) ImagePresent(_ context.Context, id string) (bool, error) {
	return id == image && len(f.resources) > 0, nil
}
func (f *fakeEngine) BuildImageFromScratch(_ context.Context, _ []byte, l Labels) (string, error) {
	f.resources[l] = true
	return image, nil
}
func (f *fakeEngine) CreateNetwork(_ context.Context, l Labels) (string, error) {
	f.resources[l] = true
	return strings.Repeat("b", 64), nil
}
func (f *fakeEngine) Run(ctx context.Context, s ContainerSpec) (Container, error) {
	return Launch(ctx, f, s, func(ctx context.Context) (Container, error) { return f, nil })
}
func (f *fakeEngine) Reap(ctx context.Context, l Labels) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.events = append(f.events, "reap")
	delete(f.resources, l)
	close(f.done)
	return nil
}
func (f *fakeEngine) Wait(ctx context.Context) (int, error)        { <-ctx.Done(); return -1, ctx.Err() }
func (f *fakeEngine) Logs(context.Context) ([]byte, []byte, error) { return nil, nil, nil }
func (f *fakeEngine) Stop(ctx context.Context) error {
	f.events = append(f.events, "stop")
	return ctx.Err()
}

func TestT24_StopAndReap(t *testing.T) {
	for _, mode := range []string{"timeout", "cancel", "cancel-without-wait", "wait-timeout"} {
		t.Run(mode, func(t *testing.T) {
			other := labels
			other.JobID = "unrelated"
			f := &fakeEngine{resources: map[Labels]bool{other: true}, done: make(chan struct{})}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			id, _ := f.BuildImageFromScratch(ctx, []byte("fixture"), labels)
			s := HardenedSpec(id, labels)
			s.NetworkMode = "internal"
			s.NetworkID, _ = f.CreateNetwork(ctx, labels)
			if mode == "timeout" {
				s.Timeout = time.Millisecond
			}
			c, err := f.Run(ctx, s)
			if err != nil {
				t.Fatal(err)
			}
			wait, done := context.WithTimeout(t.Context(), 2*time.Second)
			defer done()
			want := context.DeadlineExceeded
			if strings.HasPrefix(mode, "cancel") {
				cancel()
				want = context.Canceled
			}
			if mode == "wait-timeout" {
				var expire context.CancelFunc
				wait, expire = context.WithTimeout(wait, time.Millisecond)
				defer expire()
			}
			if mode == "cancel-without-wait" {
				select {
				case <-f.done:
				case <-wait.Done():
					t.Fatal("leaked service")
				}
			} else if _, err := c.Wait(wait); !errors.Is(err, want) {
				t.Fatalf("expected %v, got %v", want, err)
			}
			if !slices.Equal(f.events, []string{"stop", "reap"}) || f.resources[labels] || !f.resources[other] {
				t.Fatalf("%v %v", f.events, f.resources)
			}
		})
	}
}

func TestT24_InterruptedStart(t *testing.T) {
	f := &fakeEngine{resources: map[Labels]bool{labels: true}, done: make(chan struct{})}
	_, err := Launch(t.Context(), f, HardenedSpec(image, labels), func(context.Context) (Container, error) {
		return f, context.Canceled
	})
	if !errors.Is(err, context.Canceled) || !slices.Equal(f.events, []string{"stop", "reap"}) || f.resources[labels] {
		t.Fatalf("partial start: %v, events %v", err, f.events)
	}
}
