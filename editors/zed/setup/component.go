package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Zed only loads WebAssembly components: modules inside a wrapper that says, in types that
// all languages share, what goes in and out. This file writes that wrapper around
// extension.rit. The formats are in https://github.com/WebAssembly/component-model, under
// design/mvp/Binary.md and design/mvp/CanonicalABI.md; what Zed wants is in its repository,
// in crates/extension_api/wit/since_v0.0.4/extension.wit. That is the oldest version with all
// that is needed here, and the one that asks for the fewest functions; Zed supports it on.
//
// There are four modules inside:
//
//	doors     what the program summons. It has to exist before the program does, but asking
//	          Zed needs the memory of the program, so "which" goes through a table, which
//	          the adapter fills later.
//	program   extension.rit
//	allocator makes room for words from Zed, in the memory of the program
//	adapter   what Zed calls. It turns the values of the program into what Zed expects.
//
// Words need no conversion, because components may use UTF-16 as well.
const apiVersion = "\x00\x00\x00\x00\x00\x04" // 0.0.4, each number in two bytes

const (
	i32 = api.ValueTypeI32
	f64 = api.ValueTypeF64
)

type modules struct {
	doors, program, allocator, adapter []byte
	env                                []string // the functions of doors for the module "env"
}

func newModules(program []byte) (modules, error) {
	m := modules{program: program}
	ctx := context.Background()
	runtime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
	defer runtime.Close(ctx)
	compiled, err := runtime.CompileModule(ctx, program)
	if err != nil {
		return m, err
	}

	doors := module{table: true}
	doors.function("which", []byte{i32}, []byte{i32}, "local.get 0  i32.const 0  call_indirect 0 0")
	for _, f := range compiled.ImportedFunctions() {
		from, name, _ := f.Import()
		if from != "env" {
			if name != "which" {
				return m, fmt.Errorf("extension.rit summons %s, which component.go does not provide", name)
			}
			continue
		}
		// Nobody is there to print to, and a program that does no more than ask for a path
		// does not need the rest.
		body := "unreachable"
		if name == "log" || name == "done" {
			body = ""
		}
		doors.function(name, f.ParamTypes(), f.ResultTypes(), body)
		m.env = append(m.env, name)
	}
	m.doors = doors.encode()

	// Eight bytes in front of every text are enough for its length, which a program expects there.
	allocator := module{}
	allocator.imports("program", "memory", 2)
	allocator.imported("program", "$alloc", []byte{i32}, []byte{i32})
	allocator.function("realloc", []byte{i32, i32, i32, i32}, []byte{i32}, `
		local.get 0  i32.const 0  i32.ne  local.get 3  local.get 1  i32.le_u  i32.and
		if local.get 0 return end
		local.get 3  i32.const 8  i32.add  call 0  i32.const 8  i32.add  local.tee 4
		local.get 0  local.get 1  memory.copy
		local.get 4`)
	m.allocator = allocator.encode()

	// The functions are 0 $alloc, 1 $main, 2 $deadline, 3 languageServer, 4 which, 5 drop.
	// Global 0 is the folder that Zed asks for.
	adapter := module{globals: 1}
	adapter.imports("program", "memory", 2)
	adapter.imports("doors", "table", 1)
	adapter.imported("program", "$alloc", []byte{i32}, []byte{i32})
	adapter.imported("program", "$main", nil, nil)
	adapter.imported("program", "$deadline", []byte{f64}, []byte{f64})
	adapter.imported("program", "languageServer", nil, []byte{i32})
	adapter.imported("zed", "which", []byte{i32, i32, i32, i32}, nil)
	adapter.imported("zed", "drop", []byte{i32}, nil)
	adapter.function("init-extension", nil, nil, "f64.inf  call 2  drop  call 1")

	// The result is a flag, 0 or 1, and then either the command (path, arguments, environment)
	// or the reason why there is none. Texts and lists are an address and a length. Fresh memory
	// is zero, so the environment is empty.
	config := []byte{i32, i32, i32, i32, i32} // two texts and the folder
	adapter.function("language-server-command", config, []byte{i32}, `
		i32.const 28  call 0  local.set 5
		local.get 4  global.set 0
		call 3  local.set 6
		local.get 4  call 5
		i32.const 0  i32.load 16
		if
			i32.const 0  i32.const 0  i32.store 16
			local.get 5  i32.const 1  i32.store 0
			i32.const 0  i32.load 24  local.set 6
			local.get 5  local.get 6  i32.const 4  i32.add  i32.store 4
			local.get 5  local.get 6  i32.load 0  i32.store 8
			local.get 5  return
		end
		local.get 6  i32.load 0  local.set 7
		local.get 5  local.get 7  i32.const 4  i32.add  i32.store 4
		local.get 5  local.get 7  i32.load 0  i32.store 8
		local.get 6  i32.load 8  local.tee 6  i32.load 0  local.set 7
		local.get 6  i32.load 8  local.set 6
		local.get 5  local.get 7  i32.store 16
		local.get 7  i32.const 8  i32.mul  call 0  local.set 8
		local.get 5  local.get 8  i32.store 12
		block
			loop
				local.get 7  i32.eqz  br_if 1
				local.get 8  local.get 6  i32.load 0  i32.const 4  i32.add  i32.store 0
				local.get 8  local.get 6  i32.load 0  i32.load 0  i32.store 4
				local.get 6  i32.const 8  i32.add  local.set 6
				local.get 8  i32.const 8  i32.add  local.set 8
				local.get 7  i32.const 1  i32.sub  local.set 7
				br 0
			end
		end
		local.get 5`)
	adapter.function("language-server-initialization-options", config, []byte{i32}, `
		local.get 4  call 5
		i32.const 16  call 0`) // zeros: it went well, and there are none

	// Zed answers with a flag, 0 or 1, and then maybe the address and the length of the path.
	which := adapter.function("", []byte{i32}, []byte{i32}, `
		i32.const 12  call 0  local.set 1
		global.get 0  local.get 0  i32.const 4  i32.add  local.get 0  i32.load 0  local.get 1  call 4
		local.get 1  i32.load 0  i32.eqz
		if i32.const 0 return end
		local.get 1  i32.load 4  i32.const 4  i32.sub  local.tee 2
		local.get 1  i32.load 8  i32.store 0
		local.get 2`)
	adapter.fill = append(adapter.fill, which)
	m.adapter = adapter.encode()
	return m, nil
}

