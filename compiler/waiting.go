package compiler

import (
	"math"
	"slices"
)

// Rituals that wait.
//
// WebAssembly cannot pause a function everywhere, so a ritual that may wait is
// compiled to two functions. "start" allocates a frame in memory and stores the
// arguments. "resume" loads the variables from the frame, continues where the
// ritual stopped, and either finishes and returns 1, or saves everything and
// returns 0. All other rituals are plain functions and pay for none of this.
//
// The body of "resume" is split into numbered blocks wherever it can stop:
//
//	loop
//	  if (pc == 0) { ... }
//	  if (pc == 1) { ... }   // block 0 may simply run into this one
//	end
//
// A frame waits for its children: a called ritual, the arms of a coven, or a
// leaf, which JavaScript completes. When a child is done, "$run" resumes its
// parent, which looks at its children again.

// frameType is the type of a pointer to a frame, for the loader, which has to
// find everything that is still in use when it frees memory.
const frameType Type = "$frame"

// Layout of a frame. A leaf has an id <= 0 and no variables. loader.js uses these too.
const (
	frameID     = 0
	frameLimit  = 4 // deadline as an f32, or 0; children inherit it
	frameParent = 8
	frameStatus = 12
	frameResult = 16
	frameWhy    = 24
	frameVars   = 32 // 8 bytes each, or 16; as does the result, which then covers "why"
)

const (
	statusPending = iota
	statusDone
	statusFaltered
	statusCancelled
	statusStopped // the deadline of a ritual further up has passed
)

// Addresses that a plain ritual uses to tell its caller that it faltered (1) or
// was stopped (2), and the deadline of what is running now, in ms or Infinity.
const (
	faultFlag = 16
	deadline  = 32
	stepsLeft = 40 // of loops, until the next turn
	current   = 44 // the innermost frame that is running, or 0
	faultWhy  = 24
)

type waiter struct {
	pc           int // local with the number of the current block
	top, suspend int // block depths
	labels       int
}

// handler is where a falter goes: a block depth, or a label in a ritual that waits.
type handler struct {
	target, scope int
	waits         bool
}

// ---- Faltering and cleanup ----

func (g *generator) setFault(on int) {
	g.op("i32.const", 0)
	g.op("i32.const", on)
	g.op("i32.store", faultFlag)
}

// Stopping. A ritual cannot be interrupted from outside while it calculates,
// because JavaScript has only one thread. So rituals that may run under a
// deadline look at the clock themselves, in loops and recursion. When it is too
// late they run their cleanup and return, up to the clash that has the deadline.
// That one waits for its timer, which is due, and falters as usual.

// Turns. While a ritual calculates, nothing else can run, but it gives others a
// turn now and then: "turn" runs those whose slumber is over, on top of this one,
// until they end or wait again. All frames that are running underneath are busy:
// they must not be resumed or cancelled by those on top. While they are pending,
// the place of the reason counts how often they are busy, and that of the result
// tells that a child has finished meanwhile, so that they have to look again. The
// loader and package host mark them, starting at "current".

// checkTime stops the function if its deadline has passed. It is called for
// every step of a loop, and at the start of rituals that may call themselves.
func (g *generator) checkTime() {
	if g.fn.stops {
		g.call("late")
		g.op("if")
		g.stop(nil)
		g.op("end")
	} else if g.killable || g.waits {
		// "turn" does not return if package host wants this call to end.
		g.op("i32.const", 0)
		g.op("i32.const", 0)
		g.op("i32.load", stepsLeft)
		g.op("i32.const", 1)
		g.op("i32.sub")
		g.op("i32.store", stepsLeft)
		g.op("i32.const", 0)
		g.op("i32.load", stepsLeft)
		g.op("i32.eqz")
		g.op("if")
		g.op("i32.const", 0)
		g.op("i32.const", steps)
		g.op("i32.store", stepsLeft)
		g.call("turn")
		g.op("drop")
		g.op("end")
	}
}

const steps = 1024

// stop leaves the function; cancel, if not nil, takes care of its children.
func (g *generator) stop(cancel func()) {
	g.noDeadline() // for the cleanup
	g.setFault(0)
	if cancel != nil {
		cancel()
	}
	g.buries(0)
	if g.w != nil {
		g.finish(statusStopped)
		return
	}
	g.setFault(2)
	g.leave()
}

