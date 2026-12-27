//go:build windows || !cgo

package gpu

import "unsafe"

// dropLines makes the processor forget what it has cached of some memory, so that it reads what
// is really there.
//
//go:noescape
func dropLines(from unsafe.Pointer, size uintptr)
