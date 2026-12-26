// Package providers separates model input from kernel-owned state.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/schemas/v1"
)

type Provider interface {
	Probe(context.Context, config.Profile) (Capabilities, error)
	Run(context.Context, Invocation) (Completion, error)
}
type Capabilities struct {
	Text, Structured, Local bool
	ModelIsolation          string
}
type Invocation struct {
	Job          string          `json:"job_id"`
	Purpose      string          `json:"purpose"`
	Role         string          `json:"role_id"`
	Profile      string          `json:"profile_id"`
	Instructions string          `json:"instructions"`
	Data         json.RawMessage `json:"data"`
}
type Completion struct {
	Result        json.RawMessage
	Model         string
	Tokens        *int
	EstimatedCost *float64
}

var (
	ErrIncompatible = errors.New("incompatible")
	ErrInvalid      = errors.New("invalid_output")
	ErrAuth         = errors.New("auth")
	ErrUnsupported  = errors.New("unsupported")
)

// Fake has no process, repository, network or session handle. Each role
// consumes its own sequence, independent of other roles' completion order.
type Fake struct {
	mu          sync.Mutex
	answers     map[string][]json.RawMessage
	invocations []Invocation
}

func NewFake(raw []byte) (*Fake, error) {
	f := &Fake{}
	if err := schemas.Decode(raw, &f.answers); err != nil || len(f.answers) == 0 {
		return nil, errors.New("invalid demo recordings")
	}
	return f, nil
}
func (*Fake) Probe(_ context.Context, p config.Profile) (Capabilities, error) {
	return Capabilities{Text: slices.Contains(p.Capabilities, "text"), Structured: slices.Contains(p.Capabilities, "structured"), Local: true}, nil
}
func (f *Fake) Run(ctx context.Context, req Invocation) (Completion, error) {
	if err := ctx.Err(); err != nil {
		return Completion{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	req.Data = slices.Clone(req.Data)
	f.invocations = append(f.invocations, req)
	key := req.Role
	seq, ok := f.answers[key]
	if !ok {
		key = req.Purpose
		seq = f.answers[key]
	}
	if len(seq) == 0 {
		return Completion{}, errors.New("unavailable")
	}
	f.answers[key] = seq[1:]
	return Completion{Result: seq[0]}, nil
}
func (f *Fake) Invocations() []Invocation {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.invocations)
}
