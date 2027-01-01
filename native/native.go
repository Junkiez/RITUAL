//go:build llvm22

// Package native makes programs for the processor itself out of wasm, with LLVM.
//
// The compiler stays as it is: this takes what it has made for wasm, translates
// each instruction to one or a few of LLVM's, and leaves the rest to LLVM. What a
// program needs from outside is in runtime/runtime.c.
//
// It needs LLVM 22 and a C compiler, so it is only there with -tags llvm22; see the README.
package native

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"tinygo.org/x/go-llvm"
)

//go:embed runtime
var runtimeC embed.FS

// Options says how to build.
type Options struct {
	// CPU is the processor that the program is for, such as "x86-64-v3". If empty, it
	// is any that wasm works well on, which are those since about 2009.
	CPU string

	// IR gets what LLVM has made of the program, if not nil.
	IR *string

	// With is for the C compiler: files with rituals that the program summons, as ritual.h
	// declares them, and what those need, such as -lm.
	With []string

	// GPU says whether the program may use the graphics card: "auto" if that is faster, "on"
	// always, and not if it is "off" or empty.
	GPU string

	eager bool // frees memory as often as possible, for tests
	count bool // the program says at the end what the card has done, for tests
}

// What runtime.c has. Anything else that a program summons or uses is not there yet.
var provided = []string{"log", "num_to_str", "float_to_str", "fmod", "doom", "fail", "now", "turn",
	"Math.sin", "Math.cos", "Math.tan", "Math.asin", "Math.acos", "Math.atan", "Math.exp", "Math.log", "Math.log2", "Math.log10",
	"Math.cbrt", "Math.atan2", "Math.hypot", "Math.round", "Math.sign", "Math.pow", "Math.random", "str_to_num", "split", "slumber", "done",
	"half_to_str", "val_to_str", "to_words", "to_json", "parse_json", "to_toml", "parse_toml",
	"to_csv", "parse_csv", "mirror", "parse_hex", "to_safetensors", "parse_safetensors", "behold", "cores"}

// The graphics card is only asked whether it wants to do something. Without Options.GPU it never
// does, and LLVM leaves out what is for it.
var absent = []string{"gpu", "settle", "look", "moved", "work"}

func (o *Options) usesCard() bool { return o.GPU == "auto" || o.GPU == "on" }

// Build turns a compiled program into one that this system can start.
func Build(wasm []byte, out string, opts Options) error {
	p, err := read(wasm)
	if err != nil {
		return err
	}
	object, err := p.object(opts)
	if err != nil {
		return err
	}
	cc, err := findC()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "ritual")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	o, c := filepath.Join(dir, "program.o"), filepath.Join(dir, "runtime", "program.c")
	code, header := p.tables(opts)
	if err := errors.Join(os.CopyFS(dir, runtimeC), os.WriteFile(o, object, 0o644), os.WriteFile(c, []byte(code), 0o644),
		os.WriteFile(filepath.Join(dir, "runtime", "ritual.h"), []byte(header), 0o644)); err != nil {
		return err
	}
	args := []string{"-O2", "-s", "-I", filepath.Dir(c), "-o", out, o, c}
	args = append(append(args, opts.With...), "-lm")
	if opts.eager {
		args = append(args, "-DLEAST=0")
	}
	if opts.count {
		args = append(args, "-DCOUNT_CARD")
	}
	if runtime.GOOS == "windows" {
		args = append(args, "-static", "-Wl,--stack,67108864")
	} else {
		args = append(args, "-pthread", "-ldl")
	}
	if said, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", cc, err, said)
	}
	return nil
}

// Header gives ritual.h, which declares what a program summons for C.
func Header(wasm []byte) (string, error) {
	p, err := read(wasm)
	if err != nil {
		return "", err
	}
	header, _, _ := (&tables{p: p, ids: map[string]int{}}).inC()
	return header, nil
}

