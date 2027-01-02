// Command ritual compiles a small JS-like language to WebAssembly.
package main

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"image"
	"image/png"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"ritual/compiler"
	"ritual/gpu"
	"ritual/host"
	"ritual/lsp"
	"ritual/native"
	"ritual/realm"
)

const usage = `usage:
  ritual build <file.rit> [-o out.wasm] [-gpu off|auto|on]
                                          compile to out.wasm, out.js and out.d.ts
  ritual build <file.rit> -native [-o program] [-gpu off|auto|on] [-cpu name] [-with file.c] [-header out.h]
                                          make a program that this system can start by itself, as does
                                          -o candle.exe, or -o candle on Linux and macOS; what it summons can be
                                          in C files, and -header writes what they have to look like
  ritual run <file.rit> [-cores n] [-gpu off|auto|on] [-files folder] [-readonly] [-picture out.png]
                                          run it here, without a browser; it sees no files but those in the folder,
                                          and the last picture that it shows goes to out.png
  ritual realm <realm.json>               run isolated services; see examples/realm
  ritual serve [dir] [-addr host:port]    serve a directory (default: web, localhost:8080)
  ritual lsp                              talk to an editor, which starts this itself

-gpu says whether the graphics card may multiply big matrices and do chants with @gpu:
off (default), auto (where it is faster) or on (always, and it is an error if there is none)`

func main() {
	if len(os.Args) < 2 {
		exit(usage)
	}
	switch os.Args[1] {
	case "build":
		in, flags := parseArgs(os.Args[2:], "-o", "-gpu", "-native", "-cpu", "-with", "-header")
		out, mode := flags["-o"], gpuMode(flags)
		if in == "" {
			exit(usage)
		}
		ext := filepath.Ext(out)
		if flags["-native"]+flags["-cpu"]+flags["-with"]+flags["-header"] != "" || out != "" && (ext == "" || ext == ".exe") {
			buildNative(in, out, flags, mode)
			return
		}
		if out == "" {
			out = strings.TrimSuffix(in, filepath.Ext(in)) + ".wasm"
		}
		build(in, out, mode)
	case "run":
		file, flags := parseArgs(os.Args[2:], "-cores", "-gpu", "-files", "-readonly", "-picture")
		cores, err := strconv.Atoi(cmp.Or(flags["-cores"], "1"))
		folder, readOnly := flags["-files"], flags["-readonly"] != ""
		picture := flags["-picture"]
		if file == "" || err != nil || cores < 1 || readOnly && folder == "" || picture != "" && !strings.HasSuffix(picture, ".png") {
			exit(usage)
		}
		run(file, cores, gpuMode(flags), folder, readOnly, picture)
	case "realm":
		if len(os.Args) != 3 {
			exit(usage)
		}
		runRealm(os.Args[2])
	case "serve":
		dir, flags := parseArgs(os.Args[2:], "-addr")
		addr := flags["-addr"]
		if dir == "" {
			dir = "web"
		}
		if addr == "" {
			addr = "localhost:8080"
		}
		serve(dir, addr)
	case "lsp": // some editors add options such as --stdio
		if err := lsp.Serve(os.Stdin, os.Stdout); err != nil {
			exit(err.Error())
		}
	default:
		exit(usage)
	}
}

// parseArgs accepts one positional argument and the given flags, in any order.
// Each has a value, except for -readonly and -native.
func parseArgs(args []string, allowed ...string) (pos string, flags map[string]string) {
	flags = map[string]string{}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case slices.Contains(allowed, a) && (a == "-readonly" || a == "-native"):
			flags[a] = "yes"
		case slices.Contains(allowed, a) && i+1 < len(args):
			i++
			if a == "-with" && flags[a] != "" { // there can be several
				flags[a] += "\n"
			}
			flags[a] += args[i]
		case pos == "" && !strings.HasPrefix(a, "-"):
			pos = a
		default:
			exit(usage)
		}
	}
	return pos, flags
}

func gpuMode(flags map[string]string) string {
	mode := cmp.Or(flags["-gpu"], "off")
	if mode != "off" && mode != "auto" && mode != "on" {
		exit(usage)
	}
	return mode
}

