//go:build !llvm22

// Package native makes programs for the processor itself out of wasm, with LLVM.
// This is what is left of it without LLVM.
package native

import "errors"

// Options says how to build.
type Options struct {
	CPU  string
	GPU  string
	IR   *string
	With []string
}

// Header explains why it cannot.
func Header(wasm []byte) (string, error) { return "", Build(nil, "", Options{}) }

// Build explains why it cannot.
func Build(wasm []byte, out string, opts Options) error {
	return errors.New("this ritual was built without LLVM, which native programs need; see \"Native programs\" in the README")
}
