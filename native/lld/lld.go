//go:build lld

// Package lld is the linker of LLVM, as a library.
package lld

/*
#include <stdlib.h>
int ritual_link(int count, char **args, char **said);
*/
import "C"

import (
	"errors"
	"strings"
	"sync"
	"unsafe"
)

var one sync.Mutex // it has global variables

// Link runs it. The first argument says which one: "ld.lld" for Windows and Linux, and
// "ld64.lld" for macOS.
func Link(args []string) error {
	one.Lock()
	defer one.Unlock()
	all := make([]*C.char, len(args))
	for i, a := range args {
		all[i] = C.CString(a)
		defer C.free(unsafe.Pointer(all[i]))
	}
	var said *C.char
	code := C.ritual_link(C.int(len(all)), &all[0], &said)
	defer C.free(unsafe.Pointer(said))
	if code != 0 {
		return errors.New("the linker failed: " + strings.TrimSpace(C.GoString(said)))
	}
	return nil
}
