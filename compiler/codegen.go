package compiler

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// Compile translates source text to a WebAssembly binary for package host, which
// can end calls that are stuck.
func Compile(src string) ([]byte, error) {
	out, err := build("", src, "", true)
	return out.Wasm, err
}

// Output is a compiled program with its JavaScript bindings.
type Output struct {
	Wasm  []byte
	JS    []byte // ES module that instantiates the wasm file and exports its functions
	Types []byte // TypeScript declarations for JS

	Warnings []string // uses of rituals that are marked with @relic
}

// Build compiles src. The generated JS expects the binary next to it, under
// the name wasmFile.
func Build(src, wasmFile string) (Output, error) { return build("", src, wasmFile, false) }

func build(file, src, wasmFile string, killable bool) (out Output, err error) {
	prog := newProgram()
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*Error)
			if !ok {
				panic(r)
			}
			if e.File = file; e.Pos.File < len(prog.files) {
				e.File = prog.files[e.Pos.File].path
			}
			err = e
		}
	}()
	prog.parseFiles(file, src)
	prog.weave()
	c := check(prog)
	wasm := generate(prog, c, killable)
	return Output{wasm, jsModule(prog, wasmFile, c.formats["TOML"] || c.formats["CSV"], c.formats["SAFETENSORS"], c.matmul || c.shaded, c.beholds), typings(prog, c.beholds), prog.warnings}, nil
}

type generator struct {
	code       // body of the current function
	mod        module
	index      map[string]int // runtime functions and imports, by name
	user       map[*Func]int
	strings    map[string]int // literal -> address
	glyphs     map[Type]*Glyph
	archetypes map[Type]bool
	tables     map[Type]int // address of a table with pointers to the names of glyphs
	texts      []string     // types converted to words or from and to JSON and the like; val_to_str takes an index into it
	curses     []*Curse
	debts      []*owed // see owed.go
	debt       *owed   // of the statement that has just been compiled
	owing      Stmt    // the chant that should not wait for its totals
	fn         *Func
	free       map[Type][]int // reusable temporaries of the current function
	loops      []loop

	scopes   [][]Stmt  // what is buried in each open block
	handlers []handler // open salvages
	w        *waiter   // for a ritual that waits
	ids      map[*Func]int
	killable bool
	waits    bool         // whether any ritual does
	shift    int          // where the variables start among the wasm locals
	counters map[*Var]int // the integers of loops that count; see counters.go

	kernels        []string // functions of kernels.go that the program needs
	nextFn         int      // index of the next function
	globals        []*Var
	regions        bool // whether loops free memory; see regions.go
	regs           []*region
	declared       int // how many locals of the current function the program declares
	logAt, sweepAt int // addresses for regions.go

	// For gradients.go:
	taping          bool        // compiling a version that records what it does
	quiet           bool        // but not now
	cells           map[int]int // the local with the cell of each variable, by index
	tapes           []*Func     // that need such a version
	declares        map[*Func]int
	adKinds         []string // kernels that go through records
	tapeAt, nodesAt int
	fields          map[Type][]Param // of archetypes
	doors           []*Func          // rituals that the host calls with small vectors; see lanes.go

	prog   *Program
	tags   map[Type]int // see spirits.go
	chants []chantJSON  // that the graphics card can do
	redos  []*redo      // see redo.go
	backs  []*wayBack   // see wayback.go
	noList int          // an empty one
	works  []workJSON   // see works.go
	loose  int          // see callLoose
	cards  *cards       // see cards.go; nil if there are none
}

// loop holds the block depths that break and continue jump to, or the labels
// in a ritual that waits.
type loop struct {
	brk, cont int
	waits     bool
	scope     int
}