// component wraps a compiled extension.rit for Zed.
func component(program []byte) ([]byte, error) {
	m, err := newModules(program)
	if err != nil {
		return nil, err
	}
	const (
		text      = "\x73"
		none      = "\x00"
		isModule  = "\x12" // sorts of things inside modules
		isFunc    = "\x00"
		isTable   = "\x01"
		isMemory  = "\x02"
		typeEqual = "\x03\x00" // followed by an index
	)
	str := func(s string) string { return string(name(nil, s)) }
	out := []byte("\x00asm\x0d\x00\x01\x00")
	section := func(id byte, body string) { out = name(append(out, id), body) }
	one := func(id byte, body string) { section(id, "\x01"+body) }
	types := func(body string) { one(7, body) }
	imports := func(as, what string) { one(10, "\x00"+str(as)+what) }
	instance := func(body string) { one(2, body) }
	alias := func(sort string, instance byte, as string) {
		one(6, "\x00"+sort+"\x01"+string([]byte{instance})+str(as))
	}

	section(0, str("zed:api-version")+apiVersion)

	types("\x72\x02" + str("name") + text + str("language-name") + text) // 0: record
	imports("language-server-config", typeEqual+"\x00")                  // 1
	types("\x6f\x02" + text + text)                                      // 2: tuple
	types("\x70\x02")                                                    // 3: list of 2
	imports("env-vars", typeEqual+"\x03")                                // 4
	types("\x70" + text)                                                 // 5: list
	types("\x72\x03" + str("command") + text + str("args") + "\x05" + str("env") + "\x04")
	imports("command", typeEqual+"\x06")                                               // 7
	imports("worktree", "\x03\x01")                                                    // 8: resource
	types("\x6b" + text)                                                               // 9: option
	types("\x68\x08")                                                                  // 10: borrowed 8
	types("\x40\x02" + str("self") + "\x0a" + str("binary-name") + text + "\x00\x09")  // 11
	imports("[method]worktree.which", "\x01\x0b")                                      // function 0
	types("\x40\x00\x01\x00")                                                          // 12
	types("\x6a\x01\x07\x01" + text)                                                   // 13: result
	types("\x40\x02" + str("config") + "\x01" + str("worktree") + "\x0a" + "\x00\x0d") // 14
	types("\x6a\x01\x09\x01" + text)                                                   // 15: result
	types("\x40\x02" + str("config") + "\x01" + str("worktree") + "\x0a" + "\x00\x0f") // 16

	for _, wasm := range [][]byte{m.doors, m.program, m.allocator, m.adapter} { // modules 0 to 3
		section(1, string(wasm))
	}

	// Instances and functions of modules are numbered on their own, in this order.
	funcs := byte(0)
	function := func(instance byte, as string) string {
		alias(isFunc, instance, as)
		funcs++
		return string([]byte{funcs - 1})
	}
	instance("\x00\x00" + none) // 0: doors
	var env strings.Builder
	env.Write(uleb(nil, len(m.env)))
	for _, as := range m.env {
		env.WriteString(str(as) + isFunc + function(0, as))
	}
	instance("\x01" + env.String()) // 1
	instance("\x01\x01" + str("which") + isFunc + function(0, "which"))
	instance("\x00\x01\x02" + str("env") + isModule + "\x01" + str("host") + isModule + "\x02") // 3: program
	instance("\x00\x02\x01" + str("program") + isModule + "\x03")                               // 4: allocator
	alias(isMemory, 3, "memory")
	realloc := function(4, "realloc")
	memory := "\x01\x03\x00" + "\x04" + realloc // options: UTF-16, memory 0 and how to get more of it

	one(8, "\x01\x00\x00\x03"+memory) // import function 0 with these options
	one(8, "\x03\x08")                // the function that gives back resource 8
	which, drop := string([]byte{funcs}), string([]byte{funcs + 1})
	funcs += 2
	instance("\x01\x02" + str("which") + isFunc + which + str("drop") + isFunc + drop) // 5
	instance("\x00\x03\x03" + str("program") + isModule + "\x03" + str("doors") + isModule + "\x00" + str("zed") + isModule + "\x05")

	exports := func(as string, index byte, options, typ string) {
		one(8, "\x00\x00"+function(6, as)+options+typ)
		one(11, "\x00"+str(as)+"\x01"+string([]byte{index})+none)
	}
	// An export counts as one more function, so they are 1, 3 and 5.
	exports("init-extension", 1, none, "\x0c")
	exports("language-server-command", 3, "\x03"+memory, "\x0e")
	exports("language-server-initialization-options", 5, "\x03"+memory, "\x10")
	return out, nil
}

