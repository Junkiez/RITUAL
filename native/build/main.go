// Command build makes a ritual that can make native programs by itself, without LLVM or a C
// compiler being there:
//
//	go run ./native/build                    # makes ritual, or ritual.exe
//	go run ./native/build test ./native      # or anything else that go can do
//
// It takes LLVM 22 with its linker lld, both as static libraries, and a C and C++ compiler.
// See docs/native.md.
package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

const llvmVersion = "22"

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"build", "-trimpath", "-ldflags=-s -w", "-o", "ritual" + map[bool]string{true: ".exe"}[runtime.GOOS == "windows"], "."}
	}
	if err := build(args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func build(args []string) error {
	if _, err := os.Stat("native/runtime/runtime.c"); err != nil {
		return errors.New("run this in the folder of ritual")
	}
	fmt.Fprintln(os.Stderr, "compiling the runtime")
	if err := makeKit("native/kit/kit.zip"); err != nil {
		return err
	}
	if slices.Equal(args, []string{"kit"}) { // nothing else, for whoever works on it
		return nil
	}
	env, err := llvm()
	if err != nil {
		return err
	}
	tags := "llvm22,byollvm,lld"
	if runtime.GOOS != "windows" {
		// The library for the graphics card cannot be in the same program as C there. So LLVM
		// gets one of its own, which is inside of ritual.
		fmt.Fprintln(os.Stderr, "building the part with LLVM")
		if err := run(env, "go", "build", "-trimpath", "-ldflags=-s -w", "-tags", tags, "-o", "native/kit/helper", "./native/helper"); err != nil {
			return err
		}
		if err := pack("native/kit/helper"); err != nil {
			return err
		}
		tags, env = "packed", []string{"CGO_ENABLED=0"}
	}
	fmt.Fprintln(os.Stderr, "go", strings.Join(args, " "))
	return run(env, "go", append([]string{args[0], "-tags", tags}, args[1:]...)...)
}

func pack(file string) error {
	in, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if _, err := z.Write(in); err != nil {
		return err
	}
	return errors.Join(z.Close(), os.WriteFile(file+".gz", b.Bytes(), 0o644), os.Remove(file))
}

func run(env []string, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr, cmd.Env = os.Stdout, os.Stderr, append(os.Environ(), env...)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

// ask runs a program and returns what it says.
func ask(name string, args ...string) (string, error) {
	var bad bytes.Buffer
	cmd := exec.Command(name, args...)
	cmd.Stderr = &bad
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, bad.String())
	}
	return strings.TrimSpace(string(out)), nil
}

// llvm returns the environment that lets Go compile and link with LLVM.
func llvm() ([]string, error) {
	config, tried := "", ""
	for _, name := range []string{os.Getenv("LLVM_CONFIG"), "llvm-config-" + llvmVersion, "llvm-config", "/opt/homebrew/opt/llvm@" + llvmVersion + "/bin/llvm-config", "/usr/local/opt/llvm@" + llvmVersion + "/bin/llvm-config"} {
		if name == "" {
			continue
		}
		v, err := ask(name, "--version")
		if err == nil && strings.HasPrefix(v, llvmVersion+".") {
			config = name
			break
		}
		if err == nil {
			tried += "\n" + name + " is of LLVM " + v
		} else {
			tried += "\n" + err.Error()
		}
	}
	if config == "" {
		return nil, errors.New("there is no llvm-config of LLVM " + llvmVersion + "; put it into the PATH, or its path into LLVM_CONFIG" + tried)
	}
	include, err1 := ask(config, "--includedir")
	dir, err2 := ask(config, "--libdir")
	libs, err3 := ask(config, "--link-static", "--libs")
	more, err4 := ask(config, "--link-static", "--system-libs")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return nil, err
	}
	compile := "-I" + filepath.ToSlash(include) + " -D_GNU_SOURCE -D__STDC_CONSTANT_MACROS -D__STDC_FORMAT_MACROS -D__STDC_LIMIT_MACROS"
	link := "-L" + filepath.ToSlash(dir)
	if lld := os.Getenv("LLD_DIR"); lld != "" { // if it is not where LLVM is
		compile = "-I" + lld + "/include " + compile
		link = "-L" + lld + "/lib " + link
	}
	system := strings.Fields(more)
	switch runtime.GOOS {
	case "windows":
		link = "-static " + link + " -llldMinGW -llldCOFF -llldCommon"
		for i, l := range system {
			system[i] = strings.TrimSuffix(l, ".dll")
		}
		system = slices.DeleteFunc(system, func(l string) bool { return l == "-lxml2" }) // see native/lld/link.cpp
	case "darwin":
		link += " -llldMachO -llldCommon"
		for i, l := range system { // what Apple does not have must be inside
			for _, at := range []string{"/opt/homebrew/opt/zstd/lib/", "/usr/local/opt/zstd/lib/"} {
				if _, err := os.Stat(at + "libzstd.a"); err == nil && l == "-lzstd" {
					system[i] = at + "libzstd.a"
				}
			}
		}
	default:
		link = "-static-libstdc++ -static-libgcc -Wl,--as-needed " + link + " -llldELF -llldCommon"
		for i, l := range system {
			if l == "-lz" || l == "-lzstd" {
				system[i] = "-l:lib" + l[2:] + ".a"
			}
		}
	}
	return []string{"CGO_ENABLED=1", "CGO_CPPFLAGS=" + compile, "CGO_CXXFLAGS=-O2 -std=c++17 -fno-exceptions", "CGO_LDFLAGS=" + link + " " + libs + " " + strings.Join(system, " ")}, nil
}