func (g *generator) noDeadline() {
	g.op("i32.const", 0)
	g.f64(math.Inf(1))
	g.op("f64.store", deadline)
}

// leave returns from a plain function without a meaningful result.
func (g *generator) leave() {
	if g.fn.Result.num() == Number {
		g.f64(0)
	} else if g.fn.Result.isVec() {
		g.op("v128.zero")
	} else if g.fn.Result != Void {
		g.op("i32.const", 0)
	}
	g.op("return")
}

// checkFault follows a call of f, which may falter or have been stopped.
func (g *generator) checkFault(f *Func) {
	if f.stops {
		g.op("i32.const", 0)
		g.op("i32.load", faultFlag)
		g.op("i32.const", 2)
		g.op("i32.eq")
		g.op("if")
		g.stop(nil)
		g.op("end")
	}
	t := f.Falters
	if t == "" {
		return
	}
	g.op("i32.const", 0)
	g.op("i32.load", faultFlag)
	g.op("if")
	g.raise(t)
	g.op("end")
}

// raise continues at the closest handler, or leaves the function. The flag and
// the reason, a t, are already set.
func (g *generator) raise(t Type) {
	if n := len(g.handlers); n > 0 {
		h := g.handlers[n-1]
		g.buriesInFault(h.scope, t)
		if h.waits {
			g.jump(h.target)
		} else {
			g.op("br", g.depth-h.target)
		}
		return
	}
	if g.w != nil {
		g.op("local.get", 0)
		g.op("i32.const", 0)
		g.op("f64.load", faultWhy)
		g.op("f64.store", frameWhy)
		g.setFault(0)
		g.buries(0)
		g.finish(statusFaltered)
		return
	}
	g.buriesInFault(0, t)
	g.leave()
}

// buriesInFault runs cleanup code, which may use the fault flag itself.
func (g *generator) buriesInFault(from int, t Type) {
	for _, s := range g.scopes[from:] {
		if len(s) > 0 {
			why := g.temp(t)
			g.op("i32.const", 0)
			g.load(t, faultWhy)
			g.op("local.set", why)
			g.setFault(0)
			g.buries(from)
			g.op("i32.const", 0)
			g.op("local.get", why)
			g.store(t, faultWhy)
			g.setFault(1)
			g.release(t, why)
			return
		}
	}
}

// buries runs what was buried in the scopes from the given one on, last first.
func (g *generator) buries(from int) {
	scopes, handlers := g.scopes, g.handlers
	g.handlers = nil
	if g.cards != nil { // most of the time, this is not on the way to what comes next
		defer func(sure needed) { g.cards.sure = g.cards.sure.and(sure) }(g.cards.sure)
	}
	for i := len(scopes) - 1; i >= from; i-- {
		g.scopes = scopes[:i:i]
		for j := len(scopes[i]) - 1; j >= 0; j-- {
			g.stmt(scopes[i][j])
		}
	}
	g.scopes, g.handlers = scopes, handlers
}

func (g *generator) block(list []Stmt) {
	n := len(g.scopes)
	g.scopes = append(g.scopes, nil)
	debts := len(g.debts)
	for i, s := range list {
		if len(g.debts) > debts {
			g.owe(s, debts)
		}
		if b, ok := s.(*Bury); ok {
			g.scopes[n] = append(g.scopes[n], b.Body)
		} else {
			loop := g.mayOwe(list, i)
			if loop != nil {
				g.owing = loop
			}
			g.stmt(s)
			if loop != nil && g.debt != nil {
				g.debts, g.debt = append(slices.Clone(g.debts), g.debt), nil
			}
		}
	}
	g.owe(nil, debts)
	if !diverts(&Block{list}) {
		g.buries(n)
	}
	g.scopes = g.scopes[:n]
}

// give leaves the function with the value on the stack, if t is not void.
func (g *generator) give(t Type) {
	if t == Void {
		g.buries(0)
		if g.w != nil {
			g.finish(statusDone)
		} else {
			g.op("return")
		}
		return
	}
	val := g.temp(t)
	g.op("local.set", val)
	g.buries(0)
	if g.w != nil {
		g.op("local.get", 0)
		g.op("local.get", val)
		g.store(t, frameResult)
		g.finish(statusDone)
	} else {
		g.op("local.get", val)
		g.op("return")
	}
	g.release(t, val)
}

