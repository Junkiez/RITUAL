//go:build !windows && cgo

// Package gpu is for the graphics card; see gpu.go. What it needs cannot be built
// together with cgo on this system.
package gpu

import (
	"context"
	"errors"

	"ritual/host"
)

type Card struct{}

var Default = &Card{}

func (c *Card) Open() error {
	return errors.New("no graphics card: this program has to be built with CGO_ENABLED=0 for that")
}

func (c *Card) Name() string { return "" }

func (c *Card) Chant(ctx context.Context, job *host.Chant) bool { return false }

func (c *Card) Settle(jobs []*host.Chant) (int, error) { return 0, errors.New("no graphics card") }

func (c *Card) Read(held any, to []byte) error { return errors.New("no graphics card") }

func (c *Card) Copy(held any, size int) (any, error) { return nil, errors.New("no graphics card") }

func (c *Card) Free(held any) {}

func (c *Card) Multiply(ctx context.Context, a, b, result []byte, rows, k, cols int) bool {
	return false
}

func (c *Card) Work(ctx context.Context, job *host.Work) bool { return false }

func LastError() error { return nil }
