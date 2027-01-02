//go:build llvm22

// Command helper is the part of ritual that has LLVM, on Linux and macOS; see native/packed.go.
package main

import (
	"fmt"
	"os"

	"ritual/native"
)

func main() {
	if err := native.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