// ---- Modules ----

// module is a small WebAssembly module under construction.
type module struct {
	types, froms, decls, outs, bodies []string
	funcs                             int
	globals                           int   // of type i32
	table                             bool  // whether it has one, for one function
	fill                              []int // the function to put into a table that it imports
}

func (m *module) signature(params, results []byte) string {
	m.types = append(m.types, "\x60"+string(name(nil, string(params)))+string(name(nil, string(results))))
	return string(uleb(nil, len(m.types)-1))
}

// imports adds a memory (2) or a table (1). Functions come after those.
func (m *module) imports(from, as string, kind byte) {
	limits := "\x00\x00"
	if kind == 1 {
		limits = "\x70\x00\x01"
	}
	m.froms = append(m.froms, string(name(name(nil, from), as))+string([]byte{kind})+limits)
}

func (m *module) imported(from, as string, params, results []byte) {
	m.froms = append(m.froms, string(name(name(nil, from), as))+"\x00"+m.signature(params, results))
	m.funcs++
}

// function adds one with four variables of type i32 after its parameters, and returns its index.
func (m *module) function(as string, params, results []byte, body string) int {
	m.decls = append(m.decls, m.signature(params, results))
	if as != "" {
		m.outs = append(m.outs, string(uleb(append(name(nil, as), 0), m.funcs)))
	}
	code := append([]byte{1, 4, i32}, assemble(body)...)
	m.bodies = append(m.bodies, string(name(nil, string(append(code, 0x0b)))))
	m.funcs++
	return m.funcs - 1
}

func (m *module) encode() []byte {
	out := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, items []string) {
		if len(items) > 0 {
			out = name(append(out, id), string(uleb(nil, len(items)))+strings.Join(items, ""))
		}
	}
	section(1, m.types)
	section(2, m.froms)
	section(3, m.decls)
	if m.table {
		section(4, []string{"\x70\x00\x01"})
		m.outs = append(m.outs, string(name(nil, "table"))+"\x01\x00")
	}
	var globals, fill []string
	for range m.globals {
		globals = append(globals, "\x7f\x01\x41\x00\x0b")
	}
	for _, f := range m.fill {
		fill = append(fill, "\x00\x41\x00\x0b\x01"+string(uleb(nil, f)))
	}
	section(6, globals)
	section(7, m.outs)
	section(9, fill)
	section(10, m.bodies)
	return out
}

var opcodes = map[string]string{
	"unreachable": "\x00", "block": "\x02\x40", "loop": "\x03\x40", "if": "\x04\x40", "end": "\x0b", "br": "\x0c", "br_if": "\x0d",
	"return": "\x0f", "call": "\x10", "call_indirect": "\x11", "drop": "\x1a", "local.get": "\x20", "local.set": "\x21", "local.tee": "\x22",
	"global.get": "\x23", "global.set": "\x24", "i32.load": "\x28\x02", "i32.store": "\x36\x02", "i32.const": "\x41", "i32.eqz": "\x45",
	"i32.ne": "\x47", "i32.le_u": "\x4d", "i32.add": "\x6a", "i32.sub": "\x6b", "i32.mul": "\x6c", "i32.and": "\x71", "memory.copy": "\xfc\x0a\x00\x00",
	"f64.inf": "\x44" + string(binary.LittleEndian.AppendUint64(nil, math.Float64bits(math.Inf(1)))),
}

// assemble translates instructions. All numbers in them are less than 64, so that signed ones
// look the same.
func assemble(text string) []byte {
	var out []byte
	for _, word := range strings.Fields(text) {
		if n, err := strconv.Atoi(word); err == nil && n >= 0 && n < 64 {
			out = append(out, byte(n))
		} else if code, ok := opcodes[word]; ok {
			out = append(out, code...)
		} else {
			panic("unknown instruction " + word)
		}
	}
	return out
}

func uleb(b []byte, n int) []byte { return binary.AppendUvarint(b, uint64(n)) }

// name appends a text or anything else with its length in front.
func name(b []byte, s string) []byte { return append(uleb(b, len(s)), s...) }
