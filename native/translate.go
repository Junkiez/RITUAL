//go:build llvm22

package native

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"tinygo.org/x/go-llvm"
)

// translator turns the functions of a program into those of an LLVM module.
//
// Locals, and the results of blocks, get a place on the stack, because LLVM itself
// turns those into registers. A v128 is always <4 x i32> here, and instructions see
// it as they need it.
type translator struct {
	p   *program
	ctx llvm.Context
	m   llvm.Module
	b   llvm.Builder

	i1, i8, i16, i32, i64, f32, f64, ptr, void llvm.Type
	ints, shorts, bytes, longs                 llvm.Type // vectors
	floats, doubles                            llvm.Type

	funcs, globals []llvm.Value
	types          []llvm.Type // of funcs
	known          map[string]llvm.Value
	base, pages    llvm.Value // global variables of runtime.c
	constant       int        // the kind of metadata for what never changes
	empty          llvm.Metadata

	// The function at hand:
	f      llvm.Value
	memory llvm.Value // where address 0 is
	locals []llvm.Value
	kinds  []byte
	stack  []llvm.Value
	frames []frame
	trap   llvm.BasicBlock
	entry  llvm.BasicBlock
}

// frame is an open block.
type frame struct {
	loop   bool
	to     llvm.BasicBlock // where a branch goes
	after  llvm.BasicBlock
	orElse llvm.BasicBlock // of an if, until its else
	kind   byte
	result llvm.Value // its place, if there is one
	height int        // of the stack outside
	dead   bool       // whether the block itself is never reached
}

func translate(ctx llvm.Context, m llvm.Module, p *program, opts Options) (err error) {
	defer func() {
		if e := recover(); e != nil {
			bad, ok := e.(error)
			if !ok || bad != errBad {
				if _, ok := e.(unknown); !ok {
					panic(e)
				}
			}
			err = bad
		}
	}()
	t := &translator{p: p, ctx: ctx, m: m, b: ctx.NewBuilder(), known: map[string]llvm.Value{}}
	defer t.b.Dispose()
	t.i1, t.i8, t.i16, t.i32, t.i64 = ctx.Int1Type(), ctx.Int8Type(), ctx.Int16Type(), ctx.Int32Type(), ctx.Int64Type()
	t.f32, t.f64, t.void = ctx.FloatType(), ctx.DoubleType(), ctx.VoidType()
	t.ptr = llvm.PointerType(t.i8, 0)
	t.ints, t.shorts, t.bytes, t.longs = llvm.VectorType(t.i32, 4), llvm.VectorType(t.i16, 8), llvm.VectorType(t.i8, 16), llvm.VectorType(t.i64, 2)
	t.floats, t.doubles = llvm.VectorType(t.f32, 4), llvm.VectorType(t.f64, 2)
	t.constant, t.empty = ctx.MDKindID("invariant.load"), ctx.MDNode(nil)

	t.base = llvm.AddGlobal(m, t.ptr, "ritual_memory")
	t.pages = llvm.AddGlobal(m, t.i32, "ritual_pages")
	data := llvm.AddGlobal(m, llvm.ArrayType(t.i8, len(p.data)), "ritual_data")
	data.SetInitializer(ctx.ConstString(string(p.data), false))
	data.SetGlobalConstant(true)
	waits := uint32(0)
	if p.about.Main {
		waits = 1
	}
	for name, v := range map[string]uint32{"ritual_data_size": uint32(len(p.data)), "ritual_first_pages": p.pages, "ritual_main_waits": waits} {
		g := llvm.AddGlobal(m, t.i32, name)
		g.SetInitializer(t.int(v))
		g.SetGlobalConstant(true)
	}
	for i, g := range p.globals {
		v := llvm.AddGlobal(m, t.typeOf(g.kind), fmt.Sprint("global", i))
		v.SetInitializer(llvm.ConstNull(t.typeOf(g.kind)))
		if g.kind == i32 {
			v.SetInitializer(t.int(g.init))
		}
		v.SetLinkage(llvm.InternalLinkage)
		t.globals = append(t.globals, v)
	}
	for i, f := range p.funcs {
		typ := t.signature(f.sig)
		name := symbol(f)
		if f.module == "" {
			name = fmt.Sprintf("%s.%d", f.name, i) // names need not be unique
		}
		v := llvm.AddFunction(m, name, typ)
		if f.module == "" {
			v.SetLinkage(llvm.InternalLinkage)
			v.SetFunctionCallConv(llvm.FastCallConv)
		} else if f.name == "doom" || f.name == "fail" {
			t.never(v)
		}
		t.funcs, t.types = append(t.funcs, v), append(t.types, typ)
	}
	for i, f := range p.funcs {
		if f.module == "" {
			t.function(i, f)
		} else if f.module == "env" && slices.Contains(absent, f.name) && !opts.usesCard() {
			t.refuse(i, f)
		}
	}
	t.door("ritual_main", "$main")
	t.door("ritual_alloc", "$alloc")
	t.door("ritual_deadline", "$deadline")
	t.door("ritual_run", "$run")
	for id, c := range p.about.Chants {
		if opts.usesCard() && c.Saved > 0 {
			t.door(fmt.Sprint("ritual_redo_", id), fmt.Sprint("$redo", id))
		}
	}
	if i := p.multiplies(); i >= 0 {
		v := llvm.AddFunction(m, "ritual_mm", t.types[i])
		t.b.SetInsertPointAtEnd(ctx.AddBasicBlock(v, ""))
		t.b.CreateCall(t.types[i], t.funcs[i], v.Params(), "").SetInstructionCallConv(llvm.FastCallConv)
		t.b.CreateRetVoid()
	}
	t.roots()
	return nil
}