func generate(p *Program, c *checker, killable bool) []byte {
	findWhole(p.Main)
	g := &generator{killable: killable, index: map[string]int{}, user: map[*Func]int{}, strings: map[string]int{},
		glyphs: map[Type]*Glyph{}, archetypes: map[Type]bool{}, tables: map[Type]int{}, texts: []string{}, ids: map[*Func]int{},
		declares: map[*Func]int{}, fields: c.fields, prog: p, tags: p.tags}
	for _, r := range p.Glyphs {
		g.glyphs[Type(r.Name)] = r
	}
	for _, r := range p.Archetypes {
		g.archetypes[Type(r.Name)] = true
	}
	for _, s := range p.Spirits {
		g.archetypes[Type(s.Name)] = true
	}
	g.mod.data = make([]byte, dataStart)
	binary.LittleEndian.PutUint32(g.mod.data[stepsLeft:], steps)

	// Function index space: imports first, then runtime, then user code.
	addImport := func(module, name string, sig signature) int {
		g.mod.imports = append(g.mod.imports, wasmImport{module, name, sig})
		return len(g.mod.imports) - 1
	}
	for _, r := range runtimeImports {
		g.index[r.name] = addImport("env", r.name, r.signature())
	}
	if c.shaded {
		g.index["gpu"] = addImport("env", "gpu", signature{valTypes("ii"), valTypes("i")})
	}
	if c.shaded || c.matmul {
		g.index["settle"] = addImport("env", "settle", signature{params: valTypes("ii")})
		g.index["look"] = addImport("env", "look", signature{params: valTypes("ii")})
		g.index["moved"] = addImport("env", "moved", signature{params: valTypes("ii")})
		g.index["work"] = addImport("env", "work", signature{valTypes("ii"), valTypes("i")})
	}
	if c.beholds {
		g.index["behold"] = addImport("env", "behold", signature{params: valTypes("ii")})
	}
	if c.matmul {
		g.index["cores"] = addImport("env", "cores", signature{valTypes("iiiiii"), valTypes("i")})
		g.mod.cores = coresModule(!killable)
	}
	for _, format := range formatOrder {
		if c.formats[format] {
			for _, r := range formatImports[format] {
				g.index[r.name] = addImport("env", r.name, r.signature())
			}
		}
	}
	for _, name := range c.mathImports() {
		sig := signature{strings.Repeat(string([]byte{valF64}), mathHost[name]), string([]byte{valF64})}
		g.index["Math."+name] = addImport("Math", name, sig)
	}
	var defined []*Func
	for _, f := range p.Funcs {
		if f.Declared {
			sig := f.signature()
			if f.Distant { // the result arrives later, in a leaf
				sig = signature{params: sig.params + valTypes("i")}
			}
			g.user[f] = addImport("host", f.Name, sig)
			g.ids[f] = -1 - g.user[f]
		} else {
			defined = append(defined, f)
		}
	}
	defined = append(append(defined, c.arms...), p.Main)
	g.waits = slices.ContainsFunc(defined, func(f *Func) bool { return f.waits })
	g.curses = p.Curses
	for i, cu := range p.Curses {
		cu.state = 1 + len(c.globals) + i
		cu.check = &Func{Name: "$check", Result: Void, Body: []Stmt{&curseCheck{cu}}, locals: cu.locals}
		defined = append(defined, cu.check)
	}
	calm := &Func{Name: "$calm", Result: Void, Body: []Stmt{&curseCalm{p.Curses}}}
	defined = append(defined, calm)
	next := len(g.mod.imports)
	for _, r := range runtimeFuncs {
		g.index[r.name] = next
		next++
	}
	for _, f := range defined {
		g.user[f] = next
		next++
		if f.waits {
			g.ids[f] = next // any unique number except 0
			next++
		}
	}
	g.index["resume"] = next
	g.nextFn = next + 1
	g.globals, g.regions = c.globals, (c.tensors || regionsAlways) && !regionsNever
	g.startCards(c.scripts, defined, c.matmul)

	g.mod.globals = []byte{valI32} // heap top
	for _, v := range c.globals {
		g.mod.globals = append(g.mod.globals, valType(v.Type))
	}
	for range p.Curses {
		g.mod.globals = append(g.mod.globals, valI32)
	}
	for _, r := range runtimeFuncs {
		var body code
		body.asm(r.body, g.index)
		g.mod.funcs = append(g.mod.funcs, wasmFunc{"$" + r.name, r.signature(), []byte(valTypes(r.locals)), body.buf})
	}
	for _, f := range defined {
		if f.waits {
			g.waitingFunction(f)
		} else {
			g.function(f)
		}
	}
	g.resumeAny(defined)
	exports := map[*Func]int{}
	for _, f := range p.Funcs {
		if f.Exported {
			exports[f] = g.exported(f)
		}
	}
	g.compileKernels()

	g.mod.exports = []wasmExport{{"$alloc", g.index["alloc"]}, {"$main", g.user[p.Main]}, {"$calm", g.user[calm]}, {"$run", g.index["run"]}, {"$cancel", g.index["cancel"]}, {"$deadline", g.index["set_deadline"]}}
	g.mod.shared = []int{0}
	type frameJSON struct { // see "Memory" in loader.js
		Vars    int      `json:"vars"` // how many times 8 bytes they take
		Refs    [][2]any `json:"refs"` // place and type of variables that are pointers
		Result  string   `json:"result"`
		Falters string   `json:"falters"`
	}
	frames := map[int]frameJSON{0: {Result: "void"}}
	for f, id := range g.ids {
		frame := frameJSON{Result: f.Result.js(), Falters: f.Falters.js()}
		if id > 0 {
			for _, t := range f.locals {
				if g.isPointer(t) {
					frame.Refs = append(frame.Refs, [2]any{frame.Vars, t.js()})
				}
				frame.Vars += t.slots()
			}
		}
		if f.waits {
			frames[id] = frame
		}
	}
	globals := [][2]any{}
	for _, v := range c.globals {
		if g.isPointer(v.Type) {
			globals = append(globals, [2]any{v.Index + 1, v.Type.js()})
			g.mod.shared = append(g.mod.shared, v.Index+1)
		}
	}
	type sigJSON struct {
		Params  []string `json:"params"`
		Result  string   `json:"result"`
		Falters string   `json:"falters,omitempty"`
		Waits   bool     `json:"waits,omitempty"`
	}
	meta := struct {
		Killable   bool                   `json:"killable,omitempty"`
		Main       bool                   `json:"main"` // whether the top-level code waits
		Exports    map[string]sigJSON     `json:"exports"`
		Imports    map[string]sigJSON     `json:"imports"`
		Glyphs     map[string][]string    `json:"glyphs"`
		Archetypes map[string][][2]string `json:"archetypes"`      // name and type of each field
		Kinds      []string               `json:"kinds,omitempty"` // archetypes by their tags; see spirits.go
		Spirits    []string               `json:"spirits,omitempty"`
		Texts      []string               `json:"texts"`
		Globals    [][2]any               `json:"globals"`
		Frames     map[int]frameJSON      `json:"frames"`
		Chants     []chantJSON            `json:"chants,omitempty"` // see shaders.go
		Works      []workJSON             `json:"works,omitempty"`  // see works.go
		Cards      *cardsJSON             `json:"cards,omitempty"`  // see cards.go
	}{g.killable, p.Main.waits, map[string]sigJSON{}, map[string]sigJSON{}, map[string][]string{}, map[string][][2]string{}, p.kinds, nil, g.texts, globals, frames, g.chants, g.works, nil}
	if g.cards != nil {
		meta.Cards = &cardsJSON{g.cards.at, g.cards.kinds}
	}
	for _, r := range g.redos {
		g.mod.exports = append(g.mod.exports, wasmExport{"$redo" + itoa(r.chant), g.kernel("redo:" + itoa(r.chant))})
	}
	for _, s := range p.Spirits {
		meta.Spirits = append(meta.Spirits, s.Name)
	}
	for _, r := range p.Archetypes {
		for _, f := range r.Fields {
			meta.Archetypes[r.Name] = append(meta.Archetypes[r.Name], [2]string{f.Name, f.Type.js()})
		}
	}
	for _, r := range p.Glyphs {
		meta.Glyphs[r.Name] = r.Names
	}
	for _, f := range p.Funcs {
		s := sigJSON{[]string{}, f.Result.js(), f.Falters.js(), f.waits}
		for _, prm := range f.Params {
			s.Params = append(s.Params, prm.Type.js())
		}
		if f.Exported {
			g.mod.exports = append(g.mod.exports, wasmExport{f.Name, exports[f]})
			meta.Exports[f.Name] = s
		} else if f.Declared {
			meta.Imports[f.Name] = s
		}
	}
	g.mod.meta, _ = json.Marshal(meta) // cannot fail: only strings
	g.mod.heap = (len(g.mod.data) + 7) &^ 7
	return g.mod.encode()
}

func (g *generator) isPointer(t Type) bool {
	t = t.base()
	return t == String || t.isArray() || t.isGrid() || t == Mat4 || t == frameType || g.archetypes[t]
}

func (f *Func) signature() signature {
	var s signature
	kind := valType
	if f.Declared {
		kind = boxType
	}
	for _, p := range f.Params {
		s.params += string([]byte{kind(p.Type)})
	}
	if f.Result != Void {
		s.results = string([]byte{kind(f.Result)})
	}
	return s
}

func (g *generator) function(f *Func) {
	g.declares[f] = len(f.locals)
	g.mod.funcs = append(g.mod.funcs, g.compile(f))
}

func (g *generator) compile(f *Func) wasmFunc {
	g.code, g.fn, g.free, g.regs, g.declared = code{}, f, map[Type][]int{}, nil, len(f.locals)
	g.counters = map[*Var]int{}
	g.forget()
	if g.taping {
		g.tapeStart()
	}
	if f.recurs {
		g.checkTime()
	}
	if f.kind == "runes" {
		g.asm(f.runes, nil)
		return wasmFunc{f.Name, f.signature(), []byte(valTypes(f.runeLocals)), g.buf}
	}
	g.block(f.Body)
	if f.Result != Void {
		g.op("unreachable") // the checker proved that every path returns
	}
	var locals []byte
	for _, t := range f.locals[len(f.Params):] {
		switch t { // see isSlim
		case Int:
			t = Boolean
		case Float:
			t = single
		}
		locals = append(locals, valType(t))
	}
	return wasmFunc{f.Name, f.signature(), locals, g.buf}
}

// ---- Helpers ----

func (g *generator) call(name string) { g.op("call", g.index[name]) }

// pool returns the type that stands for all with the same kind of local.
func (t Type) pool() Type {
	switch {
	case t.num() == Number:
		return Number
	case t == single:
		return t
	case t.isVec():
		return "float4"
	}
	return Boolean // all i32
}

// temp reserves a scratch local; release makes it available again.
func (g *generator) temp(t Type) int {
	t = t.pool()
	if l := g.free[t]; len(l) > 0 {
		g.free[t] = l[:len(l)-1]
		return l[len(l)-1]
	}
	g.fn.locals = append(g.fn.locals, t)
	return len(g.fn.locals) - 1 + g.shift
}

func (g *generator) release(t Type, i int) {
	t = t.pool()
	g.free[t] = append(g.free[t], i)
}

func (g *generator) literal(s []uint16) { g.op("i32.const", g.intern(s)) }