func run(file string, cores int, mode, folder string, readOnly bool, picture string) {
	wasm, warnings, err := compiler.CompileFile(file)
	if err != nil {
		exit(err.Error())
	}
	warn(warnings)
	opts := host.Options{Cores: cores, AlwaysAccelerate: mode == "on", Warn: func(message string) { fmt.Fprintln(os.Stderr, "warning:", message) }}
	if mode != "off" {
		opts.Accelerator = gpu.Default
	}
	if mode == "on" {
		if err := gpu.Default.Open(); err != nil {
			exit(err.Error())
		}
	}
	if folder != "" { // the same virtual files as in a realm
		files, err := realm.Dir(folder)
		if err != nil {
			exit(err.Error())
		}
		if readOnly {
			files = realm.ReadOnly(files)
		}
		opts.Funcs = realm.FileRituals(files)
	}
	var last *image.RGBA
	opts.Behold = func(p *image.RGBA) { last = p }
	program, err := host.Load(context.Background(), wasm, opts)
	if err != nil {
		if folder == "" && strings.Contains(err.Error(), "was not given") {
			err = fmt.Errorf("%w\nread, write, erase and list come with: -files folder", err)
		}
		exit(err.Error())
	}
	program.Close()
	if last != nil && picture == "" {
		fmt.Fprintln(os.Stderr, "warning: this shows a picture; to keep the last one, use -picture out.png")
	} else if last != nil {
		var b bytes.Buffer
		if err := png.Encode(&b, last); err != nil {
			exit(err.Error())
		}
		write(picture, b.Bytes())
	}
}

func runRealm(file string) {
	r, addr, handler, err := realm.Open(context.Background(), file)
	if err != nil {
		exit(err.Error())
	}
	defer r.Close()
	fmt.Printf("the realm of %s is open on http://%s\n", file, addr)
	server := &http.Server{Addr: addr, Handler: handler, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Fatal(server.ListenAndServe())
}

func warn(warnings []string) {
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning: "+w)
	}
}

func build(in, out, mode string) {
	base, ok := strings.CutSuffix(out, ".wasm")
	if !ok {
		exit("the output file must end in .wasm, or in .exe for a native program on Windows, or in nothing for one elsewhere")
	}
	res, err := compiler.BuildFile(in, filepath.Base(out))
	if err != nil {
		exit(err.Error())
	}
	res = res.WithGPU(mode)
	warn(res.Warnings)
	// Check both before writing anything, so that a refusal changes nothing.
	keepHandwritten(base + ".js")
	keepHandwritten(base + ".d.ts")
	write(out, res.Wasm)
	write(base+".js", res.JS)
	write(base+".d.ts", res.Types)
}

// buildNative makes a program for the processor itself; see package native.
func buildNative(in, out string, flags map[string]string, mode string) {
	wasm, warnings, err := compiler.CompileFile(in)
	if err != nil {
		exit(err.Error())
	}
	warn(warnings)
	if file := flags["-header"]; file != "" {
		header, err := native.Header(wasm)
		if err != nil {
			exit(err.Error())
		}
		if old, err := os.ReadFile(file); err == nil && !strings.HasPrefix(string(old), header[:strings.IndexByte(header, '\n')]) {
			exit(file + " exists and is not such a header; choose another name")
		}
		write(file, []byte(header))
		return
	}
	if out == "" {
		out = strings.TrimSuffix(in, filepath.Ext(in))
	}
	if runtime.GOOS == "windows" && filepath.Ext(out) != ".exe" {
		out += ".exe"
	}
	opts := native.Options{CPU: flags["-cpu"], GPU: mode}
	if with := flags["-with"]; with != "" {
		opts.With = strings.Split(with, "\n")
	}
	if err := native.Build(wasm, out, opts); err != nil {
		exit(err.Error())
	}
	info, err := os.Stat(out)
	if err != nil {
		exit(err.Error())
	}
	fmt.Printf("%s: %d bytes\n", out, info.Size())
}

// keepHandwritten exits rather than let a build replace a file it did not generate.
func keepHandwritten(file string) {
	old, err := os.ReadFile(file)
	if err == nil && !strings.HasPrefix(string(old), compiler.GeneratedHeader) {
		exit(file + " exists and was not generated by ritual; choose another name with -o")
	}
}

func write(file string, data []byte) {
	if err := os.WriteFile(file, data, 0o644); err != nil {
		exit(err.Error())
	}
	fmt.Printf("%s: %d bytes\n", file, len(data))
}

func serve(dir, addr string) {
	// Set explicitly: on Windows the registry can override these with wrong values.
	mime.AddExtensionType(".js", "text/javascript")
	mime.AddExtensionType(".wasm", "application/wasm")
	files := http.FileServer(http.Dir(dir))
	fmt.Printf("serving %s on http://%s\n", dir, addr)
	log.Fatal(http.ListenAndServe(addr, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store") // always pick up fresh builds
		// Browsers only let isolated pages use several cores for one program.
		w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
		w.Header().Set("Cross-Origin-Embedder-Policy", "credentialless")
		files.ServeHTTP(w, r)
	})))
}

func exit(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