// findC returns a C compiler, which also knows how to link here.
func findC() (string, error) {
	for _, cc := range []string{os.Getenv("CC"), "clang", "gcc", "cc"} {
		if cc == "" {
			continue
		}
		if path, err := exec.LookPath(cc); err == nil {
			return path, nil
		}
	}
	return "", errors.New("native programs need a C compiler to link them: clang or gcc, or set CC")
}

// object turns a program into an object file, without its runtime.
func (p *program) object(opts Options) ([]byte, error) {
	if err := errors.Join(llvm.InitializeNativeTarget(), llvm.InitializeNativeAsmPrinter()); err != nil {
		return nil, err
	}
	triple := llvm.DefaultTargetTriple()
	target, err := llvm.GetTargetFromTriple(triple)
	if err != nil {
		return nil, err
	}
	cpu := opts.CPU
	if cpu == "" && strings.HasPrefix(triple, "x86_64") {
		cpu = "x86-64-v2"
	}
	machine := target.CreateTargetMachine(triple, cpu, "", llvm.CodeGenLevelAggressive, llvm.RelocPIC, llvm.CodeModelDefault)
	defer machine.Dispose()
	layout := machine.CreateTargetData()
	defer layout.Dispose()

	ctx := llvm.NewContext()
	defer ctx.Dispose()
	m := ctx.NewModule("ritual")
	defer m.Dispose()
	m.SetTarget(triple)
	m.SetDataLayout(layout.String())
	if err := translate(ctx, m, p, opts); err != nil {
		return nil, err
	}
	if err := llvm.VerifyModule(m, llvm.ReturnStatusAction); err != nil {
		return nil, fmt.Errorf("a mistake in package native: %w", err)
	}
	how := llvm.NewPassBuilderOptions()
	defer how.Dispose()
	how.SetLoopVectorization(true)
	how.SetSLPVectorization(true)
	how.SetLoopUnrolling(true)
	how.SetLoopInterleaving(true)
	if err := m.RunPasses("default<O3>", machine, how); err != nil {
		return nil, err
	}
	if opts.IR != nil {
		*opts.IR = m.String()
	}

	// The compiler imports more than most programs use. What is left now is really used.
	var missing, lines []string
	p.used = map[string]bool{}
	_, _, declared := (&tables{p: p, ids: map[string]int{}}).inC()
	for _, f := range p.funcs {
		if f.module == "env" {
			v := m.NamedFunction(symbol(f))
			p.used[f.name] = !v.IsNil() && !v.FirstUse().IsNil()
		}
		if f.module == "" || f.module == "env" && (slices.Contains(provided, f.name) || slices.Contains(absent, f.name)) || slices.Contains(provided, f.module+"."+f.name) || f.module == "host" && (p.fits(f.name) || len(opts.With) > 0 && declared[f.name] != "") {
			continue
		}
		if v := m.NamedFunction(symbol(f)); !v.IsNil() && !v.FirstUse().IsNil() {
			what := "the summoned ritual '" + f.name + "'"
			if f.module != "host" {
				what = f.module + "." + f.name
			} else if declared[f.name] != "" {
				lines = append(lines, declared[f.name])
				continue
			} else {
				what += " with these types"
			}
			missing = append(missing, what)
		}
	}
	if missing != nil {
		return nil, fmt.Errorf("native programs cannot do this yet: %s", strings.Join(missing, ", "))
	}
	if lines != nil {
		return nil, fmt.Errorf("this program summons rituals that somebody has to write in C:\n  %s\nput them into a file that includes \"ritual.h\", and add: -with file.c", strings.Join(lines, "\n  "))
	}
	buf, err := machine.EmitToMemoryBuffer(m, llvm.ObjectFile)
	if err != nil {
		return nil, err
	}
	defer buf.Dispose()
	return slices.Clone(buf.Bytes()), nil
}

// symbol is the name of an import for the linker.
func symbol(f function) string { return "ritual_" + f.module + "_" + f.name }