// intern places a string in the data section and returns its address.
func (g *generator) intern(s []uint16) int {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(s)))
	for _, u := range s {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	addr, ok := g.strings[string(b)]
	if !ok {
		for len(g.mod.data)%4 != 0 {
			g.mod.data = append(g.mod.data, 0)
		}
		addr = len(g.mod.data)
		g.strings[string(b)] = addr
		g.mod.data = append(g.mod.data, b...)
	}
	return addr
}

// glyphTable returns the address of an array of pointers to the names of t.
func (g *generator) glyphTable(t Type) int {
	addr, ok := g.tables[t]
	if !ok {
		var table []byte
		for _, name := range g.glyphs[t].Names {
			table = binary.LittleEndian.AppendUint32(table, uint32(g.intern(utf16.Encode([]rune(name)))))
		}
		for len(g.mod.data)%4 != 0 {
			g.mod.data = append(g.mod.data, 0)
		}
		addr = len(g.mod.data)
		g.tables[t] = addr
		g.mod.data = append(g.mod.data, table...)
	}
	return addr
}

func (g *generator) ascii(s string) {
	u := make([]uint16, len(s))
	for i := range s {
		u[i] = uint16(s[i])
	}
	g.literal(u)
}

func (g *generator) getVar(v *Var) {
	if v.Global {
		g.op("global.get", v.Index+1)
	} else {
		g.op("local.get", v.Index+g.shift)
	}
	if g.isSlim(v) {
		if v.Type == Int {
			g.op("f64.convert_i32_s")
		} else {
			g.op("f64.promote_f32")
		}
	}
}

func (g *generator) setVar(v *Var) {
	if g.isSlim(v) {
		if v.Type == Int {
			g.toInt(true)
		} else {
			g.demote()
		}
	}
	if v.Global {
		g.op("global.set", v.Index+1)
	} else {
		g.op("local.set", v.Index+g.shift)
	}
}

func (g *generator) notifyVar(v *Var) {
	if v.Global {
		g.notify(varSource(v))
	}
}

func (g *generator) load(t Type, offset int) {
	switch {
	case t.num() == Number:
		g.op("f64.load", offset)
	case t == single:
		g.op("f32.load", offset)
	case t.lanes() == 2:
		g.op("v128.load64_zero", offset)
	case t.isVec():
		g.op("v128.load", offset)
	default:
		g.op("i32.load", offset)
	}
}

func (g *generator) store(t Type, offset int) {
	switch {
	case t.num() == Number:
		g.op("f64.store", offset)
	case t == single:
		g.op("f32.store", offset)
	case t.lanes() == 2:
		g.op("v128.store64_lane", 0, offset)
	case t.isVec():
		g.op("v128.store", offset)
	default:
		g.op("i32.store", offset)
	}
}

// wordsOf pushes the text of an expression: as `${x}` with "to_words", or on one line
// with "val_to_str".
func (g *generator) wordsOf(x Expr, how string) {
	g.expr(x)
	if x.from() == Float { // without the digits that only come from rounding
		g.call("float_to_str")
		return
	}
	if x.from() == Half {
		g.call("half_to_str")
		return
	}
	g.toString(x.typ(), how)
}

// toString converts the value of type t on top of the stack.
func (g *generator) toString(t Type, how string) {
	switch {
	case t == String:
	case t == Number:
		g.call("num_to_str")
	case t == Boolean:
		g.op("if", valI32)
		g.ascii("true")
		g.op("else")
		g.ascii("false")
		g.op("end")
	case g.glyphs[t] != nil:
		g.op("i32.const", 2)
		g.op("i32.shl")
		g.op("i32.load", g.glyphTable(t))
	default:
		g.boxed(t)
		g.typeIndex(t)
		g.call(how)
	}
}

// typeIndex pushes the index of t in the metadata.
func (g *generator) typeIndex(t Type) {
	i := slices.Index(g.texts, t.js())
	if i < 0 {
		i = len(g.texts)
		g.texts = append(g.texts, t.js())
	}
	g.op("i32.const", i)
}

// truthy converts the value of type t on top of the stack to an i32 flag.
func (g *generator) truthy(t Type) {
	switch {
	case t == Boolean:
	case t.isMaybe():
		g.op("i32.const", 0)
		g.op("i32.ne")
	case t == Number: // false for 0, -0 and NaN
		g.op("f64.abs")
		g.f64(0)
		g.op("f64.gt")
	case t == String:
		g.op("i32.load")
		g.op("i32.const", 0)
		g.op("i32.ne")
	default: // arrays are always truthy; the checker rejects glyphs and archetypes
		g.op("drop")
		g.op("i32.const", 1)
	}
}

// ---- Statements ----

func (g *generator) stmt(s Stmt) {
	if g.cards != nil {
		g.guarded(s)
	} else {
		g.statement(s)
	}
}

func (g *generator) statement(s Stmt) {
	if g.w != nil && mayWait(s) {
		g.stmtWaiting(s)
		return
	}
	switch s := s.(type) {
	case *VarDecl:
		for _, d := range s.Decls {
			switch {
			case d.Init != nil:
				g.expr(d.Init)
			case d.Var.Type.num() == Number:
				g.f64(0) // explicit, because the declaration may be inside a loop
				if g.taping {
					g.noCell()
				}
			case d.Var.Type == String: // not a null pointer, which is void
				g.ascii("")
			default:
				g.op("i32.const", 0)
			}
			g.keepCell(d.Var)
			if d.Var.Global {
				g.putVar(d.Var)
			} else {
				g.setVar(d.Var)
			}
			g.notifyVar(d.Var)
			if id, ok := d.Init.(*Ident); ok && isCopy(d) {
				if local, ok := g.counters[id.Var]; ok { // counts() made sure that nothing changes the copy
					g.counters[d.Var] = local
				}
			}
		}
	case *ExprStmt:
		g.effect(s.X)
	case *Block:
		g.block(s.Body)
	case *If:
		g.cond(s.Cond)
		g.op("if")
		g.either(func() { g.stmt(s.Then) }, func() {
			if s.Else != nil {
				g.op("else")
				g.stmt(s.Else)
			}
		})
		g.op("end")
	case *While:
		g.loop(func() { g.cond(s.Cond) }, s.Body, nil, g.openRegion(s.outer, s.Cond, s.Body))
	case *DoWhile:
		r := g.openRegion(s.outer, s.Cond, s.Body)
		g.op("block")
		brk := g.depth
		g.op("loop")
		top := g.depth
		g.sweep(r)
		g.checkTime()
		g.op("block")
		g.body(s.Body, loop{brk: brk, cont: g.depth})
		g.op("end")
		g.cond(s.Cond)
		g.op("br_if", g.depth-top)
		g.op("end")
		g.op("end")
		g.closeRegion(r)
	case *For:
		if s.Init != nil {
			g.stmt(s.Init)
		}
		g.onCard(s, s.card, func() { g.countLoop(s) })
	case *ForOf:
		if s.As != nil {
			g.stmt(s.As)
			return
		}
		arr, i := g.temp(Boolean), g.temp(Boolean)
		g.expr(s.X)
		g.op("local.set", arr)
		if s.card != nil {
			s.card.over.get = func() { g.op("local.get", arr) }
		}
		g.onCard(s, s.card, func() { g.listLoop(s, arr, i) })
		g.release(Boolean, arr)
		g.release(Boolean, i)
	case *forOfBody:
		g.op("local.get", s.arr)
		g.op("i32.load", 8)
		g.op("local.get", s.i)
		g.op("i32.const", s.X.typ().elem().shift())
		g.op("i32.shl")
		g.op("i32.add")
		if t := s.X.typ(); g.taping && t.elem().num() == Number {
			addr := g.temp(Boolean)
			g.op("local.tee", addr)
			g.loadElem(t)
			g.elemCell(t, s.arr, addr)
			g.keepCell(s.Decl.Var)
			g.release(Boolean, addr)
		} else if g.taping && t.elem().isVec() {
			addr := g.temp(Boolean)
			g.op("local.tee", addr)
			g.loadElem(t)
			g.vecCells("ad_vfield", t.elem(), addr)
			g.keepCell(s.Decl.Var)
			g.release(Boolean, addr)
		} else {
			g.loadElem(t)
		}
		g.setVar(s.Decl.Var)
		if s.Index != nil {
			g.op("local.get", s.i)
			g.op("f64.convert_i32_u")
			if g.taping {
				g.noCell()
			}
			g.keepCell(s.Index.Var)
			g.setVar(s.Index.Var)
		}
		g.stmt(s.Body)
	case *Return:
		if s.X == nil {
			g.give(Void)
			return
		}
		g.expr(s.X)
		g.give(s.X.typ())
	case *Falter:
		g.falter(s.X.typ(), func() { g.expr(s.X) })
	case *Curse:
		g.curseBecomes(s, curseWaiting)
		g.op("call", g.user[s.check])
		g.ranCurse()
	case *curseCheck:
		g.curseCheck(s.Curse)
	case *curseCalm:
		for _, cu := range s.curses {
			g.curseIs(cu, curseRunning)
			g.op("if")
			g.curseBecomes(cu, curseMet)
			g.op("end")
		}
	case *Doom:
		g.expr(s.X)
		g.toString(s.X.typ(), "val_to_str")
		g.call("doom")
		g.op("unreachable")
	case *Branch:
		if s.Lift {
			g.buries(0)
			for _, cu := range g.curses {
				if cu.Fn == g.fn {
					g.curseBecomes(cu, curseOff)
				}
			}
			g.op("return")
			return
		}
		l := g.loops[len(g.loops)-1]
		g.buries(l.scope)
		if l.waits && s.Continue {
			g.jump(l.cont)
		} else if l.waits {
			g.jump(l.brk)
		} else if s.Continue {
			g.op("br", g.depth-l.cont)
		} else {
			g.op("br", g.depth-l.brk)
		}
	default:
		panic("unknown statement")
	}
}

