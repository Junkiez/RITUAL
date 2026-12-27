package compiler

// Calculating with 32 bits: a number has 64 bits, but int + int is an int, and float * float
// a float. What they are mixed with decides: with a number, the result is a number. Numbers
// that are written in the program, and immortals that only stand for one, have no size of
// their own, so i + 1 is an int and x * 0.5 a float.
//
// The checker calls all of these Number, and exprBase.From says which ones have 32 bits. A
// float result is what rounding the result with 64 bits gives, which is the same for + - * /
// and the square root. So whatever does not know about this can work with 64 bits and round.
//
// Between two instructions, a value is always an f64; code.op notes the last conversion, and
// toInt and demote take it back if they come right after it.

func (t Type) isWhole() bool { return t == Int || t == Byte || t == Tiny }

// constant returns the value of a written number, or of what is made of them.
func constant(e Expr) (v float64, ok bool) {
	v, ok = written(e)
	return v, ok && v == v
}

func written(e Expr) (float64, bool) {
	if e.swap() != nil {
		return 0, false
	}
	switch e := e.(type) {
	case *NumLit:
		return e.Val, true
	case *Ident:
		if e.Var != nil && e.Var.value != nil {
			return *e.Var.value, true
		}
	case *Member:
		if id, ok := e.X.(*Ident); ok && id.Name == "Math" && id.Var == nil {
			v, ok := mathConst[e.Name]
			return v, ok
		}
	case *Unary:
		if v, ok := constant(e.X); ok && e.Call == nil && (e.Op == "-" || e.Op == "+") {
			if e.Op == "-" {
				v = -v
			}
			return v, true
		}
	case *Binary:
		if e.Call != nil {
			return 0, false
		}
		l, left := constant(e.L)
		r, right := constant(e.R)
		if !left || !right {
			return 0, false
		}
		switch e.Op {
		case "+":
			return l + r, true
		case "-":
			return l - r, true
		case "*":
			return l * r, true
		case "/":
			return l / r, r != 0
		}
	}
	return 0, false
}

func isWholeNumber(v float64) bool {
	return v >= -1<<31 && v < 1<<31 && v == float64(int(v))
}

// isLength recognizes x.length, m.rows and m.columns.
func isLength(e Expr) bool {
	m, ok := e.(*Member)
	return ok && m.T == Number && m.Flow == nil && m.Swap == nil && m.Glyph < 0 && m.Field < 0 && m.Lanes == nil &&
		(m.Name == "length" || m.Name == "rows" || m.Name == "columns")
}

// fits reports whether e can be an operand where the result is a t, which is Int or Float.
func fits(e Expr, t Type) bool {
	if e.typ() != Number {
		return false
	}
	from := e.from()
	if t == Float && (from == Float || from == Half) || from == Byte || from == Tiny || from == t {
		return true
	}
	v, ok := constant(e)
	if t == Int {
		return ok && isWholeNumber(v) || isLength(e)
	}
	return ok
}

// shared32 returns Int or Float if that is what all of these are together, or "".
func shared32(parts ...Expr) Type {
	for _, t := range []Type{Int, Float} {
		some, all := false, true
		for _, e := range parts {
			some = some || e.typ() == Number && e.from() == t
			all = all && fits(e, t)
		}
		if some && all {
			return t
		}
	}
	return ""
}

// round32 is shared32, which also rounds the written numbers.
func round32(parts ...Expr) Type {
	t := shared32(parts...)
	if t == Float {
		for _, e := range parts {
			if _, ok := constant(e); ok {
				e.setAs(Float)
			}
		}
	}
	return t
}

// result32 returns what an operator gives: Int, Float or "" for a number or another type.
func result32(op string, l, r Expr) Type {
	t := round32(l, r)
	switch op {
	case "+", "-", "*", "%":
		return t
	case "/", "**":
		if t == Float {
			return t
		}
	case "&", "|", "^", "<<", ">>":
		if t == Int {
			return t
		}
	}
	return ""
}

// ---- Code generation ----

const single Type = "f32" // a scratch local with 32 bits

// isSlim reports whether a variable is a local with 32 bits. Parameters have 64, and so do
// the locals of a ritual that waits.
func (g *generator) isSlim(v *Var) bool {
	return (v.Type == Int || v.Type == Float) && !v.Global && g.shift == 0 && v.Index >= len(g.fn.Params)
}

// toInt turns the number on the stack into an integer. With known, it is a whole one that fits.
func (g *generator) toInt(known bool) {
	switch {
	case g.undo("f64.convert_i32_s"), g.undo("f64.convert_i32_u"):
	case known:
		g.op("i32.trunc_sat_f64_s")
	default:
		g.call("to_int")
	}
}

func (g *generator) demote() {
	if !g.undo("f64.promote_f32") {
		g.op("f32.demote_f64") // the only place where the generator does this
	}
}