func (g *generator) falter(t Type, value func()) {
	g.op("i32.const", 0)
	value()
	g.store(t, faultWhy)
	g.setFault(1)
	g.raise(t)
}

func (g *generator) salvage(e *Salvage) {
	result := 0x40
	if e.T != Void {
		result = int(valType(e.T))
	}
	g.op("block", result)
	done := g.depth
	g.op("block")
	g.handlers = append(g.handlers, handler{target: g.depth, scope: len(g.scopes)})
	if e.T == Void {
		g.effect(e.X)
	} else {
		g.expr(e.X)
	}
	g.handlers = g.handlers[:len(g.handlers)-1]
	g.op("br", g.depth-done)
	g.op("end")
	g.salvaged(e)
	switch {
	case e.Body != nil:
		g.stmt(e.Body)
		if e.T != Void {
			g.op("unreachable")
		}
	case e.T == Void:
		g.effect(e.Else)
	default:
		g.expr(e.Else)
	}
	g.op("end")
}

// salvaged clears the fault and keeps the reason.
func (g *generator) salvaged(e *Salvage) {
	g.setFault(0)
	if e.Why != nil {
		g.op("i32.const", 0)
		g.load(e.Why.Var.Type, faultWhy)
		g.setVar(e.Why.Var)
	}
}

// ---- Functions that wait ----

func (g *generator) waitingFunction(f *Func) {
	g.code, g.fn, g.free, g.shift, g.regs, g.declared = code{}, f, map[Type][]int{}, 1, nil, len(f.locals)
	g.counters = map[*Var]int{}
	g.forget()
	g.w = &waiter{}
	g.w.pc = g.temp(Boolean)
	g.op("block")
	g.w.suspend = g.depth
	g.op("loop")
	g.w.top = g.depth
	g.setCurrent()
	g.open(0)
	if f.recurs {
		g.checkTime()
	}
	g.block(f.Body)
	if f.Result == Void {
		g.give(Void)
	} else {
		g.op("unreachable")
	}
	g.op("end")
	g.op("unreachable")
	g.op("end")
	g.op("end")
	body := g.buf

	// Now that all variables are known: load them first, and save them last.
	g.code = code{}
	var locals []byte
	for i, t := range f.locals {
		locals = append(locals, valType(t))
		g.op("local.get", 0)
		g.load(t, frameVars+8*slotOf(f.locals, i))
		g.op("local.set", i+1)
	}
	g.buf = append(g.buf, body...)
	for i, t := range f.locals {
		g.op("local.get", 0)
		g.op("local.get", i+1)
		g.store(t, frameVars+8*slotOf(f.locals, i))
	}
	g.op("i32.const", 0)
	resume := wasmFunc{f.Name + " (resume)", signature{valTypes("i"), valTypes("i")}, locals, g.buf}
	g.w, g.shift = nil, 0

	// start(arguments) -> frame
	sig := signature{results: valTypes("i")}
	var slots []int
	for i, p := range f.Params {
		sig.params += string([]byte{valType(p.Type)})
		slots = append(slots, i)
	}
	for _, cp := range f.captures {
		sig.params += string([]byte{valType(cp.to.Type)})
		slots = append(slots, cp.to.Index)
	}
	g.code = code{}
	frame := len(slots)
	g.op("i32.const", frameVars+8*slotOf(f.locals, len(f.locals)))
	g.call("alloc")
	g.op("local.tee", frame)
	g.op("i32.const", g.ids[f])
	g.op("i32.store", frameID)
	for i, slot := range slots {
		g.op("local.get", frame)
		g.op("local.get", i)
		g.store(f.locals[slot], frameVars+8*slotOf(f.locals, slot))
	}
	g.op("local.get", frame)
	g.mod.funcs = append(g.mod.funcs, wasmFunc{f.Name, sig, []byte(valTypes("i")), g.buf}, resume)
}