// listLoop is a chant over the list in the local arr.
func (g *generator) listLoop(s *ForOf, arr, i int) {
	g.op("i32.const", 0)
	g.op("local.set", i)
	// The length is re-read on every step, as in JS.
	g.loop(func() {
		g.op("local.get", i)
		g.op("local.get", arr)
		g.op("i32.load")
		g.op("i32.lt_u")
	}, &forOfBody{s, arr, i}, func() {
		g.op("local.get", i)
		g.op("i32.const", 1)
		g.op("i32.add")
		g.op("local.set", i)
	}, g.openRegion(s.outer, s.Body))
}

// countLoop is a chant with a counter that has its first value.
func (g *generator) countLoop(s *For) {
	v, counter, by := g.startCounter(s)
	var cond, post func()
	if s.Cond != nil {
		cond = func() { g.cond(s.Cond) }
	}
	if s.Post != nil {
		post = func() {
			g.effect(s.Post)
			if v != nil {
				g.op("local.get", counter)
				g.op("i32.const", by)
				g.op("i32.add")
				g.op("local.set", counter)
			}
		}
	}
	g.loop(cond, s.Body, post, g.openRegion(s.outer, s.Cond, s.Post, s.Body))
	g.endCounter(v, counter)
}

// forOfBody fetches the current element before running the loop body.
type forOfBody struct {
	*ForOf
	arr, i int
}

func (g *generator) body(s Stmt, l loop) {
	l.scope = len(g.scopes)
	g.loops = append(g.loops, l)
	g.stmt(s)
	g.loops = g.loops[:len(g.loops)-1]
}

// loop emits a loop that tests cond before each iteration; cond, post and r may be nil.
func (g *generator) loop(cond func(), body Stmt, post func(), r *region) {
	g.op("block")
	brk := g.depth
	g.op("loop")
	top := g.depth
	g.sweep(r)
	g.checkTime()
	if cond != nil {
		cond()
		g.op("i32.eqz")
		g.op("br_if", g.depth-brk)
	}
	g.op("block")
	g.body(body, loop{brk: brk, cont: g.depth})
	g.op("end")
	if post != nil {
		post()
	}
	g.op("br", g.depth-top)
	g.op("end")
	g.op("end")
	g.closeRegion(r)
}

// ---- Expressions ----

// effect evaluates an expression and discards the result.
func (g *generator) effect(e Expr) {
	if f := e.swap(); f != nil {
		for _, s := range f.Body {
			g.stmt(s)
		}
		g.effect(f.Out)
		return
	}
	switch e := e.(type) {
	case *Assign:
		g.assign(e, false)
	case *Update:
		g.update(e, false)
	default:
		g.expr(e)
		if e.typ() != Void {
			g.op("drop")
		}
	}
}

func (g *generator) cond(e Expr) {
	g.expr(e)
	g.truthy(e.typ())
}

// expr pushes the value of e, rounded if it will be stored as a float or byte.
func (g *generator) expr(e Expr) {
	if n, ok := e.(*NumLit); ok && n.As == Float && !g.taping {
		g.f64(float64(float32(n.Val)))
		return
	}
	if e.as() == Int {
		g.whole(e)
		g.op("f64.convert_i32_s")
		if g.taping {
			g.noCell()
		}
		return
	}
	g.value(e)
	g.narrow(e.as())
}

// value is like expr, for a place that rounds by itself.
func (g *generator) value(e Expr) {
	if call := sigilOf(e); call != nil {
		g.sigil(e, call)
		return
	}
	if h, ok := e.(*Held); ok {
		h.get()
		return
	}
	if g.cards != nil && g.cards.checked[e] {
		defer g.check(e.typ())
	}
	if f := e.swap(); f != nil {
		g.flow(f)
	} else if g.taping && e.typ().num() == Number {
		g.number(e)
		switch e.(type) {
		case *Binary, *Call:
			if e.from() == Float {
				g.narrow(Float)
			}
		}
	} else if g.taping && e.typ().isVec() {
		g.vector(e)
	} else {
		g.plain(e)
	}
}