// whole pushes a number as an integer, without its fraction.
func (g *generator) whole(e Expr) {
	if v, ok := constant(e); ok && isWholeNumber(v) {
		g.op("i32.const", int(v))
		if g.taping {
			g.noCell()
		}
		return
	}
	if b, ok := e.(*Binary); ok && !g.taping && b.Call == nil && b.Swap == nil && b.Op == "/" && b.L.from() == Int {
		if v, ok := constant(b.R); ok && isWholeNumber(v) && v > 0 {
			g.whole(b.L)
			g.op("i32.const", int(v))
			g.op("i32.div_s")
			return
		}
	}
	g.value(e)
	g.toInt(e.from().isWhole() || isLength(e))
}

// single pushes a number as a float.
func (g *generator) single(e Expr) {
	if v, ok := constant(e); ok {
		g.f32(float32(v))
		if g.taping {
			g.noCell()
		}
		return
	}
	g.value(e)
	g.demote()
}

// binary32 emits an operator for t, which is Int or Float. The left side is on the stack as a
// number.
func (g *generator) binary32(op string, t Type, r Expr) {
	if t == Float && op == "**" {
		g.power32(r)
		return
	}
	if t == Float {
		g.demote()
		g.single(r)
		g.op("f32" + numericOps[op][3:])
		if signOps[op] == "" {
			g.op("f64.promote_f32")
		}
		return
	}
	g.toInt(true)
	g.whole(r)
	switch {
	case signOps[op] != "":
		g.op(signOps[op])
		return
	case bitwiseOps[op] != "":
		g.op(bitwiseOps[op])
	case op == "%":
		if v, ok := constant(r); !ok || v == 0 { // x % 0 is 0
			by := g.temp(Boolean)
			g.op("local.tee", by)
			g.op("local.get", by)
			g.op("i32.eqz")
			g.op("i32.or")
			g.release(Boolean, by)
		}
		g.op("i32.rem_s")
	default:
		g.op(map[string]string{"+": "i32.add", "-": "i32.sub", "*": "i32.mul"}[op])
	}
	g.op("f64.convert_i32_s")
}

// push32 pushes an operand of binary32 as a number.
func (g *generator) push32(e Expr, t Type) {
	if t == Float {
		g.single(e)
		g.op("f64.promote_f32")
	} else {
		g.whole(e)
		g.op("f64.convert_i32_s")
	}
}

// math32 emits a function of Math whose arguments and result are ints or floats.
func (g *generator) math32(e *Call, name string) {
	if e.From == Float && floatMath[name] {
		for _, a := range e.Args {
			g.single(a)
			g.op("f64.promote_f32")
		}
		g.floatCall(name)
		return
	}
	if e.From == Float {
		for i, a := range e.Args {
			g.single(a)
			if i > 0 {
				g.op("f32." + name)
			}
		}
		if name != "min" && name != "max" {
			g.op("f32." + name)
		}
		g.op("f64.promote_f32")
		return
	}
	x, y := g.temp(Boolean), g.temp(Boolean)
	g.whole(e.Args[0])
	if name == "abs" {
		g.op("local.tee", x)
		g.op("local.get", x)
		g.op("i32.const", 31)
		g.op("i32.shr_s")
		g.op("local.tee", y)
		g.op("i32.xor")
		g.op("local.get", y)
		g.op("i32.sub")
	} else {
		for _, a := range e.Args[1:] {
			g.whole(a)
			g.op("local.set", y)
			g.op("local.tee", x)
			g.op("local.get", y)
			g.op("local.get", x)
			g.op("local.get", y)
			g.op(map[string]string{"min": "i32.lt_s", "max": "i32.gt_s"}[name])
			g.op("select")
		}
	}
	g.op("f64.convert_i32_s")
	g.release(Boolean, x)
	g.release(Boolean, y)
}

// hasWhole reports whether all indices of an element are integers, so that comparing them
// with the sizes is enough.
func (g *generator) hasWhole(ix *Index) bool {
	if g.taping || ix.Flat || ix.X.typ() == String {
		return false
	}
	some := false
	for _, e := range append([]Expr{ix.I}, ix.More...) {
		some = some || e.from().isWhole()
		if !fits(e, Int) {
			return false
		}
	}
	return some
}

// wholeAddress turns an array or grid and its indices on the stack into an address.
func (g *generator) wholeAddress(ix *Index, writes bool) {
	t := ix.X.typ()
	if t == Mat4 {
		t = "float[,]"
	}
	shift := t.elem().shift()
	if t.isGrid() {
		g.callKernel("place:%d:%d", shift, t.rank())
		return
	}
	arr, i := g.temp(Boolean), g.temp(Boolean)
	g.op("local.set", i)
	g.op("local.tee", arr)
	g.op("i32.load")
	g.op("local.get", i)
	g.op("i32.gt_u")
	g.op("if", valI32)
	g.op("local.get", arr)
	g.op("i32.load", 8)
	g.op("local.get", i)
	g.op("i32.const", shift)
	g.op("i32.shl")
	g.op("i32.add")
	g.op("else") // adds an element, or explains the mistake
	g.op("local.get", arr)
	g.op("local.get", i)
	g.op("f64.convert_i32_s")
	if writes {
		g.arr("elem_w", t)
	} else {
		g.arr("elem", t)
	}
	g.op("end")
	g.release(Boolean, i)
	g.release(Boolean, arr)
}
