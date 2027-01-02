package main

import (
	"archive/zip"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"ritual/native/kit"
)

// compiler is the one for C.
func compiler() string {
	if cc := os.Getenv("CC"); cc != "" {
		return cc
	}
	for _, cc := range []string{"gcc", "clang", "cc"} {
		if _, err := exec.LookPath(cc); err == nil && !(cc == "gcc" && runtime.GOOS == "darwin") {
			return cc
		}
	}
	return "cc"
}

// What LLVM may call by itself, apart from what the runtime does.
var called = strings.Fields(`memcpy memmove memset bzero floor ceil trunc rint nearbyint round roundeven sqrt fmod fma fmin fmax copysign
	floorf ceilf truncf rintf nearbyintf roundf roundevenf sqrtf fmodf fmaf fminf fmaxf copysignf sin cos exp log pow sinf cosf expf logf powf`)

// makeKit compiles the runtime in every combination, and adds what the system needs to start
// a program; see package kit.
func makeKit(out string) error {
	cc := compiler()
	dir, err := os.MkdirTemp("", "kit")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	var objects []string
	errs := make([]error, len(kit.All()))
	var all sync.WaitGroup
	free := make(chan bool, max(1, runtime.NumCPU()/2))
	for i, u := range kit.All() {
		o := filepath.Join(dir, u.Name())
		objects = append(objects, o)
		all.Add(1)
		go func() {
			defer all.Done()
			free <- true
			defer func() { <-free }()
			args := append([]string{"-O2", "-fPIC", "-ffunction-sections", "-fdata-sections", "-c", "native/runtime/runtime.c", "-o", o}, u.Flags()...)
			if runtime.GOOS == "darwin" {
				args = append(args, "-mmacosx-version-min="+oldestMac)
			}
			if runtime.GOOS == "linux" { // it is the C library that checks these, and only some have it
				args = append(args, "-U_FORTIFY_SOURCE", "-fno-stack-protector")
			}
			_, errs[i] = ask(cc, args...)
		}()
	}
	all.Wait()
	if err := errors.Join(errs...); err != nil {
		return err
	}

	k := &collected{dir: dir, cc: cc, files: objects}
	switch runtime.GOOS {
	case "windows":
		err = k.windows()
	case "linux":
		err = k.linux(objects)
	case "darwin":
		err = k.mac(objects)
	default:
		err = errors.New("native programs are for Windows, Linux and macOS")
	}
	if err != nil {
		return err
	}
	return k.write(out)
}

type collected struct {
	dir, cc string
	files   []string
	args    []string
}

// add finds a file of the C compiler, and returns what it is called for the linker.
func (k *collected) add(name string) (string, error) {
	path := name
	if !filepath.IsAbs(name) {
		var err error
		if path, err = ask(k.cc, "-print-file-name="+name); err != nil {
			return "", err
		}
	}
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("%s does not have %s", k.cc, name)
	}
	k.files = append(k.files, path)
	return "$dir/" + filepath.Base(path), nil
}

func (k *collected) addAll(names ...string) error {
	for _, n := range names {
		if n == "$objects" {
			k.args = append(k.args, n)
			continue
		}
		arg, err := k.add(n)
		if err != nil {
			return err
		}
		k.args = append(k.args, arg)
	}
	return nil
}

// builtins is the library for what processors cannot do by themselves.
func (k *collected) builtins() (string, error) {
	path, err := ask(k.cc, "-print-libgcc-file-name")
	if _, bad := os.Stat(path); err != nil || bad != nil {
		path, err = ask(k.cc, "-print-libgcc-file-name", "-rtlib=compiler-rt")
	}
	return filepath.Clean(path), err
}

func (k *collected) windows() error {
	lib, err := k.builtins()
	if err != nil {
		return err
	}
	machine := map[string]string{"amd64": "i386pep", "arm64": "arm64pe"}[runtime.GOARCH]
	k.args = []string{"ld.lld", "-m", machine, "-Bstatic", "--stack", "67108864", "-s", "--gc-sections", "-o", "$out"}
	return k.addAll("crt2.o", "crtbegin.o", "$objects", "libmingw32.a", lib, "libmoldname.a", "libmingwex.a", "libucrt.a",
		"libkernel32.a", "libuser32.a", "libshell32.a", "libadvapi32.a", "crtend.o")
}

// On Linux, programs use the C library of the system. Here are only its names, so that a
// program can be linked to it.
func (k *collected) linux(objects []string) error {
	lib, err := k.builtins()
	if err != nil {
		return err
	}
	loader := map[string]string{"amd64": "/lib64/ld-linux-x86-64.so.2", "arm64": "/lib/ld-linux-aarch64.so.1"}[runtime.GOARCH]
	machine := map[string]string{"amd64": "elf_x86_64", "arm64": "aarch64linux"}[runtime.GOARCH]
	k.args = []string{"ld.lld", "-m", machine, "-pie", "-dynamic-linker", loader, "-z", "relro", "-z", "now", "-s", "--gc-sections", "--eh-frame-hdr", "--as-needed", "-o", "$out"}
	if err := k.addAll("Scrt1.o", "crti.o", "crtbeginS.o", "$objects", "libc_nonshared.a", lib, "crtendS.o", "crtn.o"); err != nil {
		return err
	}
	wanted, err := k.undefined(append(objects, k.files[len(objects):]...))
	if err != nil {
		return err
	}
	for _, name := range []string{"libm.so.6", "libc.so.6"} {
		if err := k.stub(name, wanted); err != nil {
			return err
		}
	}
	return nil
}