func (g *generator) plain(e Expr) {
	switch e := e.(type) {
	case *NumLit:
		g.f64(e.Val)
	case *StrLit:
		g.literal(e.Val)
	case *BoolLit:
		if e.Val {
			g.op("i32.const", 1)
		} else {
			g.op("i32.const", 0)
		}
	case *VoidLit:
		g.op("i32.const", 0)
	case *Is:
		g.is(e)
	case *TemplateLit:
		g.concat(e.Parts, "", "to_words")
	case *ArrayLit:
		if e.T.isVec() {
			g.packing(e.Elems, nil)
			return
		}
		arr := g.temp(Boolean)
		if e.Dims != nil {
			for _, n := range e.Dims {
				g.op("i32.const", n)
			}
			g.callKernel("grid:%d:%d", e.T.elem().shift(), len(e.Dims))
		} else {
			g.op("i32.const", len(e.Elems))
			g.arr("new_array", e.T)
		}
		g.op("local.set", arr)
		for i, x := range e.Elems {
			g.op("local.get", arr)
			g.op("i32.load", 8)
			g.value(x)
			if g.taping && x.typ().celled() {
				g.callKernel("ad_still")
			}
			g.storeElem(e.T, i<<e.T.elem().shift())
			g.filled(x, func() {
				g.op("local.get", arr)
				g.op("i32.load", 8)
				g.op("i32.const", i*8)
				g.op("i32.add")
			})
		}
		g.op("local.get", arr)
		g.release(Boolean, arr)
	case *Pass:
		if g.taping {
			g.tapeCall(e.Fn, len(e.Vars), false, func(i int) {
				g.getVar(e.Vars[i])
				if e.Vars[i].Type.celled() {
					g.setCell(g.cellOf(e.Vars[i]))
				}
			})
			return
		}
		for _, v := range e.Vars {
			g.getVar(v)
			if e.Fn.Declared {
				g.boxed(v.Type)
			}
		}
		g.callUser(e.Fn)
		g.checkFault(e.Fn)
	case *Salvage:
		g.salvage(e)
	case *CharmArg:
		g.expr(e.X)
	case *ArchetypeLit:
		archetype := g.temp(Boolean)
		g.makeArchetype(e.T, len(e.Fields))
		g.op("local.set", archetype)
		for _, f := range e.Fields {
			place := g.fieldAt(e.T, f.Index)
			g.op("local.get", archetype)
			g.expr(f.Value)
			g.store(f.Value.typ(), place)
			if g.taping && f.Value.typ() == Number {
				g.op("local.get", archetype)
				g.op("i32.const", place)
				g.op("i32.add")
				g.callKernel("ad_store")
			} else if g.taping && f.Value.typ().isVec() {
				g.op("local.get", archetype)
				g.op("i32.const", place)
				g.op("i32.add")
				g.callKernel("ad_vstore:%d", f.Value.typ().lanes())
			}
			g.filled(f.Value, func() {
				g.op("local.get", archetype)
				g.op("i32.const", place)
				g.op("i32.add")
			})
		}
		g.op("local.get", archetype)
		g.release(Boolean, archetype)
	case *Ident:
		switch {
		case e.Var != nil:
			g.getVar(e.Var)
			if e.Var.Global && g.archetypes[e.Var.Type] {
				g.call("made") // a ritual may run before the variable has its value
			}
		case e.Name == "NaN":
			g.f64(math.NaN())
		default:
			g.f64(math.Inf(1))
		}
	case *Unary:
		switch e.Op {
		case "!":
			g.cond(e.X)
			g.op("i32.eqz")
		case "-":
			g.expr(e.X)
			if e.T.isVec() {
				g.op("f32x4.neg")
			} else if e.T.isTensor() || e.T == Mat4 {
				reuse := 0
				if isFresh(e.X) {
					reuse = 1
				}
				g.op("i32.const", reuse)
				g.callKernel("un:neg:%d", e.T.rank())
			} else if e.From == Int {
				x := g.temp(Boolean)
				g.toInt(true)
				g.op("local.set", x)
				g.op("i32.const", 0)
				g.op("local.get", x)
				g.op("i32.sub")
				g.op("f64.convert_i32_s")
				g.release(Boolean, x)
			} else if e.From == Float {
				g.demote()
				g.op("f32.neg")
				g.op("f64.promote_f32")
			} else {
				g.op("f64.neg")
			}
		case "~":
			g.whole(e.X)
			g.op("i32.const", -1)
			g.op("i32.xor")
			g.op("f64.convert_i32_s")
		default: // unary plus on a number
			g.expr(e.X)
		}
	case *Binary:
		if (e.L.typ().isTensor() || e.R.typ().isTensor()) && isGridOp(e.Op) && e.T != String {
			g.gridBinary(e)
			return
		}
		if e.Op == "+" && e.T == String {
			g.wordsOf(e.L, "to_words")
			g.wordsOf(e.R, "to_words")
			g.call("concat")
			return
		}
		t := e.From
		if signOps[e.Op] != "" {
			t = shared32(e.L, e.R)
		}
		if (t == Int || t == Float && (numericOps[e.Op] != "" || e.Op == "**")) && e.L.typ() == Number && e.R.typ() == Number {
			g.push32(e.L, t)
			g.binary32(e.Op, t, e.R)
			return
		}
		if bitwiseOps[e.Op] != "" && e.T == Number {
			g.whole(e.L)
			g.whole(e.R)
			g.op(bitwiseOps[e.Op])
			if e.Op == ">>>" {
				g.op("f64.convert_i32_u")
			} else {
				g.op("f64.convert_i32_s")
			}
			return
		}
		g.binary(e.Op, e.L.typ(), e.R.typ(), func() { g.expr(e.L) }, func() { g.expr(e.R) })
	case *Logical:
		g.logical(e)
	case *Ternary:
		if e.From == Int && !g.taping {
			g.cond(e.Cond)
			g.op("if", valI32)
			g.whole(e.Then)
			g.op("else")
			g.whole(e.Else)
			g.op("end")
			g.op("f64.convert_i32_s")
			return
		}
		g.cond(e.Cond)
		g.op("if", int(valType(e.T)))
		g.expr(e.Then)
		g.op("else")
		g.expr(e.Else)
		g.op("end")
	case *Assign:
		g.assign(e, true)
	case *Update:
		g.update(e, true)
	case *Index:
		if e.Make != "" {
			g.makeGrid(e)
			return
		}
		g.expr(e.X)
		g.indices(e)
		if e.X.typ() == String {
			g.call("char_at")
		} else {
			g.address(e, false)
			g.loadElem(e.X.typ())
		}
	case *Member:
		if e.Flow != nil {
			g.flow(e.Flow)
			return
		}
		if e.Glyph >= 0 {
			g.op("i32.const", e.Glyph)
			return
		}
		if e.Field >= 0 {
			g.expr(e.X)
			g.load(e.T, g.placeOf(e))
			return
		}
		if e.Lanes != nil {
			g.expr(e.X)
			g.swizzle(e.Lanes)
			return
		}
		if v, ok := mathConst[e.Name]; ok {
			g.f64(v)
			return
		}
		g.expr(e.X)
		switch {
		case e.Name == "shape":
			g.callKernel("shape:%d", e.X.typ().rank())
			return
		case e.Name == "rows":
			g.op("i32.load", 12)
			g.op("f64.convert_i32_u")
			return
		case e.Name == "columns":
			g.op("i32.load", 16)
			g.op("f64.convert_i32_u")
			return
		}
		g.op("i32.load") // length, for strings and arrays alike
		g.op("f64.convert_i32_u")
	case *Call:
		g.callExpr(e)
	default:
		panic("unknown expression")
	}
}

func (g *generator) logical(e *Logical) {
	if e.Cond {
		g.cond(e.L)
		g.op("if", valI32)
		if e.Op == "&&" {
			g.cond(e.R)
			g.op("else")
			g.op("i32.const", 0)
		} else {
			g.op("i32.const", 1)
			g.op("else")
			g.cond(e.R)
		}
		g.op("end")
		return
	}
	// The result is one of the operands, as in JS.
	left := g.temp(e.T)
	g.expr(e.L)
	g.op("local.tee", left)
	g.truthy(e.L.typ())
	if e.Op != "&&" {
		g.op("i32.eqz")
	}
	g.op("if", int(valType(e.T)))
	g.expr(e.R)
	g.op("else")
	g.op("local.get", left)
	g.op("end")
	g.release(e.T, left)
}

var numericOps = map[string]string{
	"+": "f64.add", "-": "f64.sub", "*": "f64.mul", "/": "f64.div",
	"<": "f64.lt", ">": "f64.gt", "<=": "f64.le", ">=": "f64.ge", "===": "f64.eq", "!==": "f64.ne",
}

var bitwiseOps = map[string]string{
	"&": "i32.and", "|": "i32.or", "^": "i32.xor", "<<": "i32.shl", ">>": "i32.shr_s", ">>>": "i32.shr_u",
}

var signOps = map[string]string{ // comparisons of a strcmp result with zero
	"<": "i32.lt_s", ">": "i32.gt_s", "<=": "i32.le_s", ">=": "i32.ge_s", "===": "i32.eq", "!==": "i32.ne",
}

