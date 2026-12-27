//go:build (windows || !cgo) && !amd64

package gpu

import "unsafe"

func dropLines(unsafe.Pointer, uintptr) {}
