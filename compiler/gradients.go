package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// Gradients: gradient(loss(net, x)) runs the ritual and tells how its result would
// change with every float in the first argument.
//
// The compiler makes a second version of the ritual, and of all that it calls. That
// one works in the same way, and also records each step that depends on the first
// argument: the record has the inputs and the result. Afterwards the records are gone
// through from the last to the first, and each one passes on what it gets for its
// result to its inputs. So chants, asks and other rituals need nothing special.
//
//   - For a vector or matrix, a hash table has the address of its gradient. It can
//     also say adWanted: there is none yet, or adUsed: it does not depend on the first
//     argument, but a record refers to it, so it must stay as it is.
//   - For a number there is a cell: the address of its gradient, an f64, or 0 if it
//     does not depend on the first argument. A number has no address of its own, so
//     each variable has a second local for that. Whoever computes a number leaves its
//     cell at adCell. The table has the cells of numbers in archetypes.
//
// What cannot be followed, such as changing a matrix in place that a record refers
// to, is a doom. It must never lead to a wrong gradient.

const (
	adCell   = 56 // address
	adWanted = 1
	adUsed   = 2
	maxNodes = 64 // parameters of a ritual
)

// record: [previous] [kind] [result] [a] [b] [cell] [x f64] [y f64] [k]
const recordSize = 48

// ---- Checking ----

type gradientCall struct {
	pos Pos
	fn  *Func
}

// learns reports whether a t has floats, which a gradient is about. The others, such
// as numbers, are settings.
func learns(t Type, fields map[Type][]Param) bool {
	seen := map[Type]bool{}
	var visit func(t Type) bool
	visit = func(t Type) bool {
		switch {
		case t == packed:
			return false
		case t == Float || t.isFloats() || t.isFixed():
			return true
		case t.isNumbers():
			return false
		case t.isArray():
			return visit(t.elem())
		case seen[t]:
			return false
		}
		seen[t] = true
		for _, f := range fields[t] {
			if visit(f.Type) {
				return true
			}
		}
		return false
	}
	return visit(t)
}

// holdsFloat reports whether a t has a float in a field, where a number has 64 bits.
func holdsFloat(t Type, fields map[Type][]Param, seen map[Type]bool) bool {
	if t.isArray() {
		return holdsFloat(t.elem(), fields, seen)
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	for _, f := range fields[t] {
		if f.Type == Float || holdsFloat(f.Type, fields, seen) {
			return true
		}
	}
	return false
}

func fieldsOf(p *Program) map[Type][]Param {
	out := map[Type][]Param{}
	for _, r := range p.Archetypes {
		out[Type(r.Name)] = r.Fields
	}
	for _, s := range p.Spirits {
		out[Type(s.Name)] = []Param{{Type: nothing}} // so that it is not taken for something plain
	}
	return out
}

func (c *checker) learning(e *Call, t Type) {
	if t.isFixed() {
		fail(e.Args[0].position(), "a %s is a value, like a number: write v = v - g * rate; this is for archetypes and arrays that have some", t)
	}
	if !learns(t, c.fields) {
		fail(e.Args[0].position(), "there is nothing to learn in %s: only floats, vectors and matrices of them change", t)
	}
}

// learningCall checks the calls for training. It returns "" for others.
func (c *checker) learningCall(e *Call, name string) Type {
	count := func(low, high int, usage string) {
		if len(e.Args) < low || len(e.Args) > high {
			fail(e.Pos, "%s() is used like this: %s", name, usage)
		}
	}
	switch name {
	case "gradient":
		const usage = "gradient(loss(net, x)), or gradient(value = loss(net, x)) to keep the result as well"
		count(1, 1, usage)
		inner := e.Args[0]
		if a, ok := inner.(*Assign); ok && a.Op == "" {
			if _, ok := a.Target.(*Ident); !ok {
				fail(a.Pos, "gradient() can only keep the result in a variable")
			}
			inner = a.Value
		}
		call, ok := inner.(*Call)
		if !ok {
			fail(e.Pos, "gradient() is used like this: %s", usage)
		}
		c.expr(e.Args[0], "")
		if call.Fn == nil || call.Fn.Declared || len(call.Args) == 0 {
			fail(call.Pos, "gradient() needs a call of one of your rituals: %s", usage)
		}
		if t := call.Fn.Result; t != Number && t != Float {
			fail(call.Pos, "gradient() needs a ritual that gives a number, but '%s' gives %s", call.Fn.Name, t)
		}
		e.Builtin = "gradient"
		c.gradients = append(c.gradients, gradientCall{e.Pos, call.Fn})
		t := call.Fn.Params[0].Type
		if t.num() == Number && (t == Number || t == Float) {
			return Number
		}
		if t.isFixed() {
			return t
		}
		c.learning(call, t)
		return t
	case "zeros":
		count(1, 1, "zeros(net)")
		t := c.expr(e.Args[0], "")
		c.learning(e, t)
		e.Builtin = name
		return t
	case "descend":
		count(3, 3, "descend(net, gradient, rate)")
		t := c.expr(e.Args[0], "")
		c.learning(e, t)
		c.need(e.Args[1], t)
		c.need(e.Args[2], Number)
		e.Builtin = name
		return Void
	case "adam":
		count(6, 10, "adam(net, gradient, first, second, step, rate), where first and second start as zeros(net), and step as 1. "+
			"Optional: how fast both forget (0.9, 0.999), a tiny number (1e-8) and the decay of weights (0)")
		t := c.expr(e.Args[0], "")
		c.learning(e, t)
		for i, a := range e.Args[1:] {
			if i < 3 {
				c.need(a, t)
			} else {
				c.need(a, Number)
			}
		}
		e.Builtin = name
		return Void
	}
	return ""
}

// flatMath are the functions that do not change with their argument, except for jumps.
var flatMath = map[string]bool{"floor": true, "ceil": true, "trunc": true, "round": true, "sign": true, "random": true}

// checkGradients makes sure that all rituals behind a gradient can be followed.
func (c *checker) checkGradients() {
	c.learned = learned{map[Stmt]bool{}, map[source]bool{}}
	for _, gr := range c.gradients {
		seen := map[*Func]bool{}
		var enter func(f *Func)
		enter = func(f *Func) {
			if seen[f] {
				return
			}
			seen[f] = true
			reject := func(why string, args ...any) {
				fail(gr.pos, "a gradient cannot follow '%s': %s", f.Name, fmt.Sprintf(why, args...))
			}
			switch {
			case f.waits:
				reject("it waits")
			case f.Falters != "":
				reject("it may falter")
			case f.kind == "runes":
				reject("it is made of runes")
			case len(f.Params) > maxNodes:
				reject("it has too many parameters")
			}
			if f.Declared {
				if f.Result.celled() || f.Result == Mat4 || f.Result.isNumbers() || c.archetypes[string(f.Result)] != nil || f.Result.isArray() {
					reject("it is not written in Ritual")
				}
				return
			}
			for _, s := range f.Body {
				walk(s, func(n any) {
					c.learned.note(c.prog, n)
					switch n := n.(type) {
					case *Salvage, *Falter:
						reject("it uses salvage or falter")
					case *Coven:
						reject("it runs several rituals at once")
					case *Bury:
						reject("it uses bury")
					case *Pass:
						enter(n.Fn)
					case *Binary:
						if n.Op == "**" && n.T == Number {
							c.mathUsed["log"] = true
						}
					case *Assign:
						if n.Op == "**" && n.T == Number {
							c.mathUsed["log"] = true
						}
					case *Call:
						if n.Fn != nil {
							enter(n.Fn)
						}
						switch n.Builtin {
						case "gradient", "descend", "adam":
							reject("it uses %s() itself", n.Builtin)
						case "slumber":
							reject("it waits")
						case "mirror":
							reject("it uses mirror() for %s; for vectors and matrices it can", n.T)
						}
						if name, ok := strings.CutPrefix(n.Builtin, "Math."); ok {
							for _, x := range mathDerivatives[name].needs {
								c.mathUsed[x] = true
							}
							if _, ok := mathDerivatives[name]; !ok && !flatMath[name] && name != "min" && name != "max" {
								reject("it uses Math.%s(), which is not supported", name)
							}
						}
					}
				})
			}
			if len(f.captures) > 0 {
				reject("it is part of a coven")
			}
		}
		enter(gr.fn)
	}
}

// ---- The recording version of a ritual ----

// mathDerivatives has kernels (x, y, result) that push the change with x, and with y
// if there is one.
var mathDerivatives = map[string]struct {
	x, y  string
	needs []string
}{
	"abs":   {x: "f64.const 1 x f64.copysign"},
	"sqrt":  {x: "f64.const 0.5 r f64.div"},
	"cbrt":  {x: "f64.const 1 f64.const 3 r f64.mul r f64.mul f64.div"},
	"exp":   {x: "r"},
	"log":   {x: "f64.const 1 x f64.div"},
	"log2":  {x: "f64.const 1.4426950408889634 x f64.div"},
	"log10": {x: "f64.const 0.4342944819032518 x f64.div"},
	"sin":   {x: "x $Math.cos", needs: []string{"cos"}},
	"cos":   {x: "x $Math.sin f64.neg", needs: []string{"sin"}},
	"tan":   {x: "f64.const 1 r r f64.mul f64.add"},
	"atan":  {x: "f64.const 1 f64.const 1 x x f64.mul f64.add f64.div"},
	"hypot": {x: "x r f64.div", y: "y r f64.div"},
	"pow":   {x: "y f64.const 0 f64.eq if:f64 f64.const 0 else y x y f64.const 1 f64.sub $Math.pow f64.mul end", y: "r x $Math.log f64.mul", needs: []string{"log", "pow"}},

	// Operators.
	"neg": {x: "f64.const -1"},
	"+":   {x: "f64.const 1", y: "f64.const 1"},
	"-":   {x: "f64.const 1", y: "f64.const -1"},
	"*":   {x: "y", y: "x"},
	"/":   {x: "f64.const 1 y f64.div", y: "r y f64.div f64.neg"},
	"%":   {x: "f64.const 1", y: "x y f64.div f64.trunc f64.neg"},
}

func (g *generator) tapeFunction(id int) wasmFunc {
	f := *g.tapes[id]
	f.locals = append([]Type(nil), f.locals[:g.declares[g.tapes[id]]]...)
	g.taping, g.cells = true, map[int]int{}
	defer func() { g.taping = false }()
	out := g.compile(&f)
	out.name += "$gradient"
	return out
}

// tape returns the kernel for the recording version of f.
func (g *generator) tape(f *Func) string {
	for i, t := range g.tapes {
		if t == f {
			return "tape:" + strconv.Itoa(i)
		}
	}
	g.tapes = append(g.tapes, f)
	return "tape:" + strconv.Itoa(len(g.tapes)-1)
}

// cellOf returns the local with the cell of a variable.
func (g *generator) cellOf(v *Var) int {
	i, ok := g.cells[v.Index]
	if !ok {
		g.fn.locals = append(g.fn.locals, Boolean)
		i = len(g.fn.locals) - 1 + g.shift
		g.cells[v.Index] = i
	}
	return i
}

// loadCell takes the cell of the last number to a local, and setCell the reverse.
func (g *generator) loadCell(local int) {
	g.op("i32.const", 0)
	g.op("i32.load", adCell)
	g.op("local.set", local)
}

func (g *generator) setCell(local int) {
	g.op("i32.const", 0)
	g.op("local.get", local)
	g.op("i32.store", adCell)
}

func (g *generator) noCell() {
	g.op("i32.const", 0)
	g.op("i32.const", 0)
	g.op("i32.store", adCell)
}

// keepCell is for a number that was just computed for v.
func (g *generator) keepCell(v *Var) {
	if g.taping && v.Type.celled() {
		if v.Global {
			g.callKernel("ad_still")
		} else {
			g.loadCell(g.cellOf(v))
		}
	}
}

// arith emits an operator or function of numbers; the operands also set their cells.
func (g *generator) arith(name string, left, right func(), compute func()) {
	x, y, r := g.temp(Number), g.temp(Number), g.temp(Number)
	cx, cy := g.temp(Boolean), g.temp(Boolean)
	left()
	g.op("local.set", x)
	g.loadCell(cx)
	if right != nil {
		right()
		g.op("local.set", y)
		g.loadCell(cy)
	}
	g.op("local.get", x)
	if right != nil {
		g.op("local.get", y)
	}
	compute()
	g.op("local.tee", r)
	d := mathDerivatives[name]
	g.op("local.get", cx)
	g.op("local.get", x)
	if right != nil {
		g.op("local.get", y)
	} else {
		g.f64(0)
	}
	g.op("local.get", r)
	if right != nil && d.y != "" {
		g.op("local.get", cy)
		g.callKernel("ad_two:%s", name)
	} else {
		g.callKernel("ad_one:%s", name)
	}
	g.release(Number, x)
	g.release(Number, y)
	g.release(Number, r)
	g.release(Boolean, cx)
	g.release(Boolean, cy)
}

// number is value for numbers in a recording version: it sets the cell as well.
func (g *generator) number(e Expr) {
	switch e := e.(type) {
	case *Ident:
		g.plain(e)
		if e.Var != nil && !e.Var.Global {
			g.setCell(g.cellOf(e.Var))
			return
		}
	case *Unary:
		if e.Op == "-" && e.From != Int {
			g.arith("neg", func() { g.expr(e.X) }, nil, func() { g.op("f64.neg") })
			return
		}
		g.plain(e)
		if e.Op == "+" {
			return
		}
	case *Binary:
		if e.From == Int {
			g.plain(e)
			break
		}
		if e.L.typ() != Number || e.R.typ() != Number { // vector @ vector
			g.plain(e)
			return
		}
		if mathDerivatives[e.Op].x != "" || e.Op == "**" {
			g.arithOp(e.Op, func() { g.expr(e.L) }, func() { g.expr(e.R) })
			return
		}
		g.plain(e)
	case *Logical:
		left, cell := g.temp(Number), g.temp(Boolean)
		g.expr(e.L)
		g.op("local.tee", left)
		g.loadCell(cell)
		g.truthy(Number)
		if e.Op == "||" {
			g.op("i32.eqz")
		}
		g.op("if", valF64)
		g.expr(e.R)
		g.op("else")
		g.setCell(cell)
		g.op("local.get", left)
		g.op("end")
		g.release(Number, left)
		g.release(Boolean, cell)
		return
	case *Ternary, *Assign, *CharmArg, *Pass:
		g.plain(e) // the parts set it
		return
	case *Update:
		g.plain(e)
		if id, ok := e.Target.(*Ident); ok && !id.Var.Global {
			g.setCell(g.cellOf(id.Var))
			return
		}
		if _, ok := e.Target.(*Member); ok {
			return
		}
	case *Index:
		t := e.X.typ()
		arr, addr := g.temp(Boolean), g.temp(Boolean)
		g.expr(e.X)
		g.op("local.tee", arr)
		g.indices(e)
		g.address(e, false)
		g.op("local.tee", addr)
		g.loadElem(t)
		g.elemCell(t, arr, addr)
		g.release(Boolean, arr)
		g.release(Boolean, addr)
		return
	case *Member:
		if e.Flow != nil {
			g.plain(e)
			return
		}
		if e.Lanes != nil {
			g.plain(e)
			g.cell()
			g.callKernel("ad_lane:%d", e.Lanes[0])
			return
		}
		if e.Field >= 0 {
			addr := g.temp(Boolean)
			g.expr(e.X)
			g.op("i32.const", g.placeOf(e))
			g.op("i32.add")
			g.op("local.tee", addr)
			g.op("f64.load")
			g.op("local.get", addr)
			g.callKernel("ad_field")
			g.release(Boolean, addr)
			return
		}
		g.plain(e)
	case *Call:
		if e.Fn != nil || e.Flow != nil {
			g.plain(e)
			return
		}
		if name, ok := strings.CutPrefix(e.Builtin, "Math."); ok && !flatMath[name] && e.From != Int {
			if name == "min" || name == "max" {
				g.extreme(e, name)
				return
			}
			compute := func() {
				if op := mathNative[name]; op != "" {
					g.op(op)
				} else {
					g.call(e.Builtin)
				}
			}
			var right func()
			if len(e.Args) > 1 {
				right = func() { g.expr(e.Args[1]) }
			}
			g.arith(name, func() { g.expr(e.Args[0]) }, right, compute)
			return
		}
		g.plain(e)
		switch e.Builtin {
		case "grid.sum", "grid.mean", "grid.max", "grid.min", "grid.crossEntropy", "lane.min", "lane.max":
			return
		}
	default:
		g.plain(e)
	}
	g.noCell()
}

// arithOp is arith for the operators of the language.
func (g *generator) arithOp(op string, left, right func()) {
	name := op
	if op == "**" {
		name = "pow"
	}
	g.arith(name, left, right, func() {
		switch op {
		case "%":
			g.call("mod")
		case "**":
			g.call("Math.pow")
		default:
			g.op(numericOps[op])
		}
	})
}

// elemCell sets the cell of a number that was read from an array or grid.
func (g *generator) elemCell(t Type, arr, addr int) {
	if t.elem() != Float {
		g.noCell()
		return
	}
	g.op("local.get", arr)
	g.op("local.get", addr)
	g.callKernel("ad_elem:%d", t.rank())
}

// extreme emits Math.min and Math.max, which have the cell of the winner.
func (g *generator) extreme(e *Call, name string) {
	best, cell, x, cx := g.temp(Number), g.temp(Boolean), g.temp(Number), g.temp(Boolean)
	for i, a := range e.Args {
		g.expr(a)
		if i == 0 {
			g.op("local.set", best)
			g.loadCell(cell)
			continue
		}
		g.op("local.set", x)
		g.loadCell(cx)
		g.op("local.get", cell)
		g.op("local.get", cx)
		g.op("local.get", best)
		g.op("local.get", x)
		g.op(winner[name])
		g.op("select")
		g.op("local.set", cell)
		g.op("local.get", best)
		g.op("local.get", x)
		g.op(mathNative[name])
		g.op("local.set", best)
	}
	g.op("local.get", best)
	g.setCell(cell)
	g.release(Number, best)
	g.release(Number, x)
	g.release(Boolean, cell)
	g.release(Boolean, cx)
}

// tapeCall calls the recording version of f. The cells of numbers go through memory.
//
// With again, that is only for the way back: until then it keeps what goes into f, and
// forgets what f did.
func (g *generator) tapeCall(f *Func, count int, again bool, arg func(i int)) {
	cells := make([]int, count)
	for i := range count {
		arg(i)
		if f.Declared {
			g.boxed(f.Params[i].Type)
		}
		if !f.Params[i].Type.celled() {
			continue
		}
		if f.Declared {
			g.callKernel("ad_still")
		} else {
			cells[i] = g.temp(Boolean)
			g.loadCell(cells[i])
		}
	}
	if f.Declared {
		g.callUser(f)
		return
	}
	for i, cell := range cells {
		if f.Params[i].Type.celled() {
			g.op("i32.const", g.nodes(i))
			g.op("local.get", cell)
			g.op("i32.store")
			g.release(Boolean, cell)
		}
	}
	name := g.tape(f)
	if again {
		g.index["user:"+name[5:]] = g.user[f]
		name = "again:" + name[5:]
	}
	g.callKernel("%s", name)
	g.ranFn(f)
	g.checkFault(f)
}

// sweeping tells the host about a sweep, like movedOnCard.
func (g *generator) sweeping(what string) string {
	if g.cards == nil {
		return ""
	}
	return fmt.Sprintf("#0 i32.load %d if %s $moved end", g.cards.at+4, what)
}

// nodes is where the cell of parameter i is passed.
func (g *generator) nodes(i int) int {
	if g.nodesAt == 0 {
		g.nodesAt = g.reserve(4 * maxNodes)
	}
	return g.nodesAt + 4*i
}

func (g *generator) tapeStart() {
	for i, p := range g.fn.Params {
		if p.Type.celled() {
			g.op("i32.const", g.nodes(i))
			g.op("i32.load")
			g.op("local.set", g.cellOf(&Var{Index: i}))
		}
	}
}

// gradient emits gradient(f(...)), outside of a recording version.
func (g *generator) gradient(e *Call) {
	inner := e.Args[0]
	keep, _ := inner.(*Assign)
	if keep != nil {
		inner = keep.Value
	}
	call := inner.(*Call)
	f := call.Fn
	state, result, val := g.temp(Boolean), g.temp(Boolean), g.temp(Number)
	var args []int
	for _, a := range call.Args {
		i := g.temp(a.typ())
		g.expr(a)
		g.op("local.set", i)
		args = append(args, i)
	}
	g.callKernel("ad_open")
	g.op("local.set", state)
	first := f.Params[0].Type
	if first.celled() {
		g.op("i32.const", 8*first.slots())
		g.call("alloc")
	} else {
		g.op("local.get", args[0])
		if first == Mat4 { // others may share it, and they are not the first argument
			g.callKernel("copy:2:2")
			g.op("local.tee", args[0])
			first = "float[,]"
		}
		g.callKernel("watch:%s", first)
	}
	g.op("local.set", result)
	for i, p := range f.Params {
		if p.Type.celled() {
			g.op("i32.const", g.nodes(i))
			if i == 0 && first.isVec() {
				g.op("i32.const", 0)
				g.op("local.get", result)
				g.callKernel("ad_begin:%d", first.lanes())
			} else if i == 0 {
				g.op("local.get", result)
			} else {
				g.op("i32.const", 0)
			}
			g.op("i32.store")
		}
	}
	for _, i := range args {
		g.op("local.get", i)
	}
	g.callKernel("%s", g.tape(f))
	g.ranFn(f)
	g.op("local.set", val)
	if f.stops { // the records are of no use then
		g.op("i32.const", 0)
		g.op("i32.load", faultFlag)
		g.op("if")
		g.op("local.get", state)
		g.callKernel("ad_close")
		g.op("end")
		g.checkFault(f)
	}
	g.callKernel("ad_run")
	g.op("local.get", state)
	g.callKernel("ad_close")
	if holdsFloat(first, g.fields, map[Type]bool{}) {
		g.op("local.get", result)
		g.callKernel("narrow:%s", first)
	}
	if g.cards != nil && g.cards.runs[f] {
		g.ran()
	} else if g.cards != nil {
		g.made()
	}
	if keep != nil {
		v := keep.Target.(*Ident).Var
		g.op("local.get", val)
		g.narrow(v.Type)
		g.setVar(v)
		g.notifyVar(v)
	}
	g.op("local.get", result)
	if first.celled() {
		g.load(first, 0)
	}
	for i, a := range call.Args {
		g.release(a.typ(), args[i])
	}
	g.release(Boolean, state)
	g.release(Boolean, result)
	g.release(Number, val)
}

func (g *generator) learningCall(e *Call) {
	if e.Builtin == "gradient" {
		g.gradient(e)
		return
	}
	t := e.Args[0].typ()
	for _, a := range e.Args {
		g.expr(a)
	}
	if e.Builtin == "adam" {
		for _, x := range []float64{0.9, 0.999, 1e-8, 0}[len(e.Args)-6:] {
			g.f64(x)
		}
		g.callKernel("adam_setup")
	}
	g.callKernel("%s:%s", e.Builtin, t)
	if e.Builtin == "zeros" {
		return
	}
	if g.cards != nil && !t.isFloats() {
		g.made()
	}
	seen := map[source]bool{} // tell the curses
	var visit func(t Type)
	visit = func(t Type) {
		switch {
		case t.isFloats() || t.isArray() && t.elem().isFixed():
			seen[arraySource(t)] = true
		case t.isArray():
			visit(t.elem())
		default:
			for _, f := range g.fields[t] {
				s := fieldSource(t, f.Name)
				if seen[s] || !learns(f.Type, g.fields) {
					continue
				}
				seen[s] = true
				visit(f.Type)
			}
		}
	}
	visit(t)
	for _, cu := range g.curses {
		for s := range cu.sources {
			if seen[s] {
				g.notify(s)
				break
			}
		}
	}
}

// ---- Rules ----

// rule says what a kernel records, and how its gradient goes back to its inputs.
type rule struct {
	// record pushes a, b, the cell of a number among the operands, x, y and k. It may
	// use the parameters of the kernel and its result, "out".
	record string
	// back has the locals r (the record), o, a, b, c (the cell), x, y, k, and g: the
	// gradient of the result. For a kernel that gives a number, that is an f64.
	back   string
	number bool // the kernel gives a number
	before string
}

const cell = "#0 i32.load 56"

// give passes on a gradient, if somebody wants it. rank is that of the receiver and
// from that of the gradient. A fresh one may be kept.
func give(to string, rank, from int, gradient string, fresh bool) string {
	own := "#0"
	if fresh {
		own = "#1"
	}
	return fmt.Sprintf(" %s $ad_on if %s %s %s $ad_give:%d:%d end ", to, to, gradient, own, rank, from)
}

func giveCell(gradient string) string {
	return " c if c c f64.load " + gradient + " f64.add f64.store end "
}

// ruleOf returns the rule for a kernel. Those without one do not depend on their
// inputs in a way that a gradient could tell, such as comparisons.
func ruleOf(name string) (rule, bool) {
	part := strings.Split(name, ":")
	n := func(i int) int { return atoi(part[i]) }
	rank := atoi(part[len(part)-1])
	r := strconv.Itoa(rank)
	one := "a #0 #0 f64.const 0 f64.const 0 #0" // records only a
	both := "a b #0 f64.const 0 f64.const 0 #0" // two arrays
	withX := "a #0 #0 x f64.const 0 #0"         // an array and a setting
	const touch = "a $ad_touch "                // it changes a
	const sum = " @g g .data g .len $r_sum "    // of the gradient
	const minus = " f64.const -1 f64.mul "      // for numbers
	neg := func(s, r string) string { return s + " #1 $un:neg:" + r }
	switch part[0] {
	case "bin":
		ra, rb := n(2), n(3)
		R := max(ra, rb)
		Rs := strconv.Itoa(R)
		bin := func(op, x string, rx int, y string, ry int, reuse string) string {
			return fmt.Sprintf(" %s %s %s $bin:%s:%d:%d ", x, y, reuse, op, rx, ry)
		}
		if verbs[part[1]] == "" { // a comparison
			return rule{}, false
		}
		if ra > 0 && rb > 0 {
			back := map[string]string{
				"add": give("a", ra, R, "g", false) + give("b", rb, R, "g", false),
				"sub": give("a", ra, R, "g", false) + give("b", rb, R, "g #0 $un:neg:"+Rs, true),
				"mul": give("a", ra, R, bin("mul", "g", R, "b", rb, "#0"), true) + give("b", rb, R, bin("mul", "g", R, "a", ra, "#0"), true),
				"div": give("a", ra, R, bin("div", "g", R, "b", rb, "#0"), true) +
					give("b", rb, R, neg(bin("div", bin("mul", "g", R, "o", R, "#0"), R, "b", rb, "#1"), Rs), true),
			}[part[1]]
			return rule{record: both, back: back}, true
		}
		dot := func(x string) string { return " @g @" + x + " g .data " + x + " .data g .len $r_dot " }
		back := map[string]string{
			"add": give("a", R, R, "g", false) + giveCell(sum),
			"mul": give("a", R, R, bin("mul", "g", R, "x", 0, "#0"), true) + giveCell(dot("a")),
		}[part[1]]
		if ra == 0 {
			if part[1] == "sub" {
				back = give("a", R, R, "g #0 $un:neg:"+Rs, true) + giveCell(sum)
			} else if part[1] == "div" {
				back = give("a", R, R, neg(bin("div", bin("mul", "g", R, "o", R, "#0"), R, "a", R, "#1"), Rs), true) +
					" c if " + bin("div", "g", R, "a", R, "#0") + " =a c c f64.load @a a .data a .len $r_sum f64.add f64.store end "
			}
		} else if part[1] == "sub" {
			back = give("a", R, R, "g", false) + giveCell(sum+minus)
		} else if part[1] == "div" {
			back = give("a", R, R, bin("div", "g", R, "x", 0, "#0"), true) + giveCell(dot("o")+"x f64.div"+minus)
		}
		return rule{record: "a #0 " + cell + " x f64.const 0 #0", back: back}, true
	case "un":
		if part[1] == "neg" {
			return rule{record: one, back: give("a", rank, rank, "g #0 $un:neg:"+r, true)}, true
		}
		if derivatives[part[1]] == "" {
			return rule{}, false
		}
		return rule{record: one, back: give("a", rank, rank, "g a o x $der:"+part[1]+":"+r, true)}, true
	case "cumsum":
		return rule{record: withX, back: give("a", rank, rank, "g x f64.const 1 $cumsum:"+r, true)}, true
	case "patches":
		return rule{before: "#32 $alloc =k k kh f64.store k kw f64.store 8 k s f64.store 16 k z f64.store 24", record: "a #0 #0 f64.const 0 f64.const 0 k",
			back: give("a", 4, 4, "g a k f64.load k f64.load 8 k f64.load 16 k f64.load 24 $unpatch", true)}, true
	case "packed":
		return rule{before: "#24 $alloc =k k height f64.store k wide f64.store 8 k bits f64.store 16", record: "a b d f64.const 0 f64.const 0 k",
			back: give("a", 2, 2, "g b c k f64.load k f64.load 8 k f64.load 16 $unpacked $transpose:2 $matmul:2:2", true)}, true
	case "leaky":
		return rule{record: withX, back: give("a", rank, rank, "g a o x $der:leaky:"+r, true)}, true
	case "clamp":
		return rule{record: one, back: give("a", rank, rank, "g a o x $der:clamp:"+r, true)}, true
	case "pow":
		return rule{record: "a #0 " + cell + " y f64.const 0 #0",
			back: give("a", rank, rank, fmt.Sprintf("a x f64.const 1 f64.sub #0 $pow:%s x #1 $bin:mul:%s:0 g #1 $bin:mul:%s:%s", r, r, r, r), true) +
				" c if a #0 $un:log:" + r + " o #1 $bin:mul:" + r + ":" + r + " =a c c f64.load @g @a g .data a .data g .len $r_dot f64.add f64.store end "}, true
	case "softmax", "log_softmax":
		return rule{record: one, back: give("a", rank, rank, "g o $back_"+part[0]+":"+r, true)}, true
	case "sum":
		return rule{number: true, record: one, back: give("a", rank, rank, "a g $filled:"+r, true)}, true
	case "mean":
		return rule{number: true, record: one, back: give("a", rank, rank, "a g a .len f64.convert_i32_u f64.div $filled:"+r, true)}, true
	case "max", "min": // several winners share it
		return rule{number: true, record: "a #0 #0 out f64.const 0 #0",
			back: " a x #0 $bin:eq:" + r + ":0 =b " + give("a", rank, rank, "b g @b b .data b .len $r_sum f64.div #1 $bin:mul:"+r+":0", true)}, true
	case "reduce":
		less := rank - 1
		back := give("a", rank, rank, "g a x $unreduce:"+r, true)
		switch part[1] {
		case "mean":
			back = give("a", rank, rank, "g a x $unreduce:"+r+" o .len f64.convert_i32_u a .len f64.convert_i32_u f64.div #1 $bin:mul:"+r+":0", true)
		case "max", "min":
			back = fmt.Sprintf(" a o a x $unreduce:%s #2 $bin:eq:%s:%s =b", r, r, r) +
				give("a", rank, rank, fmt.Sprintf("g b x $reduce:sum:%s #0 $bin:div:%d:%d a x $unreduce:%s b #1 $bin:mul:%s:%s", r, less, less, r, r, r), true)
		}
		return rule{record: withX, back: back}, true
	case "join":
		return rule{record: "a b #0 x f64.const 0 #0", back: give("a", rank, rank, "g a x #0 $cut:"+r, true) + give("b", rank, rank, "g b x #1 $cut:"+r, true)}, true
	case "take":
		return rule{record: "a #0 #0 f64.const 0 f64.const 0 k", back: " a $ad_on if a $ad_into:" + r + " .data =b g .data =c " + product("a", 1, rank, rank) + " =r" +
			count("i", "k .len", "b k .data i #3 << + f64.load i32.trunc_sat_f64_u r * #2 << + c r $add_to c r #2 << + =c") + " end"}, true
	case "row":
		if part[1] != "2" {
			return rule{}, false
		}
		return rule{record: withX, back: " a $ad_on if a $ad_into:" + r + " .data x i32.trunc_sat_f64_u g .len * #2 << + g .data g .len $add_to end"}, true
	case "slice":
		if part[1] != "2" {
			return rule{}, false
		}
		return rule{record: "a #0 #0 from f64.const 0 #0", back: " a $ad_on if a $ad_into:" + r + " .data x f64.const 0 f64.max " + dim("a", 0, rank) +
			" f64.convert_i32_u f64.min i32.trunc_sat_f64_u " + product("a", 1, rank, rank) + " * #2 << + g .data g .len $add_to end"}, true
	case "copy":
		if part[1] != "2" {
			return rule{}, false
		}
		return rule{record: one, back: give("a", rank, rank, "g", false)}, true
	case "reshape":
		if part[1] != "2" {
			return rule{}, false
		}
		from := n(2)
		return rule{record: one, back: give("a", from, from, fmt.Sprintf("g a $like_shape:%d", from), true)}, true
	case "transpose":
		return rule{record: one, back: give("a", rank, rank, "g $transpose:"+r, true)}, true
	case "permute": // k has the way back
		way, back := "", ""
		for i := range rank {
			way += fmt.Sprintf(" k x%d #%s $axis #3 << + f64.const %d f64.store", i, r, i)
			back += fmt.Sprintf(" k f64.load %d", 8*i)
		}
		return rule{before: "#" + strconv.Itoa(8*rank) + " $alloc =k" + way, record: "a #0 #0 f64.const 0 f64.const 0 k", back: give("a", rank, rank, "g"+back+" $permute:"+r, true)}, true
	case "where":
		rm, ra, rb := n(1), n(2), n(3)
		R := max(rm, ra, rb)
		return rule{record: "a b #0 f64.const 0 f64.const 0 m",
			back: give("a", ra, R, fmt.Sprintf("k g f64.const 0 $one $where:%d:%d:1", rm, R), true) + give("b", rb, R, fmt.Sprintf("k f64.const 0 $one g $where:%d:1:%d", rm, R), true)}, true
	case "one":
		return rule{record: "#0 #0 " + cell + " f64.const 0 f64.const 0 #0", back: giveCell(sum)}, true
	case "dot":
		return rule{number: true, record: both, back: give("a", 1, 1, "b g #0 $bin:mul:1:0", true) + give("b", 1, 1, "a g #0 $bin:mul:1:0", true)}, true
	case "matvec":
		return rule{record: both, back: give("a", 2, 2, "g b $outer", true) + give("b", 1, 1, "g a $vecmat", true)}, true
	case "vecmat":
		return rule{record: both, back: give("a", 1, 1, "b g $matvec", true) + give("b", 2, 2, "a g $outer", true)}, true
	case "mul4":
		return rule{record: both, back: give("a", 2, 2, "g b $transpose:2 $mul4", true) + give("b", 2, 2, "a $transpose:2 g $mul4", true)}, true
	case "matmul":
		ra, rb := n(1), n(2)
		back := give("a", ra, ra, fmt.Sprintf("g b $transpose:%d $2~matmul:%d:%d", rb, ra, rb), true)
		if ra == rb {
			back += give("b", rb, rb, fmt.Sprintf("a $transpose:%d g $1~matmul:%d:%d", ra, ra, ra), true)
		} else {
			back += give("b", 2, 2, fmt.Sprintf("a $flat:%d $transpose:2 g $flat:%d $1~matmul:2:2", ra, ra), true)
		}
		return rule{record: both, back: back}, true
	case "cross_entropy":
		return rule{number: true, record: both, back: give("a", 2, 2, "g a b $back_entropy", true)}, true
	case "convert", "gather", "pile":
		if part[1] != "2" && part[0] != "pile" {
			return rule{}, false
		}
		check := "a $ad_on"
		if part[0] == "gather" {
			check = "a $ad_any"
		} else if part[0] == "pile" { // the table has it if it came with the first argument
			check = "a $ad_val"
		}
		return rule{before: check + " if $ad_lost end"}, true
	case "fill", "slot", "pop", "elem_w", "at_w":
		if part[1] != "2" && part[1][0] != 'v' {
			return rule{}, false
		}
		return rule{before: touch}, true
	}
	return rule{}, false
}

// derivatives of the functions in tensors.go, times G. A is the argument and O the
// result; s is a setting.
var derivatives = map[string]string{
	"abs":      "G A zero f32x4.lt #-2147483648 i32x4.splat v128.and v128.xor A zero f32x4.ne v128.and",
	"sqrt":     "G f32.const 0.5 f32x4.splat f* O f/",
	"exp":      "G O f*",
	"log":      "G A f/",
	"tanh":     "G one O O f* f- f*",
	"sigmoid":  "G O f* one O f- f*",
	"relu":     "G A zero f32x4.gt v128.and",
	"sin":      "G A #2 $v_sin f*",
	"cos":      "G A #0 $v_sin f* f32x4.neg",
	"erf":      "G f32.const 1.1283791670955126 f32x4.splat f* A A f* f32x4.neg $v_exp f*",
	"gelu":     "G one A f32.const 0.70710678118654752 f32x4.splat f* $v_erf f+ f32.const 0.5 f32x4.splat f* A f32.const 0.3989422804014327 f32x4.splat f* A A f* f32.const -0.5 f32x4.splat f* $v_exp f* f+ f*",
	"silu":     "one one A f32x4.neg $v_exp f+ f/ =t G t O one t f- f* f+ f*",
	"softplus": "G one one A f32x4.neg $v_exp f+ f/ f*",
	"elu":      "G G O one f+ f* A zero f32x4.gt v128.bitselect",
	"leaky":    "G G s f* A zero f32x4.gt v128.bitselect",
	"clamp":    "G A O f32x4.eq v128.and",
}

func (g *generator) gradientKernels(part []string, rank int) (kernel, bool) {
	r := strconv.Itoa(rank)
	at := func(i int) string { // the tape, the table, its mask and the number of entries
		if g.tapeAt == 0 {
			g.tapeAt = g.reserve(16)
		}
		return "#" + strconv.Itoa(g.tapeAt+4*i)
	}
	node := "#" + strconv.Itoa(adCell)
	if k, ok := g.backKernels(part); ok {
		return k, true
	}
	if k, ok := g.laneGradients(part); ok {
		return k, true
	}
	switch part[0] {
	case "t": // the kernel after it, and a record
		return g.recording(strings.Join(part[1:], ":")), true
	case "back": // the kernel after it: goes through one record
		if part[1] == "again" {
			return g.gradientKernels([]string{"back_again", part[2]}, rank)
		}
		rl, _ := ruleOf(strings.Join(part[1:], ":"))
		if g.cards != nil {
			rl.back = cardBack(part[1:], rank, rl.back)
		}
		locals := "o:i a:i b:i c:i x:f y:f k:i i:i "
		load := "r i32.load 8 =o r i32.load 12 =a r i32.load 16 =b r i32.load 20 =c r f64.load 24 =x r f64.load 32 =y r i32.load 40 =k "
		if rl.number {
			return kernel{"r:i", "", locals + "g:f", load + "o f64.load =g g f64.const 0 f64.eq if return end " + rl.back}, true
		}
		return kernel{"r:i", "", locals + "g:i", load + "o $ad_val =g g #3 < if return end " + rl.back}, true
	case "again": // calls a ritual, and leaves a record to do that again; see tapeCall
		f := g.tapes[rank]
		g.kernel("tape:" + r) // now, because ad_run has to know all kinds of records
		params, args, keep, marks := "", "", "", ""
		for i, p := range f.Params {
			name, op := "p"+strconv.Itoa(i), "i32.store "
			switch t := p.Type; {
			case t.isVec():
				params, op = params+name+":v ", "v128.store "
			case t.num() == Number:
				params, op = params+name+":f ", "f64.store "
			default:
				params += name + ":i "
			}
			args += name + " "
			keep += fmt.Sprintf(" k %s %s%d", name, op, 24*i)
			if p.Type.celled() {
				keep += fmt.Sprintf(" k #%d i32.load i32.store %d", g.nodes(i), 24*i+16)
			}
			if p.Type.isFloats() { // it has to stay as it is
				marks += " " + name + " $ad_keep"
			}
		}
		return kernel{params, "i", "k:i s:i o:i", fmt.Sprintf("#%d $alloc =k%s $region =s %s$user:%d =o s o #%d $ad_tidy =o%s o $ad_val if o return end #%s o #0 #0 #0 f64.const 0 f64.const 0 k $ad_push o #1 $ad_put o",
			24*len(f.Params), keep, args, rank, f.Result.moveLayout(), marks, g.adKind("back:again:"+r))}, true
	case "ad_tidy": // (record of a region, a value, its layout) -> it, without what else is in the region
		spill := "#" + strconv.Itoa(g.reserve(8))
		return kernel{"s:i p:i l:i", "i", "", g.sweeping("s i32.load 4 #0") + " s $sweep " + spill + " p i32.store " + spill + " l $rescue $rescue_rest " + g.sweeping("#0 #1") +
			fmt.Sprintf(" #%d s i32.load i32.store %s i32.load", regionHead, spill)}, true
	case "back_again": // (record): records it now, in a table of its own
		f := g.tapes[rank]
		cells, args := "", ""
		for i, p := range f.Params {
			op := "i32.load "
			if p.Type.isVec() {
				op = "v128.load "
			} else if p.Type.num() == Number {
				op = "f64.load "
			}
			args += fmt.Sprintf("k %s%d ", op, 24*i)
			if p.Type.celled() {
				cells += fmt.Sprintf(" #%d k i32.load %d i32.store", g.nodes(i), 24*i+16)
			}
		}
		R := strconv.Itoa(f.Result.rank())
		entries := func(body string) string {
			return count("i", "mask #1 +", "old i #3 << + =e e i32.load if "+body+" end")
		}
		return kernel{"r:i", "", "g:i k:i old:i mask:i n:i s:i o:i i:i e:i v:i", `r i32.load 8 $ad_val =g g #3 < if return end r i32.load 40 =k
			` + at(1) + " i32.load =old " + at(2) + " i32.load =mask " + at(3) + " i32.load =n $region =s " +
			at(1) + " mask #1 + #3 << $alloc i32.store " + at(1) + " i32.load old mask #1 + #3 << memory.copy " + at(0) + " #0 i32.store" + cells + `
			` + args + "$tape:" + r + " =o #0 i32.load " + strconv.Itoa(faultFlag) + " if return end o $ad_on if o g #1 $ad_give:" + R + ":" + R + " end " + node + " #8 $alloc i32.store $ad_run" +
			entries("e i32.load 4 #1 == if e i32.load $ad_val =v v #2 i32.gt_u if e v i32.store 4 end end") + `
			` + at(1) + " old i32.store " + at(2) + " mask i32.store " + at(3) + " n i32.store " +
			g.sweeping("s i32.load 4 #0") + " s $sweep" + entries("e i32.load 4 s i32.load 4 >= if e #4 + #"+strconv.Itoa(48<<4|2)+" $rescue end") + " $rescue_rest " +
			g.sweeping("#0 #1") + fmt.Sprintf(" #%d s i32.load i32.store", regionHead)}, true
	case "back_lin":
		return kernel{"r:i", "", "g:f a:i", `r i32.load 8 f64.load =g
			r i32.load 12 =a a if a a f64.load g r f64.load 24 f64.mul f64.add f64.store end
			r i32.load 16 =a a if a a f64.load g r f64.load 32 f64.mul f64.add f64.store end`}, true
	case "back_elem": // back_elem:rank
		if g.cards != nil {
			return kernel{"r:i", "", "p:i", `r i32.load 12 $ad_into:` + r + ` =p p #3 $current p .data r i32.load 40 + =p p p f32.load f64.promote_f32 r i32.load 8 f64.load f64.add f32.demote_f64 f32.store`}, true
		}
		return kernel{"r:i", "", "p:i", `r i32.load 12 $ad_into:` + r + ` .data r i32.load 40 + =p p p f32.load f64.promote_f32 r i32.load 8 f64.load f64.add f32.demote_f64 f32.store`}, true

	// ---- The table ----

	case "ad_open": // -> what ad_close needs; gradients can only run in others through timers
		return kernel{"", "i", "s:i", `#24 $alloc =s s ` + at(0) + ` #16 memory.copy s ` + node + ` i32.load i32.store 16
			` + at(0) + ` #0 i32.store ` + at(1) + ` #1024 $alloc i32.store ` + at(2) + ` #127 i32.store ` + at(3) + ` #0 i32.store ` + node + ` #0 i32.store s`}, true
	case "ad_close":
		return kernel{"s:i", "", "", at(0) + ` s #16 memory.copy ` + node + ` s i32.load 16 i32.store`}, true
	case "ad_slot": // (address) -> its entry, or an empty one
		return kernel{"k:i", "i", "i:i e:i", `k #3 >> #-1640531527 * #15 >> =i
			loop:i32 ` + at(1) + ` i32.load i ` + at(2) + ` i32.load & #3 << + =e
				e i32.load k == e i32.load ! | if e return end i #1 + =i br 0 end`}, true
	case "ad_val": // (address) -> the address of its gradient, adWanted, adUsed or 0
		return kernel{"k:i", "i", "", "k $ad_slot i32.load 4"}, true
	case "ad_on": // (address) -> whether it depends on the first argument
		return kernel{"k:i", "i", "v:i", "k $ad_val =v v #0 != v #2 != &"}, true
	case "ad_put": // (address, value)
		return kernel{"k:i v:i", "", "e:i old:i n:i i:i", `k $ad_slot =e
			e i32.load if e v i32.store 4 return end
			e k i32.store e v i32.store 4 ` + at(3) + " " + at(3) + ` i32.load #1 + i32.store
			` + at(3) + ` i32.load #1 << ` + at(2) + ` i32.load > if
				` + at(1) + ` i32.load =old ` + at(2) + ` i32.load #1 + =n
				` + at(1) + ` n #4 << $alloc i32.store ` + at(2) + ` n #1 << #1 - i32.store ` +
			count("i", "n", `old i #3 << + =e e i32.load if e i32.load $ad_slot e #8 memory.copy end`) + ` end`}, true

	// ---- Records ----

	case "ad_push": // (kind, result, a, b, cell, x, y, k)
		return kernel{"kind:i o:i a:i b:i c:i x:f y:f k:i", "", "r:i", `#` + strconv.Itoa(recordSize) + ` $alloc =r r ` + at(0) + ` i32.load i32.store r kind i32.store 4
			r o i32.store 8 r a i32.store 12 r b i32.store 16 r c i32.store 20 r x f64.store 24 r y f64.store 32 r k i32.store 40 ` + at(0) + ` r i32.store`}, true
	case "ad_rec": // the same, if an input matters -> whether it does
		mark := func(p string) string { return p + " $ad_keep " }
		return kernel{"kind:i o:i a:i b:i c:i x:f y:f k:i", "i", "", `a $ad_on b $ad_on | c | ! if #0 return end
			` + mark("a") + mark("b") + mark("k") + `kind o a b c x y k $ad_push #1`}, true
	case "ad_keep": // (array, or 0): a record refers to it, so it has to stay as it is
		return kernel{"p:i", "", "", `p ! if return end p $ad_val ! if p #2 $ad_put return end p #1 + $ad_val if p #1 + #0 $ad_put end`}, true

	// ---- Into arrays ----
	//
	// A new float can replace one in an array or grid, as long as no record refers to all of it.
	// For such an array, the table also has the address after its own. A record of this takes
	// the gradient of the element away, because what was there before does not matter anymore.
	// The elements of an array of small vectors have cells of their own.

	case "ad_enter": // (array of floats, address of an element that is new)
		return kernel{"a:i p:i", "", "c:i v:i", node + ` i32.load =c a $ad_val =v
			v c | ! if return end
			v if a $ad_change_in else a #1 $ad_put a #1 + #2 $ad_put end
			#` + g.adKind("back_enter") + ` #0 a #0 c f64.const 0 f64.const 0 p a .data - $ad_push`}, true
	case "back_enter":
		look := ""
		if g.cards != nil {
			look = " v #3 $current"
		}
		return kernel{"r:i", "", "v:i p:i x:f c:i", `r i32.load 12 $ad_val =v v #3 < if return end` + look + `
			v .data r i32.load 40 + =p p f32.load f64.promote_f32 =x p f32.const 0 f32.store r i32.load 20 =c c if c c f64.load x f64.add f64.store end`}, true
	case "ad_change_in": // (array of floats): one of its elements is about to change
		return kernel{"a:i", "", "", `a $ad_val if a #1 + $ad_val ! if $ad_changed end end`}, true
	case "ad_enter_vec": // ad_enter_vec:lanes, or 0 for a number in one (array of small vectors, address)
		kind := " p $ad_vstore:" + r
		if rank == 0 {
			kind = " p $ad_store"
		}
		return kernel{"a:i p:i", "", "", "a #1 + $ad_val if $ad_changed end " + node + " i32.load if a $ad_val ! if a #2 $ad_put end end" + kind}, true
	case "ad_stays": // (array of small vectors, index of an element that is about to change)
		return kernel{"a:i i:f", "", "", `a $ad_val #0 != i a .len f64.convert_i32_u f64.eq & if $ad_changed end`}, true
	case "ad_changed":
		return kernel{"", "", "", g.words("a gradient cannot follow a change of a vector or matrix that was used before; make a new one instead") + ` $doom unreachable`}, true
	case "ad_one": // ad_one:function (cell of x, x, y, result)
		d := mathDerivatives[part[1]]
		return kernel{"cx:i x:f y:f r:f", "", "o:i", `cx ! if ` + node + ` #0 i32.store return end
			#8 $alloc =o #` + g.adKind("back_lin") + ` o cx #0 #0 ` + d.x + ` f64.const 0 #0 $ad_push ` + node + ` o i32.store`}, true
	case "ad_two": // ad_two:function (cell of x, x, y, result, cell of y)
		d := mathDerivatives[part[1]]
		return kernel{"cx:i x:f y:f r:f cy:i", "", "o:i", `cx cy | ! if ` + node + ` #0 i32.store return end
			#8 $alloc =o #` + g.adKind("back_lin") + ` o cx cy #0 cx if:f64 ` + d.x + ` else f64.const 0 end cy if:f64 ` + d.y + ` else f64.const 0 end #0 $ad_push ` + node + ` o i32.store`}, true
	case "ad_elem": // ad_elem:rank (array, address of an element)
		return kernel{"a:i p:i", "", "o:i", `a $ad_on if #8 $alloc =o #` + g.adKind("back_elem:"+r) + ` o a #0 #0 f64.const 0 f64.const 0 p a .data - $ad_push end ` + node + ` o i32.store`}, true
	case "ad_field": // (address of a number in an archetype)
		return kernel{"p:i", "", "", node + ` p $ad_val i32.store`}, true
	case "ad_store": // the same, after storing one there
		return kernel{"p:i", "", "c:i", node + ` i32.load =c c p $ad_val | if p c $ad_put end`}, true

	// ---- What cannot be followed ----

	case "ad_still":
		return kernel{"", "", "", node + ` i32.load if ` + g.words("a gradient can only follow a number into an element of an array of floats, not into another array, a top-level variable, a setting or a summoned ritual") + ` $doom unreachable end`}, true
	case "ad_touch": // (array): it is about to change
		return kernel{"a:i", "", "", `$ad_still a $ad_val if $ad_changed end`}, true
	case "ad_change": // (left, right or 0): += and the like
		return kernel{"a:i b:i", "", "", node + ` i32.load b $ad_on | a $ad_val | if ` + g.words("a gradient cannot follow += and the like, which change a vector or matrix in place; write x = x + y") + ` $doom unreachable end`}, true
	case "ad_lost":
		return kernel{"", "", "", g.words("a gradient cannot go through a conversion") + " $doom unreachable"}, true
	case "ad_any": // (array of arrays)
		return kernel{"a:i", "i", "i:i", count("i", "a .len", "a .data i #3 << + i32.load $ad_on if #1 return end") + "#0"}, true

	// ---- Going back ----

	case "ad_run":
		body := ""
		for i, kind := range g.adKinds {
			body += fmt.Sprintf(" kind #%d == if r $%s br 1 end", i+1, kind)
		}
		return kernel{"", "", "r:i kind:i n:i", node + ` i32.load =r r ! if return end r f64.const 1 f64.store ` + at(0) + ` i32.load =r
			block loop r ! br_if 1
				n #1 + =n n #255 & ! if $now drop end
				r i32.load 4 =kind block ` + body + ` end
				r i32.load =r br 0
			end end`}, true
	case "ad_give": // ad_give:rank:rank (receiver, gradient, whether it can be kept)
		R := part[2]
		r := part[1]
		if g.cards != nil {
			return kernel{"a:i g:i own:i", "", "v:i h:i", `a $ad_val =v g a $sum_to:` + R + `:` + r + ` =h
				v #1 == if
					h g == own ! & if h $copyf:2:` + r + ` =h end
					a h $ad_put
				else v h $add_to_it:` + r + ` h g != own | if h $unneeded end end`}, true
		}
		return kernel{"a:i g:i own:i", "", "v:i h:i", `a $ad_val =v g a $sum_to:` + R + `:` + r + ` =h
			v #1 == if
				h g == own ! & if h $copy:2:` + r + ` =h end
				a h $ad_put
			else v h #5 $bin:add:` + r + `:` + r + ` drop end`}, true
	case "ad_into": // ad_into:rank (array) -> its gradient, to add something to
		return kernel{"a:i", "i", "v:i", `a $ad_val =v v #1 == if a $like:2:` + r + ` =v a v $ad_put end v`}, true
	case "add_to": // (data, more data, count)
		return kernel{"p:i q:i n:i", "", "", each("n", "p q", "p", func(load string) string { return "p " + load + " q " + load + " f+" })}, true
	case "add_to_it": // add_to_it:rank (array, more of the same size)
		return kernel{"v:i h:i", "", "", "v .data h .data h .len $add_to"}, true
	case "add_at": // (array, less, from which number on)
		return kernel{"v:i g:i at:i", "", "", "v .data at #2 << + g .data g .len $add_to"}, true
	case "add_rows": // add_rows:rank (matrix, rows, their places)
		return kernel{"v:i g:i k:i", "", "i:i n:i p:i", product("v", 1, rank, rank) + " =n g .data =p" +
			count("i", "k .len", "v .data k .data i #3 << + f64.load i32.trunc_sat_f64_u n * #2 << + p n $add_to p n #2 << + =p")}, true
	case "filled": // filled:rank (array, x) -> as large, with x everywhere
		return kernel{"a:i x:f", "i", "", "a $like:2:" + r + " =a a x $fill:2 a"}, true
	case "like_shape": // like_shape:rank (g, a) -> g in the shape of a
		return kernel{"g:i a:i", "i", "c:i", "a $like:2:" + r + " =c c .data g .data g .len #2 << memory.copy c"}, true
	case "flat": // flat:rank (a) -> a matrix with all rows; it shares the numbers
		return kernel{"a:i", "i", "c:i", `#24 $alloc =c c a .len i32.store c a .len i32.store 4 c a .data i32.store 8
			c ` + product("a", 0, rank-1, rank) + ` i32.store 12 c ` + dim("a", rank-1, rank) + ` i32.store 16 c`}, true
	case "outer": // (a, b) -> a matrix with every product
		return kernel{"a:i b:i", "i", "c:i i:i p:i q:i n:i s:v", "a .len b .len $grid:2:2 =c c .data =q" +
			count("i", "a .len", "a .data i #2 << + v128.load32_splat =s b .data =p b .len =n"+
				each("n", "p q", "q", func(load string) string { return "s p " + load + " f*" })) + "c"}, true
	case "cut": // cut:rank (g, a, direction, 1 for the last part) -> the part of g for a
		at := func(x string) string {
			return sizesAt(x, rank) + " axis #2 << + #" + r + " axis - $prod #2 <<"
		}
		return kernel{"g:i a:i x:f last:i", "i", "axis:i c:i n:i m:i p:i q:i i:i", `x #` + r + ` $axis =axis a $like:2:` + r + ` =c ` + at("a") + ` =n ` + at("g") + ` =m
			g .data last if:i32 m n - else #0 end + =p c .data =q` +
			repeat("i", sizesAt("a", rank)+" axis $prod", "q p n memory.copy p m + =p q n + =q") + "c"}, true
	case "der": // der:function:rank (g, a, result, setting)
		body := derivatives[part[1]]
		return kernel{"g:i a:i o:i x:f", "i", "c:i n:i p:i q:i u:i w:i G:v A:v O:v one:v zero:v s:v t:v", `f32.const 1 f32x4.splat =one x f32.demote_f64 f32x4.splat =s
			a $like:2:` + r + ` =c g .data =p a .data =q o .data =u c .data =w a .len =n` +
			each("n", "p q u w", "w", func(load string) string {
				return "p " + load + " =G q " + load + " =A u " + load + " =O " + body
			}) + "c"}, true
	case "back_softmax", "back_log_softmax": // (g, result)
		first := "p q w $r_dot"
		each1 := "q LOAD p LOAD s f- f*"
		if part[0] == "back_log_softmax" {
			first, each1 = "p w $r_sum", "p LOAD q LOAD $v_exp s f* f-"
		}
		return kernel{"g:i o:i", "i", "c:i w:i n:i p:i q:i u:i i:i s:v", `g $like:2:` + r + ` =c g .data =p o .data =q c .data =u ` + dim("g", rank-1, rank) + " =w" +
			repeat("i", product("g", 0, rank-1, rank), first+" f32.demote_f64 f32x4.splat =s w =n"+
				each("n", "p q u", "u", func(load string) string { return strings.ReplaceAll(each1, "LOAD", load) })) + "c"}, true
	case "back_entropy": // (g, scores, places)
		return kernel{"g:f a:i b:i", "i", "c:i i:i p:i", `a #0 $softmax:2 =c` +
			count("i", "b .len", `c .data i a .d1 * b .data i #3 << + f64.load i32.trunc_sat_f64_u + #2 << + =p p p f32.load f32.const -1 f32.add f32.store`) +
			`c g a .d0 f64.convert_i32_u f64.div #1 $bin:mul:2:0`}, true

	// ---- Learning ----

	case "adam_setup": // (step, rate, forget, forget, tiny, decay) -> where they are
		return kernel{"t:f rate:f b1:f b2:f eps:f decay:f", "i", "p:i", `t t f64.floor f64.ne t f64.const 1 f64.lt | if ` + g.words("the first step of adam() is 1, not ") + ` t $num_to_str $concat $doom unreachable end
			#56 $alloc =p p rate f64.store p b1 f64.store 8 p b2 f64.store 16 p eps f64.store 24 p decay f64.store 32
			p f64.const 1 b1 t i32.trunc_sat_f64_u $powi f64.sub f64.store 40 p f64.const 1 b2 t i32.trunc_sat_f64_u $powi f64.sub f64.store 48 p`}, true
	case "powi":
		return kernel{"x:f n:i", "f", "r:f", `f64.const 1 =r block loop n ! br_if 1 n #1 & if r x f64.mul =r end x x f64.mul =x n #1 >> =n br 0 end end r`}, true
	case "watch", "narrow", "zeros", "descend", "adam":
		return g.learningKernel(part[0], Type(part[1])), true
	}
	return kernel{}, false
}

// recording wraps a kernel, so that it leaves a record. It never reuses an operand.
func (g *generator) recording(name string) kernel {
	rl, _ := ruleOf(name)
	part := strings.Split(name, ":")
	k := g.kernelCode(name)
	call := ""
	for _, p := range strings.Fields(k.params) {
		n, _, _ := strings.Cut(p, ":")
		if n == "f" {
			call += "#0 "
		} else {
			call += n + " "
		}
	}
	if part[0] == "fill" || part[0] == "slot" || part[0] == "pop" || part[0] == "elem_w" || part[0] == "at_w" || rl.record == "" {
		if part[0] != "convert" && part[0] != "gather" && part[0] != "pile" {
			first, _, _ := strings.Cut(k.params, ":")
			if part[0] == "pop" { // there is no number
				first = "#56 #0 i32.store " + first
			}
			return kernel{k.params, k.result, "", first + " $ad_touch " + call + "$" + name}
		}
		return kernel{k.params, k.result, "", rl.before + " " + call + "$" + name}
	}
	if g.cards != nil && carded(cardName(name)) {
		name = "c0:" + cardName(name)
	}
	record := " #" + g.adKind("back:"+strings.Join(part, ":"))
	if rl.number {
		return kernel{k.params, "f", "out:f o:i", rl.before + " " + call + "$" + name + " =out #8 $alloc =o" + record + " o " + rl.record + " $ad_rec ! if #0 =o end #56 o i32.store out"}
	}
	locals := "out:i"
	if rl.before != "" {
		locals += " k:i"
	}
	return kernel{k.params, "i", locals, rl.before + " " + call + "$" + name + " =out" + record + " out " + rl.record + " $ad_rec if out #1 $ad_put end out"}
}

// adKind returns the number for records that the given kernel goes through.
func (g *generator) adKind(back string) string {
	for i, k := range g.adKinds {
		if k == back {
			return strconv.Itoa(i + 1)
		}
	}
	g.adKinds = append(g.adKinds, back)
	return strconv.Itoa(len(g.adKinds))
}

// learningKernel goes through all floats in a t. The objects that come with the
// first one, such as a gradient, have the same form.
//
//	watch (net) -> its gradient, which is 0 so far
//	narrow (gradient): its sums have 64 bits, and now its floats become floats
//	zeros (net) -> the same without telling the table
//	descend (net, gradient, rate)
//	adam (net, gradient, first, second, settings)
//
// For a small vector, they get its address, and watch also where the gradient goes. For a
// float4x4, they get the address of the pointer: it is a value, so what changes is a new
// one for this place, and others that shared the old one keep it.
func (g *generator) learningKernel(name string, t Type) kernel {
	makes := name == "watch" || name == "zeros"
	objects, params, rest := []string{"w"}, "w:i", ""
	switch name {
	case "descend":
		objects, params, rest = []string{"w", "g"}, "w:i g:i rate:f", " rate"
	case "adam":
		objects, params, rest = []string{"w", "g", "m", "v"}, "w:i g:i m:i v:i s:i", " s"
	}
	inner := func(u Type, place func(object string) string) string { // the same for a part
		out := ""
		for _, o := range objects {
			out += " " + place(o)
		}
		return out + rest + " $" + name + ":" + string(u)
	}
	same := "" // the lengths have to be equal
	for _, o := range objects[1:] {
		same += fmt.Sprintf(" w .len %s .len != if w %s $misfit:compare:%d:%d unreachable end", o, o, t.rank(), t.rank())
	}
	// step changes a number of the net, and its first and second.
	step := func(at int, load, store string) string {
		text := " w w LOAD g LOAD rate f64.mul f64.sub STORE"
		if name == "adam" {
			text = ` m m LOAD s f64.load 8 f64.mul g LOAD f64.const 1 s f64.load 8 f64.sub f64.mul f64.add STORE
				v v LOAD s f64.load 16 f64.mul g LOAD g LOAD f64.mul f64.const 1 s f64.load 16 f64.sub f64.mul f64.add STORE
				w w LOAD w LOAD s f64.load 32 f64.mul m LOAD s f64.load 40 f64.div v LOAD s f64.load 48 f64.div f64.sqrt s f64.load 24 f64.add f64.div f64.add
				s f64.load f64.mul f64.sub STORE`
		}
		return strings.ReplaceAll(strings.ReplaceAll(text, "LOAD", fmt.Sprintf(load, at)), "STORE", fmt.Sprintf(store, at))
	}
	switch {
	case t.isVec():
		if name == "watch" {
			n := strconv.Itoa(t.lanes())
			return kernel{"w:i c:i", "", "", "w $ad_seen:" + n + " ! if w c $ad_begin:" + n + " drop end"}
		}
		body := ""
		for i := range t.lanes() {
			body += step(4*i, "f32.load %d f64.promote_f32", "f32.demote_f64 f32.store %d")
		}
		return kernel{params, "", "", body}
	case t == Mat4:
		switch name {
		case "watch":
			return kernel{params, "i", "", "w $own4 w i32.load $watch:float[,]"}
		case "zeros":
			return kernel{params, "i", "", "w i32.load $like:2:2"}
		}
		body := ""
		for _, o := range objects {
			if o != "g" {
				body += o + " $own4 "
			}
		}
		return kernel{params, "", "", body + inner("float[,]", func(o string) string { return o + " i32.load" })}
	case t.isFloats():
		like := "w $like:2:" + strconv.Itoa(t.rank())
		switch name {
		case "watch": // the same matrix may be in several places, but learns only once
			if g.cards != nil { // the card can make them there
				like = "w f64.const 0 $filled:" + strconv.Itoa(t.rank())
			}
			return kernel{params, "i", "c:i", like + " =c w $ad_val if c return end w c $ad_put c"}
		case "zeros":
			return kernel{params, "i", "", like}
		case "descend":
			return kernel{params, "", "n:i p:i q:i r:v", same + " rate f32.demote_f64 f32x4.splat =r w .data =p g .data =q w .len =n" +
				each("n", "p q", "p", func(load string) string { return "p " + load + " q " + load + " r f* f-" })}
		}
		setting := func(local string, f string) string { return " " + f + " f32.demote_f64 f32x4.splat =" + local }
		return kernel{params, "", "n:i p:i q:i a:i b:i i:i G:v M:v V:v rate:v b1:v c1:v b2:v c2:v eps:v decay:v f1:v f2:v", same +
			setting("rate", "s f64.load") + setting("b1", "s f64.load 8") + setting("c1", "f64.const 1 s f64.load 8 f64.sub") +
			setting("b2", "s f64.load 16") + setting("c2", "f64.const 1 s f64.load 16 f64.sub") + setting("eps", "s f64.load 24") + setting("decay", "s f64.load 32") +
			setting("f1", "s f64.load 40") + setting("f2", "s f64.load 48") + " w .data =p g .data =q m .data =a v .data =b w .len =n" +
			each("n", "p q a b", "p", func(load string) string {
				store := "v128.store"
				if load != "v128.load" {
					store = "v128.store32_lane 0"
				}
				return "q " + load + " =G a " + load + " b1 f* G c1 f* f+ =M a M " + store + " b " + load + " b2 f* G G f* c2 f* f+ =V b V " + store +
					" p " + load + " p " + load + " decay f* M f1 f/ V f2 f/ f32x4.sqrt eps f+ f/ f+ rate f* f-"
			})}
	case t.isArray() && t.elem().isVec():
		shift := strconv.Itoa(t.elem().shift())
		elem := func(o string) string { return o + " .data i #" + shift + " << +" }
		switch name {
		case "watch": // its elements have to stay where they are
			return kernel{params, "i", "c:i i:i", "w .len $new_array:" + shift + " =c w #2 $ad_put" + count("i", "w .len", elem("w")+" "+elem("c")+" $watch:"+string(t.elem())) + "c"}
		case "zeros":
			return kernel{params, "i", "", "w .len $new_array:" + shift}
		}
		return kernel{params, "", "i:i", same + count("i", "w .len", inner(t.elem(), elem))}
	case t.isArray():
		elem := func(o string) string { return o + " .data i #3 << + i32.load" }
		if t.elem() == Mat4 {
			elem = func(o string) string { return o + " .data i #3 << +" }
		}
		if makes {
			return kernel{params, "i", "c:i i:i", "w .len $new_array =c" + count("i", "w .len", "c .data i #3 << +"+inner(t.elem(), elem)+" i32.store") + "c"}
		}
		return kernel{params, "", "i:i", same + count("i", "w .len", inner(t.elem(), elem))}
	}
	body := ""
	size := 0
	for _, f := range g.fields[t] {
		at := strconv.Itoa(size)
		size += 8 * f.Type.slots()
		switch {
		case f.Type.isVec() && name == "watch":
			body += " w #" + at + " + c #" + at + " + $watch:" + string(f.Type)
		case f.Type == Float && name == "narrow":
			body += " w w f64.load " + at + " f32.demote_f64 f64.promote_f32 f64.store " + at
		case name == "narrow" && !holdsFloat(f.Type, g.fields, map[Type]bool{}):
		case f.Type.isVec() && name == "zeros":
		case f.Type.isVec():
			body += inner(f.Type, func(o string) string { return o + " #" + at + " +" })
		case f.Type == Float && name == "watch":
			body += " w #" + at + " + $ad_val ! if w #" + at + " + c #" + at + " + $ad_put end"
		case f.Type == Float && name == "zeros":
		case f.Type == Float:
			body += step(size-8, "f64.load %d", "f32.demote_f64 f64.promote_f32 f64.store %d")
		case learns(f.Type, g.fields):
			part := inner(f.Type, func(o string) string {
				if f.Type == Mat4 {
					return o + " #" + at + " +"
				}
				return o + " i32.load " + at
			})
			if makes {
				body += " c" + part + " i32.store " + at
			} else {
				body += part
			}
		case makes: // the rest stays the same
			body += " c w f64.load " + at + " f64.store " + at
		}
	}
	if makes {
		made := "#" + strconv.Itoa(size) + " $alloc =c"
		if tag := g.tags[t]; tag != 0 { // see spirits.go
			made = "#" + strconv.Itoa(size+8) + " $alloc =c c #" + strconv.Itoa(tag) + " i32.store c #8 + =c"
		}
		return kernel{params, "i", "c:i", made + body + " c"}
	}
	return kernel{params, "", "", body}
}

// ---- On the graphics card ----

// withCard finishes the code of a kernel for gradients. "@g" says that the program is about to
// read the numbers of g itself, and "$2~name" that nobody needs the second operand afterwards.
// Operations that the card can do, may go there; see works.go.
func (g *generator) withCard(code string) string {
	if !strings.ContainsAny(code, "@~") && g.cards == nil {
		return code
	}
	var out []string
	for _, w := range strings.Fields(code) {
		loose := "0"
		if len(w) > 2 && w[0] == '$' && w[2] == '~' {
			loose, w = w[1:2], "$"+w[3:]
		}
		if w[0] == '@' {
			if g.cards == nil {
				continue
			}
			w = w[1:] + " #1 $current"
		} else if w[0] == '$' && g.cards != nil && carded(cardName(w[1:])) {
			w = "$c" + loose + ":" + cardName(w[1:])
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// cardName is the name of a kernel for floats in cardKernel.
func cardName(name string) string {
	own, rest, _ := strings.Cut(name, ":")
	switch own {
	case "copy", "reshape", "row", "slice":
		if strings.HasPrefix(rest, "2:") {
			return own + "f:" + rest
		}
	}
	return name
}

func withoutCard(name string) string {
	own, rest, more := strings.Cut(name, ":")
	switch own {
	case "copyf", "reshapef", "rowf", "slicef":
		own = strings.TrimSuffix(own, "f")
	}
	if more {
		own += ":" + rest
	}
	return own
}

// cardBack is the way back in a program that uses the card.
func cardBack(part []string, rank int, back string) string {
	r := strconv.Itoa(rank)
	switch part[0] {
	case "take":
		back = " a $ad_on if a $ad_into:" + r + " g k $add_rows:" + r + " end"
	case "row":
		back = " a $ad_on if a $ad_into:" + r + " g x i32.trunc_sat_f64_u g .len * $add_at:1 end"
	case "slice":
		back = " a $ad_on if a $ad_into:" + r + " g x f64.const 0 f64.max " + dim("a", 0, rank) +
			" f64.convert_i32_u f64.min i32.trunc_sat_f64_u " + product("a", 1, rank, rank) + " * $add_at:1 end"
	case "matvec", "vecmat", "mul4": // these are for the processor
		back = " @g @a @b " + back
	}
	if part[0] == "sum" || part[0] == "mean" || part[0] == "max" || part[0] == "min" || part[0] == "dot" || part[0] == "cross_entropy" { // g is a number
		return back
	}
	return back + " g $unneeded"
}