// binary emits an operator; left and right push the operands.
func (g *generator) binary(op string, l, r Type, left, right func()) {
	if op == "+" && (l == String || r == String) {
		left()
		g.toString(l, "to_words")
		right()
		g.toString(r, "to_words")
		g.call("concat")
		return
	}
	if l.isFixed() || r.isFixed() {
		g.smallBinary(op, l, r, left, right)
		return
	}
	left()
	if ins := bitwiseOps[op]; ins != "" {
		g.toInt(false)
		right()
		g.toInt(false)
		g.op(ins)
		if op == ">>>" {
			g.op("f64.convert_i32_u")
		} else {
			g.op("f64.convert_i32_s")
		}
		return
	}
	right()
	switch {
	case op == "%":
		g.call("mod")
	case op == "**":
		g.call("Math.pow")
	case l == Number:
		g.op(numericOps[op])
	case l == String:
		g.call("strcmp")
		g.op("i32.const", 0)
		g.op(signOps[op])
	default: // booleans and glyphs by value, arrays and archetypes by identity
		g.op(signOps[op])
	}
}

// compound emits the operator of += and the like; old pushes the value so far.
func (g *generator) compound(e *Assign, old func()) {
	if e.Call != nil {
		e.Call.Args[0].(*Held).get = old
		g.value(e.Call)
		return
	}
	if e.Target.typ() == String {
		old()
		g.wordsOf(e.Value, "to_words")
		g.call("concat")
		return
	}
	if g.taping && e.T.num() == Number && shared32(e.Target, e.Value) != Int && mathDerivatives[strings.ReplaceAll(e.Op, "**", "pow")].x != "" {
		g.arithOp(e.Op, old, func() { g.expr(e.Value) })
		return
	}
	if t := shared32(e.Target, e.Value); e.T == Number && (t == Int && e.Op != "/" && (numericOps[e.Op] != "" || bitwiseOps[e.Op] != "" && e.Op != ">>>" || e.Op == "%") ||
		t == Float && (numericOps[e.Op] != "" || e.Op == "**")) {
		old()
		g.binary32(e.Op, t, e.Value)
	} else {
		g.binary(e.Op, e.Target.typ(), e.Value.typ(), old, func() { g.expr(e.Value) })
	}
	if g.taping && e.T.num() == Number {
		g.noCell()
	}
}

func (g *generator) assign(e *Assign, want bool) {
	if e.Op != "" && e.Call == nil && e.T.isTensor() { // the left side holds the result
		g.expr(e.Target)
		if g.taping {
			target := g.temp(Boolean)
			value := g.temp(e.Value.typ())
			g.op("local.tee", target)
			g.noCell()
			g.expr(e.Value)
			g.op("local.tee", value)
			g.op("local.get", target)
			if e.Value.typ() == Number {
				g.op("i32.const", 0)
			} else {
				g.op("local.get", value)
			}
			g.callKernel("ad_change")
			g.release(Boolean, target)
			g.release(e.Value.typ(), value)
			g.quiet = true
		} else {
			g.expr(e.Value)
		}
		g.gridOp(e.Op, e.T, e.Value.typ(), 1|4)
		g.quiet = false
		if !want {
			g.op("drop")
		}
		g.notify(arraySource(e.T))
		return
	}
	round := func() { // the value may not be meant for this place yet
		if e.Op != "" || e.Value.from() != e.Target.as() && !(e.Target.as() == Int && e.Value.from().isWhole()) {
			g.narrow(e.Target.as())
		}
	}
	target, lane := e.Target, -1
	if m, ok := target.(*Member); ok && m.Lanes != nil {
		target, lane = m.X, m.Lanes[0]
		if id, ok := target.(*Ident); ok {
			g.setLane(e, id.Var, lane, round, want)
			return
		}
	}
	if id, ok := target.(*Ident); ok {
		if e.Op == "" {
			g.expr(e.Value)
		} else {
			g.compound(e, func() {
				g.getVar(id.Var)
				if g.taping && !id.Var.Global && id.Var.Type.celled() {
					g.setCell(g.cellOf(id.Var))
				} else if g.taping {
					g.noCell()
				}
			})
		}
		round()
		g.keepCell(id.Var)
		g.putVar(id.Var)
		if want {
			g.getVar(id.Var)
		}
		g.notifyVar(id.Var)
		return
	}
	if m, ok := target.(*Member); ok {
		place, t := g.placeOf(m), m.T
		load, store := func() { g.load(t, place) }, func() { g.store(t, place) }
		if lane >= 0 {
			place, t = place+4*lane, Number
			load, store = func() { g.laneAt(place) }, func() { g.storeElem("float[]", place) }
		}
		archetype, val := g.temp(Boolean), g.temp(t)
		g.expr(m.X)
		g.op("local.tee", archetype)
		if e.Op == "" {
			g.expr(e.Value)
		} else {
			g.compound(e, func() {
				g.op("local.get", archetype)
				load()
				if g.taping && t.celled() {
					g.op("local.get", archetype)
					g.op("i32.const", place)
					g.op("i32.add")
					if t.isVec() {
						g.callKernel("ad_vfield:%d", t.lanes())
					} else {
						g.callKernel("ad_field")
					}
				}
			})
		}
		round()
		if want {
			g.op("local.tee", val)
		}
		store()
		if g.taping && t.celled() {
			g.op("local.get", archetype)
			g.op("i32.const", place)
			g.op("i32.add")
			if t.isVec() {
				g.callKernel("ad_vstore:%d", t.lanes())
			} else {
				g.callKernel("ad_store")
			}
		}
		if want {
			g.op("local.get", val)
		}
		g.escapes(m.T, func() {
			g.op("local.get", archetype)
			g.op("i32.const", place)
			g.op("i32.add")
		})
		g.notifyField(m)
		g.release(Boolean, archetype)
		g.release(t, val)
		return
	}
	ix := target.(*Index)
	t, kind := ix.X.typ(), ix.T
	load, store := func() { g.loadElem(t) }, func() { g.storeElem(t, 0) }
	if lane >= 0 {
		kind = Number
		load, store = func() { g.laneAt(4 * lane) }, func() { g.storeElem("float[]", 4*lane) }
	}
	small := Type("") // the value does not need more bits than its place
	if !want && !g.taping && lane < 0 && (t.elem() == Float || t.elem().isWhole()) {
		small, kind = t.elem(), Boolean
		if small == Float {
			kind = single
		}
	}
	learns := g.taping && (t.elem() == Float || ix.T.isVec())
	arr, val := g.temp(t), g.temp(kind)
	g.expr(ix.X)
	g.op("local.set", arr)
	var at []int
	indices := append([]Expr{ix.I}, ix.More...)
	if _, _, ok := g.counterOf(ix); ok {
		indices = nil
	}
	at32 := Number
	if g.hasWhole(ix) {
		at32 = Boolean
	}
	for _, x := range indices {
		i := g.temp(at32)
		if at32 == Boolean {
			g.whole(x)
		} else {
			g.expr(x)
		}
		g.op("local.set", i)
		at = append(at, i)
	}
	address := func(writes bool) {
		g.op("local.get", arr)
		for _, i := range at {
			g.op("local.get", i)
		}
		g.address(ix, writes)
	}
	if e.Op == "" && small == Float {
		g.single(e.Value)
		g.op("f64.promote_f32")
	} else if e.Op == "" && small != "" {
		g.whole(e.Value)
		g.op("f64.convert_i32_s")
	} else if e.Op == "" {
		g.expr(e.Value)
	} else {
		g.compound(e, func() {
			address(false)
			if !learns {
				load()
				if g.taping {
					g.noCell()
				}
				return
			}
			p := g.temp(Boolean)
			g.op("local.tee", p)
			load()
			if ix.T == Number {
				g.elemCell(t, arr, p)
			} else {
				g.op("local.get", p)
				if lane >= 0 {
					g.op("i32.const", 4*lane)
					g.op("i32.add")
					g.callKernel("ad_field")
				} else {
					g.callKernel("ad_vfield:%d", ix.T.lanes())
				}
			}
			g.release(Boolean, p)
		})
	}
	if g.taping && ix.T == Number && t.elem() != Float {
		g.callKernel("ad_still")
	}
	if learns && ix.T.isVec() && t.isArray() { // it must not become longer
		g.op("local.get", arr)
		g.op("local.get", at[0])
		if at32 == Boolean {
			g.op("f64.convert_i32_s")
		}
		g.callKernel("ad_stays")
	}
	if want {
		round() // otherwise storing it does
	}
	if small == Float {
		g.demote()
	} else if small != "" {
		g.toInt(false)
	}
	g.op("local.set", val)
	// Only now compute the address: evaluating the value may have moved the data.
	g.quiet = learns
	address(lane < 0)
	g.quiet = false
	if learns { // see "Into arrays" in gradients.go
		p := g.temp(Boolean)
		g.op("local.tee", p)
		g.op("local.get", val)
		store()
		g.op("local.get", arr)
		g.op("local.get", p)
		if lane >= 0 {
			g.op("i32.const", 4*lane)
			g.op("i32.add")
		}
		switch {
		case ix.T == Number:
			g.callKernel("ad_enter")
		case lane >= 0:
			g.callKernel("ad_enter_vec:0")
		default:
			g.callKernel("ad_enter_vec:%d", ix.T.lanes())
		}
		g.release(Boolean, p)
	} else if g.regions && g.isPointer(ix.T) {
		slot := g.temp(Boolean)
		g.op("local.tee", slot)
		g.op("local.get", val)
		g.storeElem(t, 0)
		g.escapes(ix.T, func() { g.op("local.get", slot) })
		g.release(Boolean, slot)
	} else if small != "" {
		g.op("local.get", val)
		g.op(map[Type]string{Float: "f32.store", Int: "i32.store", Byte: "i32.store8", Tiny: "i32.store8"}[small])
	} else {
		g.op("local.get", val)
		store()
	}
	if want {
		g.op("local.get", val)
	}
	g.notify(arraySource(t))
	g.release(t, arr)
	for _, i := range at {
		g.release(at32, i)
	}
	g.release(kind, val)
}

