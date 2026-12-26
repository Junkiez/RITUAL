package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"

	"ritual/compiler"
)

func compiled(t *testing.T) []byte {
	out, err := compiler.BuildFile("../extension.rit", "")
	if err != nil {
		t.Fatal(err)
	}
	return out.Wasm
}

// zed does what Zed does: it calls the adapter by the rules of components, without the wrapper.
type zed struct {
	t       *testing.T
	program map[string]string // the ones on this computer, and where they are
	asked   []string
	open    bool // whether the adapter has the folder and has not given it back

	memory  api.Memory
	realloc api.Function
	adapter api.Module
}

const folder = 7

func open(t *testing.T, programs map[string]string) *zed {
	z := &zed{t: t, program: programs}
	m, err := newModules(compiled(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	runtime := wazero.NewRuntime(ctx)
	t.Cleanup(func() { runtime.Close(ctx) })
	load := func(as string, wasm []byte) api.Module {
		mod, err := runtime.InstantiateWithConfig(ctx, wasm, wazero.NewModuleConfig().WithName(as))
		if err != nil {
			t.Fatalf("%s: %v", as, err)
		}
		return mod
	}
	doors := load("doors", m.doors)
	for _, from := range []string{"env", "host"} {
		builder := runtime.NewHostModuleBuilder(from)
		for name, f := range doors.ExportedFunctionDefinitions() {
			if (name == "which") != (from == "host") {
				continue
			}
			call := doors.ExportedFunction(name)
			builder.NewFunctionBuilder().WithGoFunction(api.GoFunc(func(ctx context.Context, stack []uint64) {
				if err := call.CallWithStack(ctx, stack); err != nil {
					panic(err)
				}
			}), f.ParamTypes(), f.ResultTypes()).Export(name)
		}
		if _, err := builder.Instantiate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	z.memory = load("program", m.program).Memory()
	z.realloc = load("allocator", m.allocator).ExportedFunction("realloc")
	_, err = runtime.NewHostModuleBuilder("zed").
		NewFunctionBuilder().WithFunc(func(self, address, length, result uint32) {
		if self != folder || !z.open {
			t.Error("not the folder that Zed gave")
		}
		name := z.text(address, length)
		z.asked = append(z.asked, name)
		if path, ok := z.program[name]; ok {
			at, n := z.lower(path)
			z.memory.WriteUint32Le(result, 1)
			z.memory.WriteUint32Le(result+4, at)
			z.memory.WriteUint32Le(result+8, n)
		} else {
			z.memory.WriteByte(result, 0)
		}
	}).Export("which").
		NewFunctionBuilder().WithFunc(func(self uint32) {
		if self != folder || !z.open {
			t.Error("gave back something else, or twice")
		}
		z.open = false
	}).Export("drop").Instantiate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	z.adapter = load("adapter", m.adapter)
	z.call("init-extension")
	return z
}

func (z *zed) call(name string, args ...uint64) []uint64 {
	res, err := z.adapter.ExportedFunction(name).Call(context.Background(), args...)
	if err != nil {
		z.t.Fatalf("%s: %v", name, err)
	}
	return res
}

// lower writes a text the way Zed does: into too much room, of which it then gives back a part.
func (z *zed) lower(s string) (address, length uint32) {
	grow := func(old, size, to uint64) uint64 {
		res, err := z.realloc.Call(context.Background(), old, size, 2, to)
		if err != nil {
			z.t.Fatal(err)
		}
		if res[0]%2 != 0 || res[0]+to > uint64(z.memory.Size()) {
			z.t.Fatalf("bad address %d", res[0])
		}
		return res[0]
	}
	units := utf16.Encode([]rune(s))
	size := uint64(len(s) * 2)
	at := grow(0, 0, size)
	data, _ := binary.Append(nil, binary.LittleEndian, units)
	z.memory.Write(uint32(at), data)
	if used := uint64(len(units) * 2); used < size {
		at = grow(at, size, used)
	}
	return uint32(at), uint32(len(units))
}

func (z *zed) text(address, length uint32) string {
	data, ok := z.memory.Read(address, length*2)
	if !ok || address%2 != 0 {
		z.t.Fatalf("bad text at %d", address)
	}
	units := make([]uint16, length)
	binary.Decode(data, binary.LittleEndian, units)
	return string(utf16.Decode(units))
}

func (z *zed) u32(address uint32) uint32 {
	v, ok := z.memory.ReadUint32Le(address)
	if !ok || address%4 != 0 {
		z.t.Fatalf("bad address %d", address)
	}
	return v
}

func (z *zed) textAt(address uint32) string { return z.text(z.u32(address), z.u32(address+4)) }

func (z *zed) ask(name string) uint32 {
	server, n := z.lower("ritual")
	language, m := z.lower("Ritual")
	z.open, z.asked = true, nil
	result := uint32(z.call(name, uint64(server), uint64(n), uint64(language), uint64(m), folder)[0])
	if z.open {
		z.t.Error("Zed does not get the folder back")
	}
	return result
}

func (z *zed) command() (path string, args []string, problem string) {
	r := z.ask("language-server-command")
	if ok, _ := z.memory.ReadByte(r); ok != 0 {
		return "", nil, z.textAt(r + 4)
	}
	for i := range z.u32(r + 16) {
		args = append(args, z.textAt(z.u32(r+12)+i*8))
	}
	if z.u32(r+24) != 0 {
		z.t.Error("where does the environment come from?")
	}
	return z.textAt(r + 4), args, ""
}

func TestExtension(t *testing.T) {
	const inFolder, onPath = `C:\Проект 😈\ritual.exe`, "/usr/bin/ritual"
	for _, c := range []struct {
		programs map[string]string
		want     string
	}{
		{map[string]string{"./ritual": inFolder, "ritual": onPath}, inFolder},
		{map[string]string{"ritual": onPath}, onPath},
		{map[string]string{"ritual": strings.Repeat("ü/", 100000)}, strings.Repeat("ü/", 100000)}, // needs more memory
	} {
		z := open(t, c.programs)
		for range 3 { // Zed asks again when it starts the server again
			path, args, problem := z.command()
			if path != c.want || !slices.Equal(args, []string{"lsp"}) || problem != "" {
				t.Fatalf("got %.50q %q %q", path, args, problem)
			}
		}
	}

	z := open(t, map[string]string{})
	for range 2 {
		if path, _, problem := z.command(); path != "" || !strings.Contains(problem, "found no compiler") {
			t.Errorf("got %q %q", path, problem)
		}
		if want := []string{"./ritual", "ritual"}; !slices.Equal(z.asked, want) {
			t.Errorf("looked for %q", z.asked)
		}
	}
	z.program["ritual"] = onPath // installed in the meantime
	if path, _, _ := z.command(); path != onPath {
		t.Errorf("got %q", path)
	}
	if r := z.ask("language-server-initialization-options"); z.u32(r) != 0 || z.u32(r+4) != 0 {
		t.Error("there should be no options")
	}
}

// The wrapper itself can only be checked by Zed, or by "wasm-tools validate". This is a check that its
// sections have the right lengths and that Zed finds the version.
func TestComponent(t *testing.T) {
	out, err := component(compiled(t))
	if err != nil {
		t.Fatal(err)
	}
	if path := os.Getenv("RITUAL_COMPONENT"); path != "" {
		os.WriteFile(path, out, 0o644)
	}
	rest, ok := bytes.CutPrefix(out, []byte("\x00asm\x0d\x00\x01\x00"))
	if !ok {
		t.Fatal("not a component")
	}
	count := map[byte]int{}
	version := ""
	for len(rest) > 0 {
		size, n := binary.Uvarint(rest[1:])
		body := rest[1+n:][:size]
		if s, ok := bytes.CutPrefix(body, []byte("\x0fzed:api-version")); ok && rest[0] == 0 {
			version = string(s)
		}
		count[rest[0]]++
		rest = rest[1+n+int(size):]
	}
	if version != apiVersion || count[1] != 4 || count[11] != 3 {
		t.Errorf("version %q, sections %v", version, count)
	}
}
