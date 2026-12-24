//go:build !windows && cgo

// Package gpu is for the graphics card; see gpu.go. What it needs cannot be built
// together with cgo on this system.
package gpu

import (
	"context"
	"errors"
)

type Card struct{}

var Default = &Card{}

func (c *Card) Open() error {
	return errors.New("no graphics card: this program has to be built with CGO_ENABLED=0 for that")
}

func (c *Card) Name() string { return "" }

func (c *Card) Multiply(ctx context.Context, a, b, result []byte, rows, k, cols int) bool {
	return false
}