// undefined returns what files need from outside.
func (k *collected) undefined(files []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, name := range called {
		out[name] = true
	}
	said, err := ask(cmp.Or(os.Getenv("NM"), "nm"), append([]string{"-u"}, files...)...)
	for _, line := range strings.Split(said, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && !strings.HasSuffix(line, ":") {
			out[f[len(f)-1]] = true
		}
	}
	return out, err
}

// stub makes a library that has the names, versions and sizes of another one, and no code.
func (k *collected) stub(name string, wanted map[string]bool) error {
	path, err := ask(k.cc, "-print-file-name="+name)
	if err != nil {
		return err
	}
	said, err := ask("nm", "-D", "-S", "--defined-only", "--with-symbol-versions", path)
	if err != nil {
		return err
	}
	code, versions := "", map[string]string{}
	for _, line := range strings.Split(said, "\n") { // address, maybe a size, kind, name@@version
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		symbol, version, ok := strings.Cut(f[len(f)-1], "@@")
		if !ok || !wanted[symbol] {
			continue
		}
		versions[version] += " " + symbol + ";"
		if kind := f[len(f)-2]; len(f) == 4 && strings.Contains("BDRVbdrv", kind) {
			code += fmt.Sprintf(".data\n.balign 16\n.globl %s\n.type %[1]s, %%object\n.size %[1]s, 0x%s\n%[1]s: .skip 0x%[2]s\n", symbol, f[1])
		} else {
			code += fmt.Sprintf(".text\n.globl %s\n.type %[1]s, %%function\n%[1]s: .skip 4\n", symbol)
		}
	}
	script := ""
	for _, v := range slices.Sorted(maps.Keys(versions)) {
		script += v + " {" + versions[v] + " };\n"
	}
	s, map_, out := filepath.Join(k.dir, name+".s"), filepath.Join(k.dir, name+".map"), filepath.Join(k.dir, name)
	code += ".section .note.GNU-stack,\"\",%progbits\n"
	if err := errors.Join(os.WriteFile(s, []byte(code), 0o644), os.WriteFile(map_, []byte(script), 0o644)); err != nil {
		return err
	}
	if _, err := ask(k.cc, "-shared", "-nostdlib", "-Wl,-soname,"+name, "-Wl,--version-script,"+map_, "-o", out, s); err != nil {
		return err
	}
	k.files = append(k.files, out)
	k.args = append(k.args, "$dir/"+name)
	return nil
}

const oldestMac = "11.0"

// On macOS, everything is in one library of the system, and a text with its names is enough.
func (k *collected) mac(objects []string) error {
	arch := map[string]string{"amd64": "x86_64", "arm64": "arm64"}[runtime.GOARCH]
	wanted, err := k.undefined(objects)
	if err != nil {
		return err
	}
	names := []string{"dyld_stub_binder"}
	for name := range wanted {
		if !strings.HasPrefix(name, "_") {
			name = "_" + name
		}
		if !strings.HasPrefix(name, "_ritual_") && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for i, n := range names {
		names[i] = "'" + n + "'"
	}
	target := arch + "-macos"
	text := "--- !tapi-tbd\ntbd-version: 4\ntargets: [ " + target + " ]\ninstall-name: '/usr/lib/libSystem.B.dylib'\nexports:\n  - targets: [ " + target +
		" ]\n    symbols: [ " + strings.Join(names, ", ") + " ]\n...\n"
	file := filepath.Join(k.dir, "libSystem.tbd")
	k.files = append(k.files, file)
	k.args = []string{"ld64.lld", "-arch", arch, "-platform_version", "macos", oldestMac, oldestMac, "-dead_strip", "-S", "-x", "-stack_size", "0x4000000",
		"-o", "$out", "$objects", "$dir/libSystem.tbd"}
	return os.WriteFile(file, []byte(text), 0o644)
}

func (k *collected) write(out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	args, _ := json.Marshal(k.args)
	w, err := z.Create(kit.Args)
	if err == nil {
		_, err = w.Write(args)
	}
	for _, path := range k.files {
		if err != nil {
			break
		}
		var in *os.File
		if in, err = os.Open(path); err != nil {
			break
		}
		if w, err = z.Create(filepath.Base(path)); err == nil {
			_, err = io.Copy(w, in)
		}
		in.Close()
	}
	return errors.Join(err, z.Close())
}