// resumeAny generates resume(frame) for a frame of any ritual.
func (g *generator) resumeAny(funcs []*Func) {
	g.code = code{}
	for _, f := range funcs {
		if f.waits {
			g.op("local.get", 0)
			g.op("i32.load", frameID)
			g.op("i32.const", g.ids[f])
			g.op("i32.eq")
			g.op("if")
			g.op("local.get", 0)
			g.op("call", g.user[f]+1)
			g.op("return")
			g.op("end")
		}
	}
	g.op("unreachable")
	g.mod.funcs = append(g.mod.funcs, wasmFunc{"$resume", signature{valTypes("i"), valTypes("i")}, nil, g.buf})
}

func (g *generator) open(label int) {
	g.op("local.get", g.w.pc)
	g.op("i32.const", label)
	g.op("i32.eq")
	g.op("if")
}

func (g *generator) label() int {
	g.w.labels++
	return g.w.labels
}

func (g *generator) setPC(label int) {
	g.op("i32.const", label)
	g.op("local.set", g.w.pc)
}

func (g *generator) jump(label int) {
	g.setPC(label)
	g.op("br", g.depth-g.w.top)
}

func (g *generator) jumpIf(label int) {
	g.op("if")
	g.jump(label)
	g.op("end")
}

// place starts the block with the given label; the current one runs into it.
func (g *generator) place(label int) {
	if g.depth != g.w.top+1 {
		panic("a waiting block inside of a structured one")
	}
	g.setPC(label)
	g.op("end")
	g.open(label)
	if g.cards != nil {
		g.cards.sure = g.cards.after
	}
}

// setCurrent notes that this frame is running, again after it has run others.
func (g *generator) setCurrent() {
	g.op("i32.const", 0)
	g.op("local.get", 0)
	g.op("i32.store", current)
}

func (g *generator) finish(status int) {
	g.op("local.get", 0)
	g.op("i32.const", status)
	g.op("i32.store", frameStatus)
	g.op("i32.const", 1)
	g.op("return")
}

// newVar reserves a variable that keeps its value while the ritual waits.
func (g *generator) newVar(t Type) *Ident {
	g.fn.locals = append(g.fn.locals, t)
	base := exprBase{}
	base.T = base.readFrom(t)
	return &Ident{exprBase: base, Name: "$", Var: &Var{Type: t, Index: len(g.fn.locals) - 1}}
}

// ifStatus opens an "if" on the status of the frame in the given variable, or
// of the current frame if it is nil.
func (g *generator) ifStatus(frame *Ident, status int) {
	if frame == nil {
		g.op("local.get", 0)
	} else {
		g.getVar(frame.Var)
	}
	g.op("i32.load", frameStatus)
	g.op("i32.const", status)
	g.op("i32.eq")
	g.op("if")
}

// ifCancelled emits what to do when the parent has given up on this frame.
func (g *generator) ifCancelled(cancelChildren func()) {
	g.ifStatus(nil, statusCancelled)
	cancelChildren()
	g.buries(0)
	g.op("i32.const", 1)
	g.op("return")
	g.op("end")
}

// raiseFrom passes on the reason of a child that faltered.
func (g *generator) raiseFrom(child *Ident, t Type) {
	g.op("i32.const", 0)
	g.getVar(child.Var)
	g.op("f64.load", frameWhy)
	g.op("f64.store", faultWhy)
	g.setFault(1)
	g.raise(t)
}

// adopt stores the frame on the stack in child, and sets its parent.
func (g *generator) adopt(child *Ident) {
	g.setVar(child.Var)
	g.getVar(child.Var)
	g.op("local.get", 0)
	g.op("i32.store", frameParent)
	if g.fn.stops {
		g.getVar(child.Var)
		g.op("local.get", 0)
		g.op("i32.load", frameLimit) // the bits of an f32
		g.op("i32.store", frameLimit)
	}
}

func (g *generator) leaf(child *Ident, id int) {
	g.op("i32.const", frameVars)
	g.call("alloc")
	g.adopt(child)
	g.getVar(child.Var)
	g.op("i32.const", id)
	g.op("i32.store", frameID)
}

// await waits for one child and returns its result.
func (g *generator) await(child *Ident, result, falters Type) Expr {
	g.place(g.label()) // resuming starts here
	g.ran()
	g.ifCancelled(func() {
		g.getVar(child.Var)
		g.call("cancel")
		g.ran()
	})
	g.ifStatus(child, statusPending)
	g.op("br", g.depth-g.w.suspend)
	g.op("end")
	if g.fn.stops {
		g.ifStatus(child, statusStopped)
		g.stop(nil)
		g.op("end")
	}
	if falters != "" {
		g.ifStatus(child, statusFaltered)
		g.raiseFrom(child, falters)
		g.op("end")
	}
	return g.resultOf(child, result)
}