// roots lets runtime.c read and change the end of the heap and the global variables that
// hold addresses, without having the addresses of those. If it did, every write to
// memory could change them, as far as LLVM knows.
func (t *translator) roots() {
	all := []llvm.Value{t.root(0)}
	for _, g := range (&tables{p: t.p, ids: map[string]int{}}).roots() {
		all = append(all, t.root(g.Index))
	}
	typ := llvm.FunctionType(t.void, []llvm.Type{t.ptr}, false)
	for _, name := range []string{"ritual_save", "ritual_restore"} {
		f := llvm.AddFunction(t.m, name, typ)
		t.b.SetInsertPointAtEnd(t.ctx.AddBasicBlock(f, ""))
		for i, g := range all {
			at := t.b.CreateGEP(t.i32, f.Param(0), []llvm.Value{t.int(uint32(i))}, "")
			if name == "ritual_save" {
				t.b.CreateStore(t.b.CreateLoad(t.i32, g, ""), at)
			} else {
				t.b.CreateStore(t.b.CreateLoad(t.i32, at, ""), g)
			}
		}
		t.b.CreateRetVoid()
	}
}

func (t *translator) root(index int) llvm.Value {
	i, ok := t.p.shown[fmt.Sprint("$.", index)]
	if !ok || i >= len(t.globals) || t.p.globals[i].kind != i32 {
		panic(errBad)
	}
	return t.globals[i]
}

// unknown is an instruction that the translator does not have.
type unknown string

func (u unknown) Error() string { return string(u) }

// door lets runtime.c call an exported function.
func (t *translator) door(name, export string) {
	i, ok := t.p.exports[export]
	if !ok {
		panic(errBad)
	}
	typ := t.types[i]
	if export == "$main" {
		typ = llvm.FunctionType(t.i32, nil, false)
	}
	v := llvm.AddFunction(t.m, name, typ)
	t.b.SetInsertPointAtEnd(t.ctx.AddBasicBlock(v, ""))
	if export == "$run" && len(t.p.about.Frames) < 2 { // no ritual waits, so LLVM can leave out all that is for them
		t.b.CreateRetVoid()
		return
	}
	call := t.b.CreateCall(t.types[i], t.funcs[i], v.Params(), "")
	call.SetInstructionCallConv(llvm.FastCallConv)
	switch {
	case typ.ReturnType() == t.void:
		t.b.CreateRetVoid()
	case t.types[i].ReturnType() == t.void: // $main, if it does not wait
		t.b.CreateRet(t.int(0))
	default:
		t.b.CreateRet(call)
	}
}

// refuse makes an import that does nothing, and says so with 0.
func (t *translator) refuse(i int, f function) {
	v := t.funcs[i]
	v.SetLinkage(llvm.InternalLinkage)
	t.b.SetInsertPointAtEnd(t.ctx.AddBasicBlock(v, ""))
	if len(f.sig.results) == 0 {
		t.b.CreateRetVoid()
	} else {
		t.b.CreateRet(t.int(0))
	}
}

func (t *translator) never(f llvm.Value) {
	f.AddFunctionAttr(t.ctx.CreateEnumAttribute(llvm.AttributeKindID("noreturn"), 0))
	f.AddFunctionAttr(t.ctx.CreateEnumAttribute(llvm.AttributeKindID("cold"), 0))
}

func (t *translator) typeOf(kind byte) llvm.Type {
	switch kind {
	case i32:
		return t.i32
	case i64:
		return t.i64
	case f32:
		return t.f32
	case f64:
		return t.f64
	case v128:
		return t.ints
	}
	panic(errBad)
}

func (t *translator) signature(s signature) llvm.Type {
	var params []llvm.Type
	for _, k := range s.params {
		params = append(params, t.typeOf(k))
	}
	result := t.void
	if len(s.results) > 1 {
		panic(errBad)
	} else if len(s.results) == 1 {
		result = t.typeOf(s.results[0])
	}
	return llvm.FunctionType(result, params, false)
}

func (t *translator) int(v uint32) llvm.Value  { return llvm.ConstInt(t.i32, uint64(v), false) }
func (t *translator) long(v uint64) llvm.Value { return llvm.ConstInt(t.i64, v, false) }

// call calls a function of LLVM or runtime.c by its name.
func (t *translator) call(name string, result llvm.Type, args ...llvm.Value) llvm.Value {
	var params []llvm.Type
	for _, a := range args {
		params = append(params, a.Type())
	}
	typ := llvm.FunctionType(result, params, false)
	f, ok := t.known[name]
	if !ok {
		f = llvm.AddFunction(t.m, name, typ)
		t.known[name] = f
		if name == "ritual_trap" {
			t.never(f)
		}
	}
	return t.b.CreateCall(typ, f, args, "")
}

func (t *translator) push(v llvm.Value) { t.stack = append(t.stack, v) }

func (t *translator) pop() llvm.Value {
	least := 0
	if len(t.frames) > 0 {
		least = t.frames[len(t.frames)-1].height
	}
	if len(t.stack) <= least {
		panic(errBad)
	}
	v := t.stack[len(t.stack)-1]
	t.stack = t.stack[:len(t.stack)-1]
	return v
}

