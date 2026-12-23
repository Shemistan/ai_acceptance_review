package sandbox

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Cleanup must still work when the job deadline has already passed.
func Cleanup(e Engine, l Labels) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return e.Reap(ctx, l)
}

type managed struct {
	Container
	lifetime context.Context
	cancel   context.CancelFunc
	unwatch  func() bool
	abort    func() error
}

// Launch bounds creation and runtime even when the caller is busy probing a
// service and has not yet called Wait. Cancellation ends the entire job.
func Launch(ctx context.Context, e Engine, s ContainerSpec, start func(context.Context) (Container, error)) (Container, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	life, cancel := context.WithTimeout(ctx, s.Timeout)
	c, err := start(life)
	if err != nil {
		cancel()
		return nil, errors.Join(err, abort(e, s.Labels, c))
	}
	m := &managed{Container: c, lifetime: life, cancel: cancel}
	m.abort = sync.OnceValue(func() error { return abort(e, s.Labels, c) })
	m.unwatch = context.AfterFunc(life, func() { m.abort() })
	return m, nil
}

func abort(e Engine, labels Labels, c Container) error {
	var stopErr error
	if c != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		stopErr = c.Stop(ctx)
		cancel()
	}
	return errors.Join(stopErr, Cleanup(e, labels))
}

func (m *managed) Wait(ctx context.Context) (int, error) {
	wait, cancel := context.WithCancel(ctx)
	defer cancel()
	unregister := context.AfterFunc(m.lifetime, cancel)
	defer unregister()
	code, err := m.Container.Wait(wait)
	m.unwatch()
	cause := m.lifetime.Err()
	m.cancel()
	if err != nil || cause != nil || ctx.Err() != nil {
		return -1, errors.Join(cause, ctx.Err(), err, m.abort())
	}
	return code, nil
}

func (m *managed) Stop(ctx context.Context) error {
	err := m.Container.Stop(ctx)
	m.unwatch()
	cause := m.lifetime.Err()
	m.cancel()
	if err != nil || cause != nil {
		return errors.Join(err, cause, m.abort())
	}
	return nil
}
