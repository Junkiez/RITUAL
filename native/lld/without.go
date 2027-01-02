//go:build !lld

// Package lld is the linker of LLVM, as a library. This is what is left of it without that.
package lld

import "errors"

// Link explains why it cannot.
func Link(args []string) error { return errors.New("this ritual was built without a linker") }