// place makes room on the stack of the processor. It has to be at the start of the
// function, or a loop would take more each time.
func (t *translator) place(typ llvm.Type) llvm.Value {
	here := t.b.GetInsertBlock()
	if first := t.entry.FirstInstruction(); !first.IsNil() {
		t.b.SetInsertPointBefore(first)
	} else {
		t.b.SetInsertPointAtEnd(t.entry)
	}
	v := t.b.CreateAlloca(typ, "")
	t.b.SetInsertPointAtEnd(here)
	return v
}

func (t *translator) block(name string) llvm.BasicBlock { return t.ctx.AddBasicBlock(t.f, name) }

func (t *translator) function(index int, f function) {
	t.f = t.funcs[index]
	t.entry = t.block("")
	t.b.SetInsertPointAtEnd(t.entry)
	t.trap = llvm.BasicBlock{}
	t.locals, t.stack, t.frames = nil, nil, nil
	t.kinds = append(append([]byte{}, f.sig.params...), f.locals...)
	for i, k := range t.kinds {
		v := t.b.CreateAlloca(t.typeOf(k), "")
		t.locals = append(t.locals, v)
		if i >= len(f.sig.params) {
			t.b.CreateStore(llvm.ConstNull(t.typeOf(k)), v)
		} else {
			t.b.CreateStore(t.f.Param(i), v)
		}
	}
	t.memory = t.b.CreateLoad(t.ptr, t.base, "memory")
	t.memory.SetMetadata(t.constant, t.empty)

	kind := byte(none)
	if len(f.sig.results) == 1 {
		kind = f.sig.results[0]
	}
	t.open(frame{kind: kind})
	r := &reader{f.body}
	for live := true; len(t.frames) > 0; {
		live = t.instruction(r, live)
	}
	if len(r.b) != 0 {
		panic(errBad)
	}
	if kind == none {
		t.b.CreateRetVoid()
	} else {
		t.b.CreateRet(t.pop())
	}
	if !t.trap.IsNil() {
		t.b.SetInsertPointAtEnd(t.trap)
		t.call("ritual_trap", t.void)
		t.b.CreateUnreachable()
	}
}

// open begins a block; the block of LLVM after it is made here.
func (t *translator) open(f frame) {
	f.height = len(t.stack)
	f.after = t.block("")
	if f.to.IsNil() {
		f.to = f.after
	}
	if f.kind != none {
		f.result = t.place(t.typeOf(f.kind))
	}
	t.frames = append(t.frames, f)
}

// leave goes to the end of a block with the result that is on top, which stays there.
func (t *translator) carry(f *frame) {
	if f.kind != none && !f.loop {
		v := t.pop()
		t.push(v)
		t.b.CreateStore(v, f.result)
	}
}

func (t *translator) label(depth uint32) *frame {
	if int(depth) >= len(t.frames) {
		panic(errBad)
	}
	return &t.frames[len(t.frames)-1-int(depth)]
}

// trapIf stops the program if the condition holds.
func (t *translator) trapIf(c llvm.Value) {
	if t.trap.IsNil() {
		t.trap = t.block("trap")
	}
	on := t.block("")
	t.b.CreateCondBr(c, t.trap, on)
	t.b.SetInsertPointAtEnd(on)
}

func (t *translator) isSet(v llvm.Value) llvm.Value {
	return t.b.CreateICmp(llvm.IntNE, v, t.int(0), "")
}

func (t *translator) pushBool(v llvm.Value) { t.push(t.b.CreateZExt(v, t.i32, "")) }

func (t *translator) popAs(typ llvm.Type) llvm.Value { return t.b.CreateBitCast(t.pop(), typ, "") }

func (t *translator) pushVector(v llvm.Value) { t.push(t.b.CreateBitCast(v, t.ints, "")) }

// address takes an address from the stack. Nothing can be outside of what runtime.c has reserved.
func (t *translator) address(offset uint32) llvm.Value {
	at := t.b.CreateZExt(t.pop(), t.i64, "")
	if offset != 0 {
		at = t.b.CreateNUWAdd(at, t.long(uint64(offset)), "")
	}
	return t.b.CreateInBoundsGEP(t.i8, t.memory, []llvm.Value{at}, "")
}

func (t *translator) load(r *reader, typ llvm.Type) llvm.Value {
	r.u32() // the alignment is only a hint
	v := t.b.CreateLoad(typ, t.address(r.u32()), "")
	v.SetAlignment(1)
	return v
}

func (t *translator) store(v llvm.Value, offset uint32) {
	t.b.CreateStore(v, t.address(offset)).SetAlignment(1)
}

// splat makes a vector with the same number in every lane.
func (t *translator) splat(v llvm.Value, n int) llvm.Value {
	one := llvm.Undef(llvm.VectorType(v.Type(), n))
	one = t.b.CreateInsertElement(one, v, t.int(0), "")
	return t.b.CreateShuffleVector(one, one, llvm.ConstNull(llvm.VectorType(t.i32, n)), "")
}

func (t *translator) pick(a, b llvm.Value, lanes ...int) llvm.Value {
	var mask []llvm.Value
	for _, l := range lanes {
		mask = append(mask, t.int(uint32(l)))
	}
	return t.b.CreateShuffleVector(a, b, llvm.ConstVector(mask, false), "")
}

// skip reads what follows an instruction that is never reached.
func (t *translator) skip(r *reader, op uint32) {
	switch {
	case op == 0x0c || op == 0x0d || op == 0x10 || op >= 0x20 && op <= 0x24:
		r.u32()
	case op >= 0x28 && op <= 0x3e:
		r.u32()
		r.u32()
	case op == 0x3f || op == 0x40:
		r.byte()
	case op == 0x41 || op == 0x42:
		r.signed()
	case op == 0x43:
		r.take(4)
	case op == 0x44:
		r.take(8)
	case op == 0xfc00+10:
		r.take(2)
	case op == 0xfc00+11:
		r.take(1)
	case op >= 0xfd00 && op <= 0xfd0b || op == 0xfd5c || op == 0xfd5d:
		r.u32()
		r.u32()
	case op == 0xfd0c || op == 0xfd0d:
		r.take(16)
	case op >= 0xfd15 && op <= 0xfd22:
		r.byte()
	case op >= 0xfd54 && op <= 0xfd5b:
		r.u32()
		r.u32()
		r.byte()
	}
}

// instruction translates the next one. "live" says whether it can be reached, and so
// does the result for the one that follows.
func (t *translator) instruction(r *reader, live bool) bool {
	b := t.b
	op := uint32(r.byte())
	if op == 0xfc || op == 0xfd {
		n := r.u32()
		if n > 0xff {
			panic(unknown(fmt.Sprintf("an instruction that native programs do not know: %#x %d", op, n)))
		}
		op = op<<8 | n
	}
	switch op {
	case 0x02, 0x03, 0x04: // block, loop, if
		f := frame{kind: r.byte(), loop: op == 0x03, dead: !live}
		if !live {
			f.height = len(t.stack)
			t.frames = append(t.frames, f)
			return false
		}
		var c llvm.Value
		if op == 0x04 {
			c = t.isSet(t.pop())
		}
		if f.loop {
			f.to = t.block("loop")
			b.CreateBr(f.to)
			b.SetInsertPointAtEnd(f.to)
		}
		if op == 0x04 {
			then := t.block("")
			f.orElse = t.block("")
			b.CreateCondBr(c, then, f.orElse)
			b.SetInsertPointAtEnd(then)
		}
		t.open(f)
		return true
	case 0x05: // else
		f := &t.frames[len(t.frames)-1]
		if f.dead {
			return false
		}
		if live {
			t.carry(f)
			b.CreateBr(f.after)
		}
		t.stack = t.stack[:f.height]
		b.SetInsertPointAtEnd(f.orElse)
		f.orElse = llvm.BasicBlock{}
		return true
	case 0x0b: // end
		f := t.frames[len(t.frames)-1]
		if f.dead {
			t.frames = t.frames[:len(t.frames)-1]
			return false
		}
		if live {
			if f.kind != none { // also for a loop, whose branches carry nothing
				b.CreateStore(t.pop(), f.result)
			}
			b.CreateBr(f.after)
		}
		if !f.orElse.IsNil() {
			b.SetInsertPointAtEnd(f.orElse)
			b.CreateBr(f.after)
		}
		t.stack = t.stack[:f.height]
		t.frames = t.frames[:len(t.frames)-1]
		b.SetInsertPointAtEnd(f.after) // without a way there, LLVM drops it
		if f.kind != none {
			t.push(b.CreateLoad(t.typeOf(f.kind), f.result, ""))
		}
		return true
	}
	if !live {
		t.skip(r, op)
		return false
	}

	switch op {
	case 0x00: // unreachable
		t.call("ritual_trap", t.void)
		b.CreateUnreachable()
		return false
	case 0x0c: // br
		f := t.label(r.u32())
		t.carry(f)
		b.CreateBr(f.to)
		return false
	case 0x0d: // br_if
		f := t.label(r.u32())
		c := t.isSet(t.pop())
		t.carry(f)
		on := t.block("")
		b.CreateCondBr(c, f.to, on)
		b.SetInsertPointAtEnd(on)
	case 0x0f: // return
		f := &t.frames[0]
		t.carry(f)
		b.CreateBr(f.to)
		return false
	case 0x10: // call
		i := r.u32()
		f := at(t.p.funcs, i)
		args := make([]llvm.Value, len(f.sig.params))
		for k := len(args) - 1; k >= 0; k-- {
			args[k] = t.pop()
		}
		v := b.CreateCall(t.types[i], t.funcs[i], args, "")
		if f.module == "" {
			v.SetInstructionCallConv(llvm.FastCallConv)
		}
		if len(f.sig.results) > 0 {
			t.push(v)
		}
	case 0x1a: // drop
		t.pop()
	case 0x1b: // select
		c := t.isSet(t.pop())
		y, x := t.pop(), t.pop()
		t.push(b.CreateSelect(c, x, y, ""))
	case 0x20: // local.get
		i := r.u32()
		t.push(b.CreateLoad(t.typeOf(at(t.kinds, i)), at(t.locals, i), ""))
	case 0x21: // local.set
		i := r.u32()
		b.CreateStore(t.pop(), at(t.locals, i))
	case 0x22: // local.tee
		i := r.u32()
		v := t.pop()
		b.CreateStore(v, at(t.locals, i))
		t.push(v)
	case 0x23: // global.get
		i := r.u32()
		t.push(b.CreateLoad(t.typeOf(at(t.p.globals, i).kind), t.globals[i], ""))
	case 0x24: // global.set
		i := r.u32()
		b.CreateStore(t.pop(), at(t.globals, i))

	case 0x28:
		t.push(t.load(r, t.i32))
	case 0x29:
		t.push(t.load(r, t.i64))
	case 0x2a:
		t.push(t.load(r, t.f32))
	case 0x2b:
		t.push(t.load(r, t.f64))
	case 0x2c: // i32.load8_s
		t.push(b.CreateSExt(t.load(r, t.i8), t.i32, ""))
	case 0x2d: // i32.load8_u
		t.push(b.CreateZExt(t.load(r, t.i8), t.i32, ""))
	case 0x2e: // i32.load16_s
		t.push(b.CreateSExt(t.load(r, t.i16), t.i32, ""))
	case 0x2f: // i32.load16_u
		t.push(b.CreateZExt(t.load(r, t.i16), t.i32, ""))
	case 0x36, 0x37, 0x38, 0x39: // i32.store and the others
		r.u32()
		v := t.pop()
		t.store(v, r.u32())
	case 0x3a, 0x3b: // i32.store8, i32.store16
		r.u32()
		v := b.CreateTrunc(t.pop(), map[uint32]llvm.Type{0x3a: t.i8, 0x3b: t.i16}[op], "")
		t.store(v, r.u32())
	case 0x3f: // memory.size
		r.byte()
		t.push(b.CreateLoad(t.i32, t.pages, ""))
	case 0x40: // memory.grow
		r.byte()
		t.push(t.call("ritual_grow", t.i32, t.pop()))
	case 0xfc00 + 10: // memory.copy
		r.take(2)
		n := b.CreateZExt(t.pop(), t.i64, "")
		from := t.address(0)
		to := t.address(0)
		t.call("llvm.memmove.p0.p0.i64", t.void, to, from, n, llvm.ConstInt(t.i1, 0, false))
	case 0xfc00 + 11: // memory.fill
		r.take(1)
		n := b.CreateZExt(t.pop(), t.i64, "")
		v := b.CreateTrunc(t.pop(), t.i8, "")
		to := t.address(0)
		t.call("llvm.memset.p0.i64", t.void, to, v, n, llvm.ConstInt(t.i1, 0, false))

	case 0x41:
		t.push(t.int(uint32(r.signed())))
	case 0x42:
		t.push(t.long(uint64(r.signed())))
	case 0x43:
		bits := llvm.ConstInt(t.i32, uint64(binary.LittleEndian.Uint32(r.take(4))), false)
		t.push(llvm.ConstBitCast(bits, t.f32))
	case 0x44:
		v := math.Float64frombits(binary.LittleEndian.Uint64(r.take(8)))
		t.push(llvm.ConstBitCast(t.long(math.Float64bits(v)), t.f64))

	case 0x45: // i32.eqz
		t.pushBool(b.CreateICmp(llvm.IntEQ, t.pop(), t.int(0), ""))
	case 0x50: // i64.eqz
		t.pushBool(b.CreateICmp(llvm.IntEQ, t.pop(), t.long(0), ""))

	case 0x67, 0x79: // clz
		x := t.pop()
		t.push(t.call("llvm.ctlz."+width(op == 0x79), x.Type(), x, llvm.ConstInt(t.i1, 0, false)))
	case 0x68, 0x7a: // ctz
		x := t.pop()
		t.push(t.call("llvm.cttz."+width(op == 0x7a), x.Type(), x, llvm.ConstInt(t.i1, 0, false)))
	case 0x69, 0x7b: // popcnt
		x := t.pop()
		t.push(t.call("llvm.ctpop."+width(op == 0x7b), x.Type(), x))

	case 0x8b, 0x99:
		t.math1("fabs", op >= 0x99)
	case 0x8c, 0x9a:
		t.push(b.CreateFNeg(t.pop(), ""))
	case 0x8d, 0x9b:
		t.math1("ceil", op >= 0x99)
	case 0x8e, 0x9c:
		t.math1("floor", op >= 0x99)
	case 0x8f, 0x9d:
		t.math1("trunc", op >= 0x99)
	case 0x90, 0x9e:
		t.math1("roundeven", op >= 0x99)
	case 0x91, 0x9f:
		t.math1("sqrt", op >= 0x99)
	case 0x92, 0xa0:
		y, x := t.pop(), t.pop()
		t.push(b.CreateFAdd(x, y, ""))
	case 0x93, 0xa1:
		y, x := t.pop(), t.pop()
		t.push(b.CreateFSub(x, y, ""))
	case 0x94, 0xa2:
		y, x := t.pop(), t.pop()
		t.push(b.CreateFMul(x, y, ""))
	case 0x95, 0xa3:
		y, x := t.pop(), t.pop()
		t.push(b.CreateFDiv(x, y, ""))
	case 0x96, 0xa4: // NaN if either is, and -0 is less than 0
		t.math2("minimum", op >= 0x99)
	case 0x97, 0xa5:
		t.math2("maximum", op >= 0x99)
	case 0x98, 0xa6:
		t.math2("copysign", op >= 0x99)

	case 0xa7: // i32.wrap_i64
		t.push(b.CreateTrunc(t.pop(), t.i32, ""))
	case 0xac:
		t.push(b.CreateSExt(t.pop(), t.i64, ""))
	case 0xad:
		t.push(b.CreateZExt(t.pop(), t.i64, ""))
	case 0xb2, 0xb4:
		t.push(b.CreateSIToFP(t.pop(), t.f32, ""))
	case 0xb3, 0xb5:
		t.push(b.CreateUIToFP(t.pop(), t.f32, ""))
	case 0xb7, 0xb9:
		t.push(b.CreateSIToFP(t.pop(), t.f64, ""))
	case 0xb8, 0xba:
		t.push(b.CreateUIToFP(t.pop(), t.f64, ""))
	case 0xb6:
		t.push(b.CreateFPTrunc(t.pop(), t.f32, ""))
	case 0xbb:
		t.push(b.CreateFPExt(t.pop(), t.f64, ""))
	case 0xbc:
		t.push(t.popAs(t.i32))
	case 0xbd:
		t.push(t.popAs(t.i64))
	case 0xbe:
		t.push(t.popAs(t.f32))
	case 0xbf:
		t.push(t.popAs(t.f64))
	case 0xc0, 0xc1: // i32.extend8_s, i32.extend16_s
		small := map[uint32]llvm.Type{0xc0: t.i8, 0xc1: t.i16}[op]
		t.push(b.CreateSExt(b.CreateTrunc(t.pop(), small, ""), t.i32, ""))
	case 0xfc00, 0xfc01, 0xfc02, 0xfc03, 0xfc04, 0xfc05, 0xfc06, 0xfc07: // trunc_sat
		n := op & 7
		how := []string{"si", "ui"}[n&1]
		from := []string{"f32", "f64"}[n>>1&1]
		to := t.i32
		if n >= 4 {
			to = t.i64
		}
		t.push(t.call("llvm.fpto"+how+".sat."+width(n >= 4)+"."+from, to, t.pop()))
	default:
		switch {
		case op >= 0x46 && op <= 0x4f:
			y, x := t.pop(), t.pop()
			t.pushBool(b.CreateICmp(compareInts[op-0x46], x, y, ""))
		case op >= 0x51 && op <= 0x5a:
			y, x := t.pop(), t.pop()
			t.pushBool(b.CreateICmp(compareInts[op-0x51], x, y, ""))
		case op >= 0x5b && op <= 0x60:
			y, x := t.pop(), t.pop()
			t.pushBool(b.CreateFCmp(compareFloats[op-0x5b], x, y, ""))
		case op >= 0x61 && op <= 0x66:
			y, x := t.pop(), t.pop()
			t.pushBool(b.CreateFCmp(compareFloats[op-0x61], x, y, ""))
		case op >= 0x6a && op <= 0x78:
			t.integer(op-0x6a, false)
		case op >= 0x7c && op <= 0x8a:
			t.integer(op-0x7c, true)
		case op >= 0xfd00:
			t.vector(r, op&0xff)
		default:
			panic(unknown(fmt.Sprintf("an instruction that native programs do not know: %#x", op)))
		}
	}
	return true
}