func (g *generator) resultOf(child *Ident, t Type) Expr {
	if t == Void {
		return nil
	}
	v := g.newVar(t)
	g.getVar(child.Var)
	g.load(t, frameResult)
	g.setVar(v.Var)
	return v
}

// ---- Expressions that wait ----

// flat evaluates e, which may wait, and returns a variable or literal with the
// result, or nil if there is none.
func (g *generator) flat(e Expr) Expr {
	x := g.flatValue(e)
	if t := e.as(); t != "" && mayWait(e) && x.from() != t {
		v := g.newVar(t)
		g.expr(x)
		g.narrow(t)
		g.setVar(v.Var)
		return v
	}
	return x
}

// flatValue does that without rounding the result.
func (g *generator) flatValue(e Expr) Expr {
	switch e.(type) {
	case *NumLit, *StrLit, *BoolLit, *VoidLit:
		return e
	}
	if !mayWait(e) {
		return g.keep(e)
	}
	all := func(list []Expr) []Expr {
		out := make([]Expr, len(list))
		for i, x := range list {
			out[i] = g.flat(x)
		}
		return out
	}
	flow := func(f *Flow) Expr {
		g.stmt(&Block{f.Body})
		if isHidden(f.Out) {
			return f.Out
		}
		return g.flat(f.Out) // of x |> (n => n * 2)
	}
	if f := e.swap(); f != nil {
		return flow(f)
	}
	if call := sigilOf(e); call != nil {
		return g.sigilWaiting(e, call)
	}
	switch e := e.(type) {
	case *Pass:
		return g.callWaiting(e.Fn, func() {
			for _, v := range e.Vars {
				g.getVar(v)
				if e.Fn.Declared {
					g.boxed(v.Type)
				}
			}
		})
	case *Call:
		if e.Flow != nil {
			return flow(e.Flow)
		}
		x := *e
		if m, ok := e.Callee.(*Member); ok && mayWait(m.X) {
			recv := *m
			recv.X = g.flat(m.X)
			x.Callee = &recv
		} else if ok && m.X.typ() != "" { // not Math or console
			recv := *m
			recv.X = g.keep(m.X)
			x.Callee = &recv
		}
		x.Args = all(e.Args)
		push := func() {
			for _, a := range x.Args {
				g.expr(a)
				if e.Fn != nil && e.Fn.Declared {
					g.boxed(a.typ())
				}
			}
		}
		switch {
		case e.Builtin == "slumber":
			child := g.newVar(frameType)
			g.leaf(child, 0)
			push()
			g.getVar(child.Var)
			g.call("slumber")
			return g.await(child, Void, "")
		case e.Fn != nil && e.Fn.waits:
			return g.callWaiting(e.Fn, push)
		}
		return g.keep(&x)
	case *Coven:
		return g.coven(e)
	case *Salvage:
		return g.salvageWaiting(e)
	case *Logical:
		out, end := g.newVar(e.T), g.label()
		side := func(x Expr) {
			g.expr(g.flat(x))
			if e.Cond {
				g.truthy(x.typ())
			}
			g.setVar(out.Var)
		}
		side(e.L)
		g.getVar(out.Var)
		if e.Op == "??" {
			g.truthy(e.L.typ())
		} else {
			g.truthy(e.T)
		}
		if e.Op == "&&" {
			g.op("i32.eqz")
		}
		g.jumpIf(end)
		side(e.R)
		g.place(end)
		return out
	case *Ternary:
		var out *Ident
		if e.T != Void {
			out = g.newVar(e.T)
		}
		g.branch(e.Cond, func() { g.assignTo(out, e.Then) }, func() { g.assignTo(out, e.Else) })
		if out == nil {
			return nil
		}
		return out
	case *Assign:
		if e.Op != "" && e.Call == nil && e.T.isTensor() {
			target := g.flat(e.Target)
			return g.keep(&Assign{exprBase: e.exprBase, Target: target, Op: e.Op, Value: g.flat(e.Value)})
		}
		target := g.flatTarget(e.Target)
		var old Expr
		if e.Op != "" {
			old = g.keep(target)
		}
		var value Expr
		if e.Call != nil {
			call := *e.Call
			old.setAs(call.Args[0].as())
			call.Args = []Expr{old, e.Value}
			value = g.flat(&call)
		} else if value = g.flat(e.Value); e.Op != "" {
			value = &Binary{exprBase: exprBase{Pos: e.Pos, T: e.T}, Op: e.Op, L: old, R: value}
		}
		return g.keep(&Assign{exprBase: e.exprBase, Target: target, Value: value})
	case *Update:
		x := *e
		x.Target = g.flatTarget(e.Target)
		return g.keep(&x)
	case *Unary:
		return g.keep(&Unary{exprBase: e.exprBase, Op: e.Op, X: g.flat(e.X)})
	case *Is:
		x := *e
		x.X = g.flat(e.X)
		return g.keep(&x)
	case *Binary:
		l := g.flat(e.L)
		return g.keep(&Binary{exprBase: e.exprBase, Op: e.Op, L: l, R: g.flat(e.R)})
	case *TemplateLit:
		return g.keep(&TemplateLit{e.exprBase, all(e.Parts)})
	case *ArrayLit:
		return g.keep(&ArrayLit{e.exprBase, all(e.Elems), e.Dims})
	case *Index, *Member:
		if m, ok := e.(*Member); ok && m.Flow != nil {
			return flow(m.Flow)
		}
		return g.keep(g.flatTarget(e))
	case *ArchetypeLit:
		x := *e
		x.Fields = nil
		for _, f := range e.Fields {
			field := *f
			field.Value = g.flat(f.Value)
			x.Fields = append(x.Fields, &field)
		}
		return g.keep(&x)
	}
	panic("unknown waiting expression")
}

// flatTarget evaluates the parts of a variable, element or field.
func (g *generator) flatTarget(e Expr) Expr {
	switch e := e.(type) {
	case *Index:
		x := *e
		if e.Make == "" {
			x.X = g.flat(e.X)
		}
		x.I = g.flat(e.I)
		x.More = nil
		for _, i := range e.More {
			x.More = append(x.More, g.flat(i))
		}
		return &x
	case *Member:
		x := *e
		x.X = nil
		if e.Lanes != nil && e.X.swap() == nil {
			switch e.X.(type) { // this may be about to change
			case *Ident, *Index, *Member:
				x.X = g.flatTarget(e.X)
			}
		}
		if x.X == nil {
			x.X = g.flat(e.X)
		}
		return &x
	}
	return e
}

// keep evaluates e, which does not wait anymore, into a new variable.
func (g *generator) keep(e Expr) Expr {
	if e.typ() == Void {
		g.expr(e)
		return nil
	}
	t := e.typ()
	if e.as() != "" {
		t = e.as()
	} else if e.from() != "" {
		t = e.from()
	}
	v := g.newVar(t)
	g.expr(e)
	g.setVar(v.Var)
	return v
}

// assignTo evaluates e into out, or for its effect only if out is nil.
func (g *generator) assignTo(out *Ident, e Expr) {
	v := g.flat(e)
	if out != nil {
		g.expr(v)
		g.setVar(out.Var)
	}
}

func (g *generator) callWaiting(f *Func, args func()) Expr {
	child := g.newVar(frameType)
	if f.Distant {
		g.leaf(child, g.ids[f])
		args()
		g.getVar(child.Var)
		g.op("call", g.user[f])
	} else {
		args()
		g.op("call", g.user[f])
		g.adopt(child)
		g.getVar(child.Var)
		g.op("call", g.user[f]+1)
		g.op("drop")
		g.setCurrent()
	}
	return g.await(child, f.Result, f.Falters)
}

func (g *generator) salvageWaiting(e *Salvage) Expr {
	var out *Ident
	if e.T != Void {
		out = g.newVar(e.T)
	}
	bad, end := g.label(), g.label()
	g.handlers = append(g.handlers, handler{bad, len(g.scopes), true})
	g.assignTo(out, e.X)
	g.handlers = g.handlers[:len(g.handlers)-1]
	g.jump(end)
	g.place(bad)
	g.salvaged(e)
	if e.Body != nil {
		g.stmt(e.Body)
	} else {
		g.assignTo(out, e.Else)
	}
	g.place(end)
	if out == nil {
		return nil
	}
	return out
}

