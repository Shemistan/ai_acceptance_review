// Package source captures local task documents without interpreting instructions.
package source

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/Shemistan/taskcheck/internal/config"
	"github.com/Shemistan/taskcheck/internal/policy"
)

type Document struct {
	Channel   string `json:"channel,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Origin    string `json:"origin,omitempty"`
	Version   string `json:"version,omitempty"`
	ID        string `json:"id"`
	Digest    string `json:"digest"`
	Purpose   string `json:"purpose"`
	Authority string `json:"authority"`
	Text      string `json:"-"`
}

var ErrInvalid = errors.New("invalid task")

type Reader struct {
	Exclude []string
	Stdin   io.Reader
	used    bool
}

func (r *Reader) Load(ctx context.Context, id, ref, purpose string) (Document, error) {
	var data []byte
	var err error
	if ctx.Err() != nil {
		return Document{}, ctx.Err()
	}
	if ref == "-" {
		if r.used || r.Stdin == nil {
			return Document{}, errors.New("stdin: already read or unavailable")
		}
		r.used = true
		type result struct {
			data []byte
			err  error
		}
		done := make(chan result, 1)
		go func() {
			data, err := io.ReadAll(io.LimitReader(r.Stdin, config.MaxBytes+1))
			done <- result{data, err}
		}()
		select {
		case res := <-done:
			data, err = res.data, res.err
		case <-ctx.Done():
			return Document{}, ctx.Err()
		}
	} else {
		if policy.Excluded(ref, r.Exclude) {
			return Document{}, fmt.Errorf("%w: excluded path", ErrInvalid)
		}
		for range 2 {
			data, err = config.ReadFile(ctx, ref)
			if err != nil {
				break
			}
			again, e := config.ReadFile(ctx, ref)
			if e != nil {
				return Document{}, e
			}
			if bytes.Equal(data, again) {
				break
			}
			err = errors.New("source_changed")
		}
	}
	if err != nil {
		return Document{}, err
	}
	if len(data) > config.MaxBytes || !utf8.Valid(data) || strings.TrimSpace(string(data)) == "" || strings.IndexByte(string(data), 0) >= 0 {
		return Document{}, fmt.Errorf("%w: expected non-empty UTF-8 text up to 1 MiB", ErrInvalid)
	}
	return Document{ID: id, Digest: fmt.Sprintf("%x", sha256.Sum256(data)), Purpose: purpose, Authority: "unknown", Text: string(data)}, nil
}

func Hash(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }
