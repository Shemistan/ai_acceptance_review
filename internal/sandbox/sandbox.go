// Package sandbox defines the isolation boundary for disposable OCI jobs.
package sandbox

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"
)

type Engine interface {
	ImagePresent(context.Context, string) (bool, error)
	BuildImageFromScratch(context.Context, []byte, Labels) (string, error)
	CreateNetwork(context.Context, Labels) (string, error)
	Run(context.Context, ContainerSpec) (Container, error)
	Reap(context.Context, Labels) error
}

// Callers own the job, including its image and network. Defer Cleanup before
// provisioning. After a normal Wait, Logs remain available until Cleanup.
type Container interface {
	Wait(context.Context) (int, error)
	Logs(context.Context) (stdout, stderr []byte, err error)
	Stop(context.Context) error
}

type Labels struct {
	RunID, JobID string
	Created      time.Time
}

func (l Labels) Map() map[string]string {
	return map[string]string{
		"taskcheck.run_id":  l.RunID,
		"taskcheck.job_id":  l.JobID,
		"taskcheck.created": l.Created.UTC().Format(time.RFC3339Nano),
	}
}

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func (l Labels) Validate() error {
	if !idPattern.MatchString(l.RunID) || !idPattern.MatchString(l.JobID) || l.Created.IsZero() {
		return errors.New("missing or invalid TaskCheck ownership labels")
	}
	return nil
}

type ContainerSpec struct {
	Image                                   string
	Args                                    []string
	Labels                                  Labels
	NetworkMode, NetworkID, NetworkAlias    string
	Mounts                                  []string
	User                                    string
	ReadonlyRootfs, NoNewPrivileges         bool
	CapDrop                                 []string
	PidsLimit, Memory, NanoCPUs, TmpfsBytes int64
	Timeout                                 time.Duration
}

func HardenedSpec(image string, l Labels) ContainerSpec {
	return ContainerSpec{
		Image: image, Labels: l, NetworkMode: "none", User: "65534",
		ReadonlyRootfs: true, NoNewPrivileges: true, CapDrop: []string{"ALL"},
		PidsLimit: 128, Memory: 512 << 20, NanoCPUs: 1e9, TmpfsBytes: 64 << 20, Timeout: time.Minute,
	}
}

func ValidDigest(s string) bool { return digestPattern.MatchString(s) }

func (s ContainerSpec) Validate() error {
	if err := s.Labels.Validate(); err != nil {
		return err
	}
	if !ValidDigest(s.Image) {
		return errors.New("expected immutable image digest")
	}
	if len(s.Mounts) != 0 {
		return errors.New("host mounts forbidden")
	}
	if s.User != "65534" || !s.ReadonlyRootfs || !s.NoNewPrivileges || !slices.Equal(s.CapDrop, []string{"ALL"}) {
		return errors.New("unsafe container privileges")
	}
	if s.PidsLimit <= 0 || s.Memory <= 0 || s.NanoCPUs <= 0 || s.TmpfsBytes <= 0 || s.Timeout <= 0 {
		return errors.New("missing container limits")
	}
	switch s.NetworkMode {
	case "none":
		if s.NetworkID == "" && s.NetworkAlias == "" {
			return nil
		}
	case "internal":
		if ValidDigest("sha256:"+s.NetworkID) && (s.NetworkAlias == "" || idPattern.MatchString(s.NetworkAlias)) {
			return nil
		}
	}
	return errors.New("expected none or a private job network")
}