// coven starts its arms, as many at once as allowed, and waits for them.
func (g *generator) coven(e *Coven) Expr {
	kids, kid := g.newVar(frameType+"[]"), g.newVar(frameType)
	next, count, active := g.newVar(Boolean), g.newVar(Boolean), g.newVar(Boolean)
	var limit, over Expr
	if e.Limit != nil {
		limit = g.flat(e.Limit)
	}
	if e.Loop != nil {
		over = g.flat(e.Over)
		g.expr(over)
		g.op("i32.load")
	} else {
		g.op("i32.const", len(e.Arms))
	}
	g.setVar(count.Var)
	g.op("i32.const", 0)
	g.setVar(next.Var)
	g.getVar(count.Var)
	g.call("new_array")
	g.setVar(kids.Var)

	started := func(name string) { // calls a runtime function for the arms so far
		g.getVar(kids.Var)
		g.getVar(next.Var)
		g.call(name)
		if name == "kids_cancel" {
			g.ran()
		}
	}
	find := func(status int) { // opens an "if" on whether there is one
		g.getVar(kids.Var)
		g.getVar(next.Var)
		g.op("i32.const", status)
		g.call("kids_find")
		g.setVar(kid.Var)
		g.getVar(kid.Var)
		g.op("if")
	}
	look, end := g.label(), g.label()
	g.place(look)
	g.ran()
	g.ifCancelled(func() { started("kids_cancel") })
	if e.Clash {
		find(statusDone)
		started("kids_cancel")
		g.jump(end)
		g.op("end")
	}
	if e.falters != "" && (!e.Clash || e.First) {
		find(statusFaltered)
		started("kids_cancel")
		g.raiseFrom(kid, e.falters)
		g.op("end")
	}
	if g.fn.stops && !e.First {
		find(statusStopped)
		g.stop(func() { started("kids_cancel") })
		g.op("end")
	}
	started("kids_active")
	g.setVar(active.Var)

	// Start another one, unless that would be too many, and look again.
	g.getVar(next.Var)
	g.getVar(count.Var)
	g.op("i32.lt_u")
	if limit != nil && !e.First {
		g.getVar(active.Var)
		g.op("i32.eqz")
		g.getVar(active.Var)
		g.op("f64.convert_i32_u")
		g.expr(limit)
		g.op("f64.lt")
		g.op("i32.or")
		g.op("i32.and")
	}
	g.op("if")
	if e.Loop != nil {
		g.expr(over)
		g.getVar(next.Var)
		g.op("f64.convert_i32_u")
		g.arr("elem", over.typ())
		g.loadElem(over.typ())
		g.setVar(e.Loop.Var)
	}
	for i, a := range e.Arms {
		if e.Loop == nil {
			g.getVar(next.Var)
			g.op("i32.const", i)
			g.op("i32.eq")
			g.op("if")
		}
		for _, cp := range a.Fn.captures {
			g.getVar(cp.from)
		}
		g.op("call", g.user[a.Fn])
		g.adopt(kid)
		if e.First && i == len(e.Arms)-1 {
			g.getVar(kid.Var)
			g.expr(limit)
			g.call("set_limit")
		}
		if e.Loop == nil {
			g.op("end")
		}
	}
	g.getVar(kids.Var)
	g.op("i32.load", 8)
	g.getVar(next.Var)
	g.op("i32.const", 3)
	g.op("i32.shl")
	g.op("i32.add")
	g.getVar(kid.Var)
	g.op("i32.store")
	g.getVar(next.Var)
	g.op("i32.const", 1)
	g.op("i32.add")
	g.setVar(next.Var)
	g.getVar(kid.Var)
	if e.First {
		g.call("resume_timed")
	} else {
		g.call("resume")
	}
	g.op("drop")
	g.setCurrent()
	g.ran()
	g.jump(look)
	g.op("end")

	g.getVar(active.Var)
	g.op("if")
	g.op("br", g.depth-g.w.suspend)
	g.op("end")

	if e.Clash { // nobody won
		if e.falters != "" {
			find(statusFaltered)
			g.raiseFrom(kid, e.falters)
			g.op("end")
		}
		g.ascii("nobody came to the clash")
		g.call("doom")
		g.op("unreachable")
		g.place(end)
		return g.resultOf(kid, e.T)
	}
	for i, a := range e.Arms {
		if a.Decl != nil {
			g.getVar(kids.Var)
			g.op("i32.load", 8)
			g.op("i32.load", 8*i)
			g.load(a.Decl.Var.Type, frameResult)
			g.narrow(a.Decl.Var.Type)
			g.setVar(a.Decl.Var)
			g.notifyVar(a.Decl.Var)
		}
	}
	if e.T == Void {
		return nil
	}
	out := g.newVar(e.T)
	g.getVar(kids.Var)
	if e.T.elem().shift() == 4 {
		g.callKernel("kids_results:4")
	} else {
		g.call("kids_results")
	}
	g.setVar(out.Var)
	return out
}

