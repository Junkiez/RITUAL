//go:build llvm22

// Package native makes programs for the processor itself out of wasm, with LLVM.
//
// The compiler stays as it is: this takes what it has made for wasm, translates
// each instruction to one or a few of LLVM's, and leaves the rest to LLVM. What a
// program needs from outside is in runtime/runtime.c, which is compiled already if
// native/build has made this ritual; see package kit. Otherwise it takes a C compiler,
// and so do programs with rituals in C.
//
// It needs LLVM 22, so it is only there with -tags llvm22; see docs/native.md.
package native

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"tinygo.org/x/go-llvm"

	"ritual/native/kit"
	"ritual/native/lld"
)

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
	dir, err := os.MkdirTemp("", "ritual")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	made, err := p.objects(opts)
	if err != nil {
		return err
	}
	objects := []string{filepath.Join(dir, "program.o"), filepath.Join(dir, "tables.o")}
	if err := errors.Join(os.WriteFile(objects[0], made.code, 0o644), os.WriteFile(objects[1], made.tables, 0o644)); err != nil {
		return err
	}
	if kit.Packed == nil || len(opts.With) > 0 {
		return compile(dir, out, objects, made, opts)
	}
	args, err := kit.Unpack(kit.Packed, made.uses, dir, out, objects...)
	if err != nil {
		return err
	}
	return lld.Link(args)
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

// objects is what LLVM makes of a program.
type objects struct {
	code, tables []byte // object files; the tables are for the runtime
	uses         kit.Uses
	header, inC  string // ritual.h, and the code that goes with it
}

func (p *program) objects(opts Options) (*objects, error) {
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
	start := func(name string) llvm.Module {
		m := ctx.NewModule(name)
		m.SetTarget(triple)
		m.SetDataLayout(layout.String())
		return m
	}
	check := func(m llvm.Module) error {
		if err := llvm.VerifyModule(m, llvm.ReturnStatusAction); err != nil {
			return fmt.Errorf("a mistake in package native: %w", err)
		}
		return nil
	}
	finish := func(m llvm.Module) ([]byte, error) {
		buf, err := machine.EmitToMemoryBuffer(m, llvm.ObjectFile)
		if err != nil {
			return nil, err
		}
		defer buf.Dispose()
		return slices.Clone(buf.Bytes()), nil
	}

	m := start("ritual")
	defer m.Dispose()
	if err := translate(ctx, m, p, opts); err != nil {
		return nil, err
	}
	if err := check(m); err != nil {
		return nil, err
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
	code, err := finish(m)
	if err != nil {
		return nil, err
	}

	d := &data{ctx: ctx, m: start("tables"), known: map[string]llvm.Value{}}
	defer d.m.Dispose()
	made := &objects{code: code}
	made.uses, made.header, made.inC = p.tables(d, opts)
	if err := check(d.m); err != nil {
		return nil, err
	}
	made.tables, err = finish(d.m)
	return made, err
}

// symbol is the name of an import for the linker.
func symbol(f function) string { return "ritual_" + f.module + "_" + f.name }
