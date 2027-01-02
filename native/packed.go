//go:build packed

// Package native makes programs for the processor itself out of wasm, with LLVM.
//
// Here that is done by another program, native/helper, which is inside of this one:
// the library for the graphics card does not work together with C on Linux and macOS,
// and LLVM does not work without.
package native

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

//go:embed kit/helper.gz
var packed []byte

// Build turns a compiled program into one that this system can start.
func Build(wasm []byte, out string, opts Options) error {
	_, err := ask(order{Wasm: wasm, Out: out, Options: opts, Eager: opts.eager, Count: opts.count})
	return err
}

// Header gives ritual.h, which declares what a program summons for C.
func Header(wasm []byte) (string, error) { return ask(order{Wasm: wasm}) }

func ask(o order) (string, error) {
	helper, err := unpacked()
	if err != nil {
		return "", fmt.Errorf("the part of ritual for native programs could not be unpacked: %w", err)
	}
	in, err := json.Marshal(o)
	if err != nil {
		return "", err
	}
	cmd := exec.Command(helper)
	var said, bad bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), &said, &bad
	if err := cmd.Run(); err != nil {
		if bad.Len() > 0 {
			return "", errors.New(strings.TrimSpace(bad.String()))
		}
		return "", err
	}
	return said.String(), nil
}

// unpacked returns where the helper is. It stays in the folder that the system has for such
// things, so that only the first time takes longer.
var unpacked = sync.OnceValues(func() (string, error) {
	folder, err := os.UserCacheDir()
	if err != nil {
		folder = os.TempDir()
	}
	folder = filepath.Join(folder, "ritual")
	sum := sha256.Sum256(packed)
	path := filepath.Join(folder, fmt.Sprintf("native-%x", sum[:8]))
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path, nil
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return "", err
	}
	z, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(folder, "new-") // several may do this at once
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, z)
	if err := errors.Join(err, f.Chmod(0o700), f.Close()); err != nil {
		return "", err
	}
	return path, os.Rename(f.Name(), path)
})