// ---- Statements that wait ----

// jumpUnless evaluates a condition and jumps if it does not hold.
func (g *generator) jumpUnless(cond Expr, label int) {
	g.cond(g.flat(cond))
	g.op("i32.eqz")
	g.jumpIf(label)
}

func (g *generator) branch(cond Expr, then, other func()) {
	no, end := g.label(), g.label()
	g.jumpUnless(cond, no)
	then()
	g.jump(end)
	g.place(no)
	other()
	g.place(end)
}

func (g *generator) loopWaiting(cond func(end int), body Stmt, post func()) {
	top, next, end := g.label(), g.label(), g.label()
	g.place(top)
	g.checkTime()
	cond(end)
	g.body(body, loop{brk: end, cont: next, waits: true})
	g.place(next)
	post()
	g.jump(top)
	g.place(end)
}

func (g *generator) stmtWaiting(s Stmt) {
	switch s := s.(type) {
	case *VarDecl:
		for _, d := range s.Decls {
			if !mayWait(d.Init) {
				g.stmt(&VarDecl{s.Const, []*Declarator{d}})
				continue
			}
			g.expr(g.flat(d.Init))
			g.setVar(d.Var)
			g.notifyVar(d.Var)
		}
	case *ExprStmt:
		g.flat(s.X)
	case *Block:
		g.block(s.Body)
	case *If:
		g.branch(s.Cond, func() { g.stmt(s.Then) }, func() {
			if s.Else != nil {
				g.stmt(s.Else)
			}
		})
	case *While:
		g.loopWaiting(func(end int) { g.jumpUnless(s.Cond, end) }, s.Body, func() {})
	case *DoWhile:
		top, next, end := g.label(), g.label(), g.label()
		g.place(top)
		g.checkTime()
		g.body(s.Body, loop{brk: end, cont: next, waits: true})
		g.place(next)
		g.jumpUnless(s.Cond, end)
		g.jump(top)
		g.place(end)
	case *For:
		if s.Init != nil {
			g.stmt(s.Init)
		}
		g.loopWaiting(func(end int) {
			if s.Cond != nil {
				g.jumpUnless(s.Cond, end)
			}
		}, s.Body, func() {
			if s.Post != nil {
				g.stmt(&ExprStmt{s.Post})
			}
		})
	case *ForOf:
		if s.As != nil {
			g.stmt(s.As)
			return
		}
		arr, i := g.flat(s.X).(*Ident), g.newVar(Boolean)
		g.op("i32.const", 0)
		g.setVar(i.Var)
		g.loopWaiting(func(end int) {
			g.getVar(i.Var)
			g.getVar(arr.Var)
			g.op("i32.load")
			g.op("i32.ge_u")
			g.jumpIf(end)
		}, &forOfBody{s, arr.Var.Index + g.shift, i.Var.Index + g.shift}, func() {
			g.getVar(i.Var)
			g.op("i32.const", 1)
			g.op("i32.add")
			g.setVar(i.Var)
		})
	case *Return:
		v := g.flat(s.X)
		if v == nil {
			g.give(Void)
			return
		}
		g.expr(v)
		g.give(v.typ())
	case *Falter:
		v := g.flat(s.X)
		g.falter(v.typ(), func() { g.expr(v) })
	case *Doom:
		g.stmt(&Doom{g.flat(s.X)})
	default:
		panic("unknown waiting statement")
	}
}