// laneAt reads a lane of a small vector in memory.
func (g *generator) laneAt(offset int) {
	g.op("f32.load", offset)
	g.op("f64.promote_f32")
}

// laneCell sets the cell of a lane of a variable.
func (g *generator) laneCell(v *Var, lane int) {
	if v.Global {
		g.noCell()
		return
	}
	g.op("local.get", g.cellOf(v))
	g.callKernel("ad_lane:%d", lane)
}

// setLane assigns to a lane of a variable.
func (g *generator) setLane(e *Assign, v *Var, lane int, round func(), want bool) {
	val := g.temp(Number)
	if e.Op == "" {
		g.expr(e.Value)
	} else {
		g.compound(e, func() {
			g.getVar(v)
			g.getLane(lane)
			if g.taping {
				g.laneCell(v, lane)
			}
		})
	}
	round()
	g.op("local.set", val)
	if g.taping {
		cell := g.temp(Boolean)
		g.loadCell(cell)
		if v.Global {
			g.op("i32.const", 0)
		} else {
			g.op("local.get", g.cellOf(v))
		}
		g.op("local.get", cell)
		g.callKernel("ad_with:%d", lane)
		g.keepCell(v)
		g.setCell(cell)
		g.release(Boolean, cell)
	}
	g.getVar(v)
	g.op("local.get", val)
	g.demote()
	g.op("f32x4.replace_lane", lane)
	g.setVar(v)
	if want {
		g.op("local.get", val)
	}
	g.release(Number, val)
	g.notifyVar(v)
}

func (g *generator) update(e *Update, want bool) {
	step := func() {
		if e.Target.as() == Int {
			g.toInt(true)
			g.op("i32.const", 1)
			g.op(map[string]string{"+": "i32.add", "-": "i32.sub"}[e.Op])
			g.op("f64.convert_i32_s")
			return
		}
		g.f64(1)
		g.op(numericOps[e.Op])
		g.narrow(e.Target.as())
	}
	if id, ok := e.Target.(*Ident); ok {
		g.getVar(id.Var)
		if want && !e.Prefix {
			g.getVar(id.Var)
		}
		step()
		g.setVar(id.Var) // its cell stays the same
		if want && e.Prefix {
			g.getVar(id.Var)
		}
		g.notifyVar(id.Var)
		return
	}
	target, lane := e.Target, -1
	if m, ok := target.(*Member); ok && m.Lanes != nil {
		target, lane = m.X, m.Lanes[0]
		if id, ok := target.(*Ident); ok {
			one := &Assign{exprBase: e.exprBase, Op: e.Op, Target: e.Target, Value: numLit(1)}
			if want && !e.Prefix {
				g.getVar(id.Var)
				g.getLane(lane)
			}
			g.setLane(one, id.Var, lane, func() { g.narrow(Float) }, want && e.Prefix)
			if g.taping && want {
				g.laneCell(id.Var, lane)
			}
			return
		}
	}
	addr, old := g.temp(Boolean), g.temp(Number)
	var changed source
	of := Type("number[]") // how the number is stored
	if m, ok := target.(*Member); ok {
		changed = fieldSource(m.X.typ(), m.Name)
		g.expr(m.X)
		g.op("i32.const", g.placeOf(m))
		g.op("i32.add")
	} else {
		ix := target.(*Index)
		of = ix.X.typ()
		changed = arraySource(of)
		g.expr(ix.X)
		if g.taping && of.elem() == Float { // the cells stay the same
			arr := g.temp(Boolean)
			g.op("local.tee", arr)
			g.op("local.get", arr)
			g.callKernel("ad_change_in")
			g.release(Boolean, arr)
		}
		g.indices(ix)
		g.address(ix, false)
	}
	if lane >= 0 {
		of = "float[]"
		g.op("i32.const", 4*lane)
		g.op("i32.add")
	}
	g.op("local.tee", addr)
	g.op("local.get", addr)
	g.loadElem(of)
	g.op("local.tee", old)
	step()
	g.storeElem(of, 0)
	if want {
		g.op("local.get", old)
		if e.Prefix {
			step()
		}
	}
	if _, ok := e.Target.(*Member); ok && g.taping && want {
		g.op("local.get", addr)
		g.callKernel("ad_field")
	}
	g.notify(changed)
	g.release(Boolean, addr)
	g.release(Number, old)
}

// concat joins the string forms of the expressions.
func (g *generator) concat(parts []Expr, between, how string) {
	if len(parts) == 0 {
		g.ascii("")
	}
	for i, x := range parts {
		if i > 0 && between != "" {
			g.ascii(between)
			g.call("concat")
		}
		g.wordsOf(x, how)
		if i > 0 {
			g.call("concat")
		}
	}
}

// formatOf returns "json", "toml" or "csv".
func formatOf(e *Call) string {
	format, _, _ := strings.Cut(e.Builtin, ".")
	return strings.ToLower(strings.TrimPrefix(format, "$"))
}

// separator pushes the last argument of the imports for TOML and CSV.
func (g *generator) separator(e *Call) {
	switch {
	case len(e.Args) == 2:
		g.expr(e.Args[1])
	case formatOf(e) == "csv":
		g.ascii(",")
	case formatOf(e) == "toml":
		g.op("i32.const", 0)
	}
}

