package m4

import (
	"context"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

type Event struct{ ID, Action, Producer string }
type Effects struct {
	Action, EventID, Consumer string
	Count                     int
}

// EventStand is a trusted service binding. Start provisions disposable OCI
// services and returns their measured identities. Read uses a separate session.
type EventStand interface {
	Start(context.Context, sandbox.Engine, sandbox.Labels) (evidence.Binding, evidence.Environment, error)
	Publish(ctx context.Context, action string) (Event, error)
	Deliver(ctx context.Context, event Event, dependencyDown bool) (Delivery, error)
	RestartConsumer(context.Context) error
	Read(ctx context.Context, action string) (Effects, error)
}

type Delivery string

const (
	Acknowledged     Delivery = "acknowledged"
	DependencyFailed Delivery = "dependency_failed"
)

type EventRecipe struct{ Producer, Consumer, Action string }

type EventTrace struct {
	Event    Event
	Consumer string
	Steps    []string
	Counts   []int
}

// Events is a one-message broker double. Hold the message on dependency
// failure, lose the first successful ACK and redeliver after a restart.
func (r Runner) Events(ctx context.Context, t Target, p EventRecipe, s EventStand) Result {
	return r.run(ctx, t, "event_delivery", "one effect after recovery", func(ctx context.Context, j *job) {
		if s == nil {
			j.fail("not_observed", "unsupported")
			return
		}
		if p.Producer == p.Consumer || !identifier.MatchString(p.Action) || p.Consumer != t.Unit ||
			t.Units[p.Producer].Digest == "" {
			j.fail("invalid", "binding_mismatch")
			return
		}
		defer j.cleanup()
		actual, env, err := s.Start(ctx, r.Engine, j.labels)
		if err != nil {
			return
		}
		if !sameBinding(actual, t.Binding) || !sandbox.ValidDigest(env.ImageDigest) || env.Toolchain == "" ||
			env.BuildLocation == "" || env.Isolation != j.record.Environment.Isolation || env.Execution != j.record.Environment.Execution || env.IsolationDegraded {
			j.fail("invalid", "binding_mismatch")
			return
		}
		j.record.Environment = env
		trace := &EventTrace{Consumer: p.Consumer}
		j.details = trace
		read := func(step string) (int, bool) {
			x, err := s.Read(ctx, p.Action)
			if err != nil {
				return 0, false
			}
			if x.Action != p.Action || x.Consumer != p.Consumer || x.Count < 0 || x.Count > 0 && x.EventID != trace.Event.ID {
				j.fail("invalid", "binding_mismatch")
				return 0, false
			}
			trace.Steps = append(trace.Steps, step)
			trace.Counts = append(trace.Counts, x.Count)
			j.record.Actual.Count = x.Count
			return x.Count, true
		}
		if n, ok := read("initial"); !ok {
			return
		} else if n != 0 {
			j.fail("invalid", "fixture_error")
			return
		}
		event, err := s.Publish(ctx, p.Action)
		if err != nil {
			return
		}
		if !identifier.MatchString(event.ID) || event.Action != p.Action || event.Producer != p.Producer {
			j.fail("invalid", "binding_mismatch")
			return
		}
		trace.Event = event
		trace.Steps = append(trace.Steps, "published")
		d, err := s.Deliver(ctx, event, true)
		if err != nil {
			return
		}
		if d != DependencyFailed {
			j.fail("invalid", "fixture_error")
			return
		}
		n, ok := read("dependency_failed")
		if !ok {
			return
		}
		if n != 0 {
			j.compare(false)
			return
		}
		d, err = s.Deliver(ctx, event, false)
		if err != nil || d != Acknowledged {
			return
		}
		beforeRestart, ok := read("ack_timeout")
		if !ok {
			return
		}
		if s.RestartConsumer(ctx) != nil {
			return
		}
		trace.Steps = append(trace.Steps, "restarted")
		d, err = s.Deliver(ctx, event, false)
		if err != nil || d != Acknowledged {
			return
		}
		if n, ok = read("redelivered"); ok {
			j.compare(n == 1 && beforeRestart <= 1)
		}
	})
}