// The order is that of wasm.
var (
	compareInts = []llvm.IntPredicate{llvm.IntEQ, llvm.IntNE, llvm.IntSLT, llvm.IntULT, llvm.IntSGT, llvm.IntUGT,
		llvm.IntSLE, llvm.IntULE, llvm.IntSGE, llvm.IntUGE}
	compareFloats = []llvm.FloatPredicate{llvm.FloatOEQ, llvm.FloatUNE, llvm.FloatOLT, llvm.FloatOGT, llvm.FloatOLE, llvm.FloatOGE}
)

func width(wide bool) string {
	if wide {
		return "i64"
	}
	return "i32"
}

func (t *translator) math1(name string, wide bool) {
	x := t.pop()
	t.push(t.call("llvm."+name+map[bool]string{false: ".f32", true: ".f64"}[wide], x.Type(), x))
}

func (t *translator) math2(name string, wide bool) {
	y, x := t.pop(), t.pop()
	t.push(t.call("llvm."+name+map[bool]string{false: ".f32", true: ".f64"}[wide], x.Type(), x, y))
}

// integer does add, sub, mul, div_s, div_u, rem_s, rem_u, and, or, xor, shl, shr_s, shr_u, rotl and rotr.
func (t *translator) integer(op uint32, wide bool) {
	b := t.b
	y, x := t.pop(), t.pop()
	typ := x.Type()
	zero, all := llvm.ConstNull(typ), llvm.ConstAllOnes(typ)
	bits := llvm.ConstInt(typ, map[bool]uint64{false: 31, true: 63}[wide], false)
	var v llvm.Value
	switch op {
	case 0:
		v = b.CreateAdd(x, y, "")
	case 1:
		v = b.CreateSub(x, y, "")
	case 2:
		v = b.CreateMul(x, y, "")
	case 3: // the least number divided by -1 does not fit
		least := llvm.ConstInt(typ, map[bool]uint64{false: 1 << 31, true: 1 << 63}[wide], false)
		tooFar := b.CreateAnd(b.CreateICmp(llvm.IntEQ, x, least, ""), b.CreateICmp(llvm.IntEQ, y, all, ""), "")
		t.trapIf(b.CreateOr(b.CreateICmp(llvm.IntEQ, y, zero, ""), tooFar, ""))
		v = b.CreateSDiv(x, y, "")
	case 4:
		t.trapIf(b.CreateICmp(llvm.IntEQ, y, zero, ""))
		v = b.CreateUDiv(x, y, "")
	case 5: // the rest for -1 is 0, which processors do not know for the least number
		t.trapIf(b.CreateICmp(llvm.IntEQ, y, zero, ""))
		one := llvm.ConstInt(typ, 1, false)
		v = b.CreateSRem(x, b.CreateSelect(b.CreateICmp(llvm.IntEQ, y, all, ""), one, y, ""), "")
	case 6:
		t.trapIf(b.CreateICmp(llvm.IntEQ, y, zero, ""))
		v = b.CreateURem(x, y, "")
	case 7:
		v = b.CreateAnd(x, y, "")
	case 8:
		v = b.CreateOr(x, y, "")
	case 9:
		v = b.CreateXor(x, y, "")
	case 10:
		v = b.CreateShl(x, b.CreateAnd(y, bits, ""), "")
	case 11:
		v = b.CreateAShr(x, b.CreateAnd(y, bits, ""), "")
	case 12:
		v = b.CreateLShr(x, b.CreateAnd(y, bits, ""), "")
	case 13:
		v = t.call("llvm.fshl."+width(wide), typ, x, x, y)
	case 14:
		v = t.call("llvm.fshr."+width(wide), typ, x, x, y)
	}
	t.push(v)
}