func (g *generator) callExpr(e *Call) {
	if e.Builtin == "recall" && g.taping {
		call := e.Flow.Out.(*Call)
		g.tapeCall(call.Fn, len(call.Args), true, func(i int) { g.expr(call.Args[i]) })
		return
	}
	if e.Flow != nil {
		g.flow(e.Flow)
		return
	}
	if e.Fn != nil && g.taping {
		g.tapeCall(e.Fn, len(e.Args), false, func(i int) { g.expr(e.Args[i]) })
		if e.Fn.Declared && e.T.celled() {
			g.noCell()
		}
		return
	}
	if e.Fn != nil {
		for _, a := range e.Args {
			g.expr(a)
			if e.Fn.Declared {
				g.boxed(a.typ())
			}
		}
		g.callUser(e.Fn)
		g.checkFault(e.Fn)
		return
	}
	if name, ok := strings.CutPrefix(e.Builtin, "Math."); ok {
		if e.From != "" && (!g.taping || e.From == Int) {
			g.math32(e, name)
			return
		}
		for i, a := range e.Args {
			g.expr(a)
			if i > 0 && mathNative[name] != "" { // variadic min and max
				g.op(mathNative[name])
			}
		}
		if mathNative[name] == "" {
			g.call(e.Builtin)
		} else if name != "min" && name != "max" {
			g.op(mathNative[name])
		}
		return
	}
	if strings.HasPrefix(e.Builtin, "grid.") {
		g.gridCall(e)
		return
	}
	if strings.HasPrefix(e.Builtin, "lane.") {
		g.laneCall(e)
		return
	}
	switch e.Builtin {
	case "pack":
		switch {
		case e.T.isVec():
			g.packing(e.Args, nil)
		case len(e.Args) == 1:
			g.expr(e.Args[0])
			if e.Args[0].typ() != Mat4 {
				g.callKernel("check4")
				g.callKernel("copy:2:2")
			}
		case g.taping:
			g.tapeRows(e.Args)
		default:
			for _, a := range e.Args {
				g.expr(a)
			}
			g.callKernel("rows4")
		}
		return
	case "$room":
		g.room(e)
		return
	case "$onCard":
		g.op("i32.const", 0)
		return
	case "$hit", "$swap": // only shaders get here
		g.op("unreachable")
		return
	case "$behold": // the host looks where the list is
		g.expr(e.Args[0])
		g.expr(e.Args[1])
		g.op("i32.trunc_sat_f64_s")
		g.call("behold")
		return
	case "gradient", "zeros", "descend", "adam":
		g.learningCall(e)
		return
	case "console.log":
		g.concat(e.Args, " ", "val_to_str")
		g.call("log")
		return
	case "tell": // like console.log, but archetypes are TOML, on lines of their own
		isTOML := func(x Expr) bool { c, ok := x.(*Call); return ok && c.Builtin == "$toml" }
		if len(e.Args) == 0 {
			g.ascii("")
		}
		for i, x := range e.Args {
			if i > 0 {
				if isTOML(x) || isTOML(e.Args[i-1]) {
					g.ascii("\n")
				} else {
					g.ascii(" ")
				}
				g.call("concat")
			}
			g.wordsOf(x, "val_to_str")
			if i > 0 {
				g.call("concat")
			}
		}
		g.call("log")
		return
	case "String":
		g.wordsOf(e.Args[0], "to_words")
		return
	case "mirror":
		g.expr(e.Args[0])
		g.typeIndex(e.T)
		g.call("mirror")
		return
	case "Number":
		g.expr(e.Args[0])
		g.call("str_to_num")
		return
	case "isNaN":
		x := g.temp(Number)
		g.expr(e.Args[0])
		g.op("local.tee", x)
		g.op("local.get", x)
		g.op("f64.ne")
		g.release(Number, x)
		return
	case "JSON.imprint", "TOML.imprint", "CSV.imprint", "SAFETENSORS.imprint", "$toml":
		t := e.Args[0].typ()
		val, slot := g.temp(t), g.temp(Boolean)
		g.expr(e.Args[0])
		g.op("local.set", val)
		g.op("i32.const", 8*t.slots())
		g.call("alloc")
		g.op("local.tee", slot)
		g.op("local.get", val)
		g.store(t, 0)
		g.op("local.get", slot)
		g.typeIndex(t)
		g.separator(e)
		g.call("to_" + formatOf(e))
		if e.Builtin == "$toml" { // without the last newline
			g.op("local.tee", slot)
			g.f64(0)
			g.op("local.get", slot)
			g.op("i32.load")
			g.op("f64.convert_i32_u")
			g.f64(1)
			g.op("f64.sub")
			g.call("substring")
		}
		g.release(Boolean, slot)
		g.release(t, val)
		return
	case "JSON.parse", "TOML.parse", "CSV.parse", "SAFETENSORS.parse":
		g.expr(e.Args[0])
		g.typeIndex(e.T)
		g.separator(e)
		g.call("parse_" + formatOf(e))
		g.checkFault(&Func{Falters: String})
		g.load(e.T, 0)
		return
	}
	recv := e.Callee.(*Member).X
	switch e.Builtin {
	case "string.charCodeAt":
		g.expr(recv)
		g.expr(e.Args[0])
		g.call("char_code_at")
	case "string.substring":
		g.expr(recv)
		g.expr(e.Args[0])
		if len(e.Args) == 2 {
			g.expr(e.Args[1])
		} else {
			g.f64(math.Inf(1))
		}
		g.call("substring")
	case "array.join":
		g.expr(recv)
		if len(e.Args) == 1 {
			g.expr(e.Args[0])
		} else {
			g.ascii(",")
		}
		g.callKernel("words_join")
	case "String.fromCharCode":
		g.expr(e.Args[0])
		g.callKernel("words_units")
	case "string.split":
		g.expr(recv)
		g.expr(e.Args[0])
		g.call("split")
	case "array.push":
		t := e.Args[0].typ()
		arr, val := g.temp(Boolean), g.temp(t)
		g.expr(recv)
		g.op("local.set", arr)
		g.expr(e.Args[0]) // before reserving the slot: it may push to the same array
		g.op("local.set", val)
		if g.taping && t == Number && recv.typ().elem() != Float {
			g.callKernel("ad_still")
		}
		if g.taping && t.isVec() {
			g.op("local.get", arr)
			g.callKernel("ad_touch")
		}
		g.op("local.get", arr)
		g.arr("slot", recv.typ())
		if g.regions && g.isPointer(t) {
			slot := g.temp(Boolean)
			g.op("local.tee", slot)
			g.op("local.get", val)
			g.store(t, 0)
			g.escapes(t, func() { g.op("local.get", slot) })
			g.release(Boolean, slot)
		} else {
			g.op("local.get", val)
			g.storeElem(recv.typ(), 0)
		}
		g.op("local.get", arr)
		g.op("i32.load")
		g.op("f64.convert_i32_u")
		g.notify(arraySource(recv.typ()))
		g.release(Boolean, arr)
		g.release(t, val)
	case "array.pop":
		g.expr(recv)
		if g.taping && recv.typ().elem().isVec() {
			arr := g.temp(Boolean)
			g.op("local.tee", arr)
			g.noCell()
			g.op("local.get", arr)
			g.callKernel("ad_touch")
			g.release(Boolean, arr)
		}
		g.arr("pop", recv.typ())
		g.loadElem(recv.typ())
		g.notify(arraySource(recv.typ()))
	default:
		panic("unknown builtin " + e.Builtin)
	}
}
