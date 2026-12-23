package m4

import (
	"context"
	"slices"
	"time"

	"github.com/Shemistan/taskcheck/internal/evidence"
	"github.com/Shemistan/taskcheck/internal/gobuild"
	"github.com/Shemistan/taskcheck/internal/sandbox"
)

// Performance measures end-to-end CLI latency (container start through exit),
// including the same launch overhead on both sides. The limit is absolute.
type Performance struct {
	Baseline        evidence.Binding
	Base, Candidate gobuild.Binary
	Args            []string
	Warmup, Repeats int
	MaxLatency      time.Duration // zero means no agreed threshold
}

type Timings struct {
	Samples          []time.Duration
	Min, Max, Spread time.Duration
}

type Measurements struct {
	Baseline        evidence.Binding
	BaseImage, Load string
	Warmup, Repeats int
	Threshold       time.Duration
	Base, Candidate Timings
}

func (r Runner) Measure(ctx context.Context, t Target, p Performance) Result {
	return r.run(ctx, t, "cli_latency", "maximum latency within limit", func(ctx context.Context, j *job) {
		b := p.Baseline
		if !b.Valid() || b.Sample != "base" || t.Sample != "candidate" || b.RunID != t.RunID ||
			b.Service != t.Service || b.Subject != t.Subject || b.SnapshotID == t.SnapshotID || b.Units[t.Unit].Revision != b.Revision ||
			len(b.Units) != 1 || len(t.Units) != 1 || !validBinary(p.Base, b.Units[t.Unit]) ||
			!validBinary(p.Candidate, t.Units[t.Unit]) || p.Base.Toolchain != p.Candidate.Toolchain {
			j.fail("invalid", "binding_mismatch")
			return
		}
		if p.Warmup < 0 || p.Warmup > 32 || p.Repeats < 2 || p.Repeats > 128 || p.MaxLatency < 0 {
			j.fail("invalid", "contract_drift")
			return
		}
		defer j.cleanup()
		m := Measurements{Baseline: b.Clone(), Load: t.Fixture, Warmup: p.Warmup, Repeats: p.Repeats, Threshold: p.MaxLatency}
		j.record.Kind = "measurement"
		e := &j.record.Environment
		e.BuildLocation, e.Toolchain = "host", p.Base.Toolchain
		for i, bin := range []gobuild.Binary{p.Base, p.Candidate} {
			id, err := j.Engine.BuildImageFromScratch(ctx, bin.Data, j.labels)
			if err != nil || !sandbox.ValidDigest(id) {
				return
			}
			if i == 0 {
				m.BaseImage = id
			} else {
				e.ImageDigest = id
			}
		}
		args := slices.Clone(p.Args)
		images := [2]string{m.BaseImage, e.ImageDigest}
		series := [2]*Timings{&m.Base, &m.Candidate}
		// Alternate first position to avoid systematically favoring one sample.
		for n := range p.Warmup + p.Repeats {
			for k := range 2 {
				i := (n + k) % 2
				start := r.now()
				c, err := r.Engine.Run(ctx, j.spec(images[i], args...))
				if err != nil {
					return
				}
				exit, err := c.Wait(ctx)
				elapsed := r.now().Sub(start)
				if err != nil || exit != 0 || elapsed <= 0 {
					return
				}
				if n >= p.Warmup {
					series[i].Samples = append(series[i].Samples, elapsed)
				}
			}
		}
		for _, s := range series {
			s.Min, s.Max = slices.Min(s.Samples), slices.Max(s.Samples)
			s.Spread = s.Max - s.Min
		}
		j.details = m
		j.record.Actual.Count = p.Repeats
		if m.Threshold == 0 {
			j.fail("not_observed", "threshold_missing")
			return
		}
		j.compare(m.Candidate.Max <= m.Threshold)
	})
}