// vector translates the instructions for 128 bits.
func (t *translator) vector(r *reader, op uint32) {
	b := t.b
	lane := func(n int) llvm.Value {
		l := int(r.byte())
		if l >= n {
			panic(errBad)
		}
		return t.int(uint32(l))
	}
	mask := func(c llvm.Value) { t.push(b.CreateSExt(c, t.ints, "")) }
	ints := func(name string) {
		y, x := t.pop(), t.pop()
		t.push(t.call("llvm."+name+".v4i32", t.ints, x, y))
	}
	floats1 := func(name string) { t.pushVector(t.call("llvm."+name+".v4f32", t.floats, t.popAs(t.floats))) }
	floats2 := func(f func(x, y llvm.Value) llvm.Value) {
		y, x := t.popAs(t.floats), t.popAs(t.floats)
		t.pushVector(f(x, y))
	}
	shift := func(f func(x, y llvm.Value, name string) llvm.Value) {
		by := b.CreateAnd(t.pop(), t.int(31), "")
		t.push(f(t.pop(), t.splat(by, 4), ""))
	}
	zero := llvm.ConstNull(t.ints)

	switch op {
	case 0: // v128.load
		t.push(t.load(r, t.ints))
	case 4: // v128.load16x4_u
		t.push(b.CreateZExt(t.load(r, llvm.VectorType(t.i16, 4)), t.ints, ""))
	case 9: // v128.load32_splat
		t.push(t.splat(t.load(r, t.i32), 4))
	case 11: // v128.store
		r.u32()
		v := t.pop()
		t.store(v, r.u32())
	case 12: // v128.const
		var lanes []llvm.Value
		for range 4 {
			lanes = append(lanes, t.int(binary.LittleEndian.Uint32(r.take(4))))
		}
		t.push(llvm.ConstVector(lanes, false))
	case 13: // i8x16.shuffle
		var lanes []int
		for _, l := range r.take(16) {
			lanes = append(lanes, int(l))
		}
		y, x := t.popAs(t.bytes), t.popAs(t.bytes)
		t.pushVector(t.pick(x, y, lanes...))
	case 0x11:
		t.push(t.splat(t.pop(), 4))
	case 0x13:
		t.pushVector(t.splat(t.pop(), 4))
	case 0x14:
		t.pushVector(t.splat(t.pop(), 2))
	case 0x1b:
		t.push(b.CreateExtractElement(t.pop(), lane(4), ""))
	case 0x1c:
		v := t.pop()
		t.push(b.CreateInsertElement(t.pop(), v, lane(4), ""))
	case 0x1f:
		t.push(b.CreateExtractElement(t.popAs(t.floats), lane(4), ""))
	case 0x20:
		v := t.pop()
		t.pushVector(b.CreateInsertElement(t.popAs(t.floats), v, lane(4), ""))
	case 0x21:
		t.push(b.CreateExtractElement(t.popAs(t.doubles), lane(2), ""))
	case 0x22:
		v := t.pop()
		t.pushVector(b.CreateInsertElement(t.popAs(t.doubles), v, lane(2), ""))

	case 0x37, 0x38, 0x39, 0x3a, 0x3b, 0x3c, 0x3d, 0x3e, 0x3f, 0x40:
		y, x := t.pop(), t.pop()
		mask(b.CreateICmp(compareInts[op-0x37], x, y, ""))
	case 0x41, 0x42, 0x43, 0x44, 0x45, 0x46:
		y, x := t.popAs(t.floats), t.popAs(t.floats)
		mask(b.CreateFCmp(compareFloats[op-0x41], x, y, ""))

	case 0x4d:
		t.push(b.CreateNot(t.pop(), ""))
	case 0x4e:
		y, x := t.pop(), t.pop()
		t.push(b.CreateAnd(x, y, ""))
	case 0x4f: // v128.andnot
		y, x := t.pop(), t.pop()
		t.push(b.CreateAnd(x, b.CreateNot(y, ""), ""))
	case 0x50:
		y, x := t.pop(), t.pop()
		t.push(b.CreateOr(x, y, ""))
	case 0x51:
		y, x := t.pop(), t.pop()
		t.push(b.CreateXor(x, y, ""))
	case 0x52: // v128.bitselect
		c, y, x := t.pop(), t.pop(), t.pop()
		t.push(b.CreateOr(b.CreateAnd(x, c, ""), b.CreateAnd(y, b.CreateNot(c, ""), ""), ""))
	case 0x53: // v128.any_true
		t.pushBool(b.CreateICmp(llvm.IntNE, t.popAs(t.ctx.IntType(128)), llvm.ConstNull(t.ctx.IntType(128)), ""))

	case 0x5a, 0x5b: // v128.store32_lane, v128.store64_lane
		r.u32()
		offset := r.u32()
		v := t.pop()
		if op == 0x5b {
			v = b.CreateBitCast(v, t.longs, "")
			t.store(b.CreateExtractElement(v, lane(2), ""), offset)
		} else {
			t.store(b.CreateExtractElement(v, lane(4), ""), offset)
		}
	case 0x5c: // v128.load32_zero
		t.push(b.CreateInsertElement(zero, t.load(r, t.i32), t.int(0), ""))
	case 0x5d: // v128.load64_zero
		t.pushVector(b.CreateInsertElement(llvm.ConstNull(t.longs), t.load(r, t.i64), t.int(0), ""))
	case 0x5f: // f64x2.promote_low_f32x4
		x := t.popAs(t.floats)
		t.pushVector(b.CreateFPExt(t.pick(x, x, 0, 1), t.doubles, ""))

	case 0x67:
		floats1("ceil")
	case 0x68:
		floats1("floor")
	case 0x69:
		floats1("trunc")
	case 0x6a:
		floats1("roundeven")

	case 0x86: // i16x8.narrow_i32x4_u: what does not fit becomes the nearest that does
		y, x := t.pop(), t.pop()
		narrow := func(v llvm.Value) llvm.Value {
			v = t.call("llvm.smax.v4i32", t.ints, v, zero)
			v = t.call("llvm.smin.v4i32", t.ints, v, t.splat(t.int(65535), 4))
			return b.CreateTrunc(v, llvm.VectorType(t.i16, 4), "")
		}
		t.pushVector(t.pick(narrow(x), narrow(y), 0, 1, 2, 3, 4, 5, 6, 7))
	case 0x87, 0x89: // i16x8.extend_low_i8x16
		x := t.popAs(t.bytes)
		low := t.pick(x, x, 0, 1, 2, 3, 4, 5, 6, 7)
		if op == 0x87 {
			t.pushVector(b.CreateSExt(low, t.shorts, ""))
		} else {
			t.pushVector(b.CreateZExt(low, t.shorts, ""))
		}
	case 0xa7, 0xa9: // i32x4.extend_low_i16x8
		x := t.popAs(t.shorts)
		low := t.pick(x, x, 0, 1, 2, 3)
		if op == 0xa7 {
			t.push(b.CreateSExt(low, t.ints, ""))
		} else {
			t.push(b.CreateZExt(low, t.ints, ""))
		}

	case 0xa0:
		t.push(t.call("llvm.abs.v4i32", t.ints, t.pop(), llvm.ConstInt(t.i1, 0, false)))
	case 0xa1:
		t.push(b.CreateNeg(t.pop(), ""))
	case 0xa3: // i32x4.all_true
		c := b.CreateICmp(llvm.IntNE, t.pop(), zero, "")
		four := t.ctx.IntType(4)
		t.pushBool(b.CreateICmp(llvm.IntEQ, b.CreateBitCast(c, four, ""), llvm.ConstAllOnes(four), ""))
	case 0xa4: // i32x4.bitmask
		c := b.CreateICmp(llvm.IntSLT, t.pop(), zero, "")
		t.pushBool(b.CreateBitCast(c, t.ctx.IntType(4), ""))
	case 0xab:
		shift(b.CreateShl)
	case 0xac:
		shift(b.CreateAShr)
	case 0xad:
		shift(b.CreateLShr)
	case 0xae:
		y, x := t.pop(), t.pop()
		t.push(b.CreateAdd(x, y, ""))
	case 0xb1:
		y, x := t.pop(), t.pop()
		t.push(b.CreateSub(x, y, ""))
	case 0xb5:
		y, x := t.pop(), t.pop()
		t.push(b.CreateMul(x, y, ""))
	case 0xb6:
		ints("smin")
	case 0xb7:
		ints("umin")
	case 0xb8:
		ints("smax")
	case 0xb9:
		ints("umax")

	case 0xe0:
		floats1("fabs")
	case 0xe1:
		t.pushVector(b.CreateFNeg(t.popAs(t.floats), ""))
	case 0xe3:
		floats1("sqrt")
	case 0xe4:
		floats2(func(x, y llvm.Value) llvm.Value { return b.CreateFAdd(x, y, "") })
	case 0xe5:
		floats2(func(x, y llvm.Value) llvm.Value { return b.CreateFSub(x, y, "") })
	case 0xe6:
		floats2(func(x, y llvm.Value) llvm.Value { return b.CreateFMul(x, y, "") })
	case 0xe7:
		floats2(func(x, y llvm.Value) llvm.Value { return b.CreateFDiv(x, y, "") })
	case 0xe8:
		floats2(func(x, y llvm.Value) llvm.Value { return t.call("llvm.minimum.v4f32", t.floats, x, y) })
	case 0xe9:
		floats2(func(x, y llvm.Value) llvm.Value { return t.call("llvm.maximum.v4f32", t.floats, x, y) })
	case 0xea: // f32x4.pmin: b < a ? b : a
		floats2(func(x, y llvm.Value) llvm.Value {
			return b.CreateSelect(b.CreateFCmp(llvm.FloatOLT, y, x, ""), y, x, "")
		})
	case 0xeb: // f32x4.pmax: a < b ? b : a
		floats2(func(x, y llvm.Value) llvm.Value {
			return b.CreateSelect(b.CreateFCmp(llvm.FloatOLT, x, y, ""), y, x, "")
		})
	case 0xf0:
		y, x := t.popAs(t.doubles), t.popAs(t.doubles)
		t.pushVector(b.CreateFAdd(x, y, ""))
	case 0xf8:
		t.push(t.call("llvm.fptosi.sat.v4i32.v4f32", t.ints, t.popAs(t.floats)))
	case 0xf9:
		t.push(t.call("llvm.fptoui.sat.v4i32.v4f32", t.ints, t.popAs(t.floats)))
	case 0xfa:
		t.pushVector(b.CreateSIToFP(t.pop(), t.floats, ""))
	case 0xfb:
		t.pushVector(b.CreateUIToFP(t.pop(), t.floats, ""))
	default:
		panic(unknown(fmt.Sprintf("a vector instruction that native programs do not know: %#x", op)))
	}
}
