package compiler

import (
	"slices"
	"strconv"
	"strings"
)

// Vectors and matrices: arrays of "float", "half", "int", "byte" and "tiny", and grids of
// them, which have a fixed size in 2 or more directions. These types say how a value is
// stored. When a program reads one it gets a number, and it rounds when it stores a number:
// exprBase.As marks where that happens. Only float and int also calculate with fewer bits;
// see whole.go.

const (
	Float Type = "float" // 32 bits
	Half  Type = "half"  // 16 bits
	Int   Type = "int"   // 32 bits, whole; larger numbers wrap around
	Byte  Type = "byte"  // 0 to 255; the same
	Tiny  Type = "tiny"  // -128 to 127; the same
)

const maxRank = 8

func (t Type) isSmall() bool { return t == Float || t == Half || t.isWhole() }

// typeAliases are shorter names for the most common types.
var typeAliases = map[string]Type{"vector": "float[]", "matrix": "float[,]", "cube": "float[,,]"}

func (t Type) isGrid() bool { return strings.HasSuffix(string(t), ",]") }

// num returns the type that a value has while the program works with it.
func (t Type) num() Type {
	if t.isSmall() {
		return Number
	}
	return t
}

// isTensor reports whether t is an array or grid of floats, bytes or the like.
func (t Type) isTensor() bool {
	return (t.isArray() || t.isGrid()) && t.elem().isSmall()
}

// isFloats reports whether operators such as + and @ work with t.
func (t Type) isFloats() bool { return t.isTensor() && t.elem() == Float }

func (t Type) rank() int {
	if t.isGrid() {
		return 1 + strings.Count(string(t), ",")
	}
	if t == Mat4 {
		return 2
	}
	return 1
}

// shift is the size of an element of this type, as a power of 2.
func (t Type) shift() int {
	switch t {
	case Float, Int:
		return 2
	case Half:
		return 1
	case Byte, Tiny:
		return 0
	case "float3", "float4":
		return 4
	}
	return 3
}

// code names an element type for the kernels that look at the values. The others
// only need the shift.
func (t Type) code() string {
	switch t {
	case Tiny:
		return "t"
	case Int:
		return "i"
	}
	return string('0' + rune(t.shift()))
}

func gridOf(elem Type, rank int) Type {
	return elem + "[" + Type(strings.Repeat(",", rank-1)) + "]"
}

// ---- Checking ----

// accept reports whether e, which has been checked, can become a t. That may
// round it.
func (c *checker) accept(e Expr, t Type) bool {
	if c.becomes(e.typ(), t) {
		return true
	}
	if t.num() == Number && e.typ() == Number {
		if t != Number && e.from() != t && !(t == Int && e.from().isWhole()) {
			e.setAs(t)
		}
		return true
	}
	return false
}

// gridOps are the operators for vectors and matrices, with the names of their kernels.
var gridOps = map[string]string{"+": "add", "-": "sub", "*": "mul", "/": "div", "<": "lt", ">": "gt", "<=": "le", ">=": "ge", "**": "pow", "@": "@"}

func isGridOp(op string) bool { return gridOps[op] != "" }

// literal returns the type that a list such as [[1, 2], [3, 4]] has where only
// floats make sense, or "" if e is something else.
func literal(e Expr) Type {
	rank := 0
	for {
		l, ok := e.(*ArrayLit)
		if !ok {
			break
		}
		if rank++; len(l.Elems) == 0 {
			break
		}
		e = l.Elems[0]
	}
	if rank == 0 || rank > maxRank {
		return ""
	}
	return gridOf(Float, rank)
}

// widen makes floats of halves, bytes and so on, because only floats can calculate.
// It returns the type of the expression, which has been checked.
func (c *checker) widen(e *Expr) Type {
	t := (*e).typ()
	if !t.isTensor() || t.elem() == Float {
		return t
	}
	x := *e
	w := &Call{exprBase: exprBase{Pos: x.position(), T: gridOf(Float, t.rank())}, Callee: &Ident{Name: "floats"}, Args: []Expr{x}, Builtin: "grid.floats"}
	*e = w
	return w.T
}

// gridBinary returns the type of an operator on vectors and matrices.
func (c *checker) gridBinary(op string, l, r Type, pos Pos) Type {
	for _, t := range []Type{l, r} {
		if t.isArray() && t.elem() == Number || t.isTensor() && t.elem() == Byte {
			fail(pos, "'%s' works with floats, not %s: use floats(...)", op, t)
		}
	}
	floats := func(t Type) bool { return t.isFloats() || t == Number }
	if floats(l) && floats(r) {
		switch op {
		case "+", "-", "*", "/", "<", ">", "<=", ">=":
			switch {
			case r == Number || r != Number && l != Number && l.rank() >= r.rank():
				return l
			default:
				return r
			}
		case "**":
			if r == Number {
				return l
			}
		case "@":
			if l == Number || r == Number {
				break
			}
			a, b := l.rank(), r.rank()
			c.matmul = c.matmul || a > 1 && b > 1
			switch {
			case a == 1 && b == 1:
				return Number
			case a == 2 && b == 1 || a == 1 && b == 2:
				return "float[]"
			case a > 1 && (b == 2 || a == b):
				return l
			}
		}
	}
	fail(pos, "operator '%s' cannot be applied to %s and %s", op, l, r)
	return ""
}

// gridIndex checks x[...] where that is a grid, or float[...] which makes something.
func (c *checker) gridIndex(e *Index) Type {
	if id, ok := e.X.(*Ident); ok && c.lookup(id.Name, id.Pos) == nil {
		made, isAlias := typeAliases[id.Name]
		if elem := Type(id.Name); !isAlias && elem.isSmall() {
			if len(e.More) >= maxRank {
				fail(e.Pos, "there are at most %d sizes", maxRank)
			}
			made = gridOf(elem, 1+len(e.More))
		}
		if made != "" && c.prog.typeName(id.Name, id.Pos) == "" {
			if len(e.More)+1 != made.rank() {
				fail(e.Pos, "%s needs %d size(s), got %d", id.Name, made.rank(), 1+len(e.More))
			}
			c.need(e.I, Number)
			for _, x := range e.More {
				c.need(x, Number)
			}
			e.Make = made
			return made
		}
	}
	t := c.expr(e.X, "")
	c.solid(e.Pos, t)
	if t.isTome() {
		c.tomeKey(e.X, e.I, e.More)
		call := c.ask("$read", e.Pos, e.X, e.I)
		e.Swap, e.From = &Flow{Out: call}, call.From
		return call.T
	}
	c.need(e.I, Number)
	for _, x := range e.More {
		c.need(x, Number)
	}
	if t == vision {
		if len(e.More) != 1 {
			fail(e.Pos, "a vision needs 2 indices: sky[y, x]")
		}
		if !isPlace(e.X) { // it is there twice then
			fail(e.Pos, "put the vision in a variable first")
		}
		i := c.ask("$spot", e.Pos, e.X, e.I, e.More[0])
		e.X = done(&Member{exprBase: exprBase{Pos: e.Pos, T: "float4[]"}, X: e.X, Name: "pixels", Glyph: -1, Field: 2})
		e.I, e.More = done(i), nil
		return "float4"
	}
	if id, ok := e.X.(*Ident); ok && t.isFloats() && len(e.More) == 0 && id.Name[0] == ' ' { // see expand.go
		e.Flat = true
		return e.readFrom(t.elem())
	}
	if t.isGrid() || t == Mat4 {
		if len(e.More)+1 != t.rank() {
			hint := "m[row, column]"
			if t.rank() > 2 {
				hint = "c[i, j, k" + strings.Repeat(", …", t.rank()-3) + "]"
			} else if len(e.More) == 0 {
				hint += ", or m.row(i) for a whole row"
			}
			fail(e.Pos, "a %s needs %d indices: %s", t, t.rank(), hint)
		}
		return e.readFrom(t.elem())
	}
	if t.isVec() {
		fail(e.Pos, "the numbers of a %s have names: v.x, v.y and so on", t)
	}
	if len(e.More) > 0 {
		fail(e.Pos, "a %s has only one index", t)
	}
	if t == String {
		return String
	}
	if !t.isArray() {
		fail(e.Pos, "cannot index a %s", t)
	}
	return e.readFrom(t.elem())
}

// isPlace reports whether x only looks at something, such as all[i].sky.
func isPlace(x Expr) bool {
	switch x := x.(type) {
	case *Ident, *NumLit:
		return true
	case *Member:
		return x.Flow == nil && isPlace(x.X)
	case *Index:
		return x.swap() == nil && x.Make == "" && x.More == nil && isPlace(x.X) && isPlace(x.I)
	}
	return false
}

// gridLit checks [[1, 2], [3, 4]] where a grid is wanted, and makes it one list.
func (c *checker) gridLit(e *ArrayLit, t Type) Type {
	e.Dims = make([]int, t.rank())
	var flat []Expr
	var visit func(l *ArrayLit, depth int)
	visit = func(l *ArrayLit, depth int) {
		if depth > 0 && len(flat) == 0 && e.Dims[depth] == 0 || depth == 0 {
			e.Dims[depth] = len(l.Elems)
		} else if e.Dims[depth] != len(l.Elems) {
			fail(l.Pos, "this row has %d values, not %d like the first", len(l.Elems), e.Dims[depth])
		}
		for _, x := range l.Elems {
			if depth == t.rank()-1 {
				c.need(x, t.elem())
				flat = append(flat, x)
				continue
			}
			inner, ok := x.(*ArrayLit)
			if !ok {
				fail(x.position(), "a %s is written as rows of numbers: [[1, 2], [3, 4]]", t)
			}
			visit(inner, depth+1)
		}
	}
	visit(e, 0)
	e.Elems = flat
	return t
}

// gridCall checks a call to one of the functions for vectors and matrices. It
// returns "" if there is none with that name.
func (c *checker) gridCall(e *Call, name string) (t Type) {
	if t := c.laneCall(e, name); t != "" {
		return t
	}
	count := func(low, high int) {
		if len(e.Args) < low || len(e.Args) > high {
			want := strconv.Itoa(low)
			if low == 1 && high == 1 {
				want = "exactly one argument"
			} else if low == high {
				want += " arguments"
			} else {
				want += " to " + strconv.Itoa(high) + " arguments"
			}
			fail(e.Pos, "%s() takes %s, got %d", name, want, len(e.Args))
		}
	}
	one := func() Type {
		count(1, 1)
		return c.expr(e.Args[0], "")
	}
	number := func(from int) {
		for _, x := range e.Args[from:] {
			c.need(x, Number)
		}
	}
	floatsAt := func(i int) Type {
		c.expr(e.Args[i], literal(e.Args[i]))
		t := c.widen(&e.Args[i])
		if !t.isFloats() {
			hint := ""
			if t == Number && (mathNative[name] != "" || mathHost[name] != 0) {
				hint = "; for a number, use Math." + name
			} else if t.isNumbers() {
				hint = "; use floats(...) first"
			} else if t.isVec() {
				hint = "; for small vectors, there are abs, sqrt, floor, round, min, max and clamp"
			}
			fail(e.Args[i].position(), "%s() works with vectors and matrices, not %s%s", name, t, hint)
		}
		return t
	}
	floats := func() Type {
		count(1, 1)
		return floatsAt(0)
	}
	defer func() {
		if t != "" && e.Builtin == "" {
			e.Builtin = "grid." + name
		}
	}()
	switch name {
	case "exp", "log", "sqrt", "tanh", "sigmoid", "relu", "abs", "softmax", "logSoftmax", "sin", "cos", "erf",
		"gelu", "silu", "softplus", "elu", "floor", "round":
		return floats()
	case "leakyRelu":
		count(1, 2)
		number(1)
		return floatsAt(0)
	case "clamp", "dropout":
		count(3, 3)
		number(1)
		if name == "clamp" && literal(e.Args[0]) == "" && c.expr(e.Args[0], "") == Number {
			call := c.ask("$clamp", e.Pos, e.Args...)
			e.Builtin, e.Flow = "$clamp", &Flow{Out: call}
			return Number
		}
		return floatsAt(0)
	case "cumsum":
		count(1, 2)
		number(1)
		return floatsAt(0)
	case "sum", "mean", "max", "min":
		count(1, 2)
		t := floatsAt(0)
		if len(e.Args) == 1 {
			return Number
		}
		if t.rank() == 1 {
			fail(e.Pos, "a vector has only one direction: use %s(v)", name)
		}
		number(1)
		return gridOf(Float, t.rank()-1)
	case "equal", "join":
		count(2, 3)
		a := floatsAt(0)
		if name == "equal" {
			count(2, 2)
			if c.expr(e.Args[1], literal(e.Args[1])) == Number {
				return a
			}
			return gridOf(Float, max(a.rank(), floatsAt(1).rank()))
		}
		b := floatsAt(1)
		if a != b {
			fail(e.Pos, "join() needs two of the same type, got %s and %s", a, b)
		}
		number(2)
		return a
	case "where":
		count(3, 3)
		rank := floatsAt(0).rank()
		for i := 1; i < 3; i++ {
			if c.expr(e.Args[i], literal(e.Args[i])) != Number {
				rank = max(rank, floatsAt(i).rank())
			}
		}
		return gridOf(Float, rank)
	case "take":
		count(2, 2)
		c.need(e.Args[1], "number[]")
		if literal(e.Args[0]) == "" && c.expr(e.Args[0], "") == packed {
			call := c.ask("$takePacked", e.Pos, e.Args...)
			e.Builtin, e.Flow = "$takePacked", &Flow{Out: call}
			return call.T
		}
		return floatsAt(0)
	case "permute":
		count(1, 1+maxRank)
		t := floatsAt(0)
		if len(e.Args) != 1+t.rank() {
			fail(e.Pos, "permute() needs all %d directions of %s, in the new order", t.rank(), t)
		}
		number(1)
		return t
	case "uniform", "normal":
		count(2, 1+maxRank)
		number(0)
		return gridOf(Float, len(e.Args)-1)
	case "crossEntropy":
		count(2, 2)
		if t := floatsAt(0); t.rank() != 2 {
			fail(e.Pos, "crossEntropy() needs a matrix with a row of scores for each example, not %s", t)
		}
		c.need(e.Args[1], "number[]")
		return Number
	case "argmax":
		switch t := floats(); t.rank() {
		case 1:
			return Number
		case 2:
			return "number[]"
		}
		fail(e.Pos, "argmax() works with a vector, or every row of a matrix")
	case "transpose":
		if one() == Mat4 {
			return Mat4
		}
		t := floats()
		if !t.isGrid() {
			fail(e.Pos, "transpose() needs a matrix, not %s", t)
		}
		return t
	case "floats", "halves", "ints", "bytes", "tinies", "numbers":
		count(1, 1)
		to := map[string]Type{"floats": Float, "halves": Half, "ints": Int, "bytes": Byte, "tinies": Tiny, "numbers": Number}[name]
		hint := literal(e.Args[0])
		if hint != "" && to != Number {
			hint = gridOf(to, hint.rank())
		}
		t := c.expr(e.Args[0], hint)

		if !t.isNumbers() {
			fail(e.Args[0].position(), "%s() needs an array of numbers or a matrix, not %s", name, t)
		}
		if to == Number && t.isGrid() {
			fail(e.Pos, "number[] has only one direction; use float, half, int, byte or tiny")
		}
		return to + t[strings.LastIndexByte(string(t), '['):]
	case "matrix":
		if t := one(); t.isArray() && t.elem().isVec() {
			return "float[,]"
		} else if !t.isArray() || !t.elem().isArray() || t.elem().elem().num() != Number {
			fail(e.Pos, "matrix() needs an array of rows, not %s; make an empty one with matrix[rows, columns]", t)
		}
		return "float[,]"
	case "toHex":
		c.args(e, "byte[]")
		return String
	case "fromHex":
		c.args(e, String)
		c.formats["HEX"] = true
		c.mayFalter(e.Pos, String, "fromHex()")
		return "byte[]"
	}
	return ""
}

// gridMethod checks a method of an array of numbers or a grid.
func (c *checker) gridMethod(e *Call, t Type, name string) Type {
	e.Builtin = "grid." + name
	tail := t[strings.LastIndexByte(string(t), '['):]
	switch {
	case name == "fill":
		c.args(e, t.elem().num())
		return Void
	case name == "copy":
		c.args(e)
		return t.elem() + tail
	case name == "slice":
		c.args(e, Number, Number)
		return t
	case t.elem() == Number:
	case name == "row" && t.isGrid():
		c.args(e, Number)
		return gridOf(t.elem(), t.rank()-1)
	case name == "reshape":
		if len(e.Args) < 1 || len(e.Args) > maxRank {
			fail(e.Pos, "reshape() takes 1 to %d sizes, got %d", maxRank, len(e.Args))
		}
		c.args(e, slices.Repeat([]Type{Number}, len(e.Args))...)
		return gridOf(t.elem(), len(e.Args))
	}
	fail(e.Pos, "%s has no method '%s'", t, name)
	return ""
}

// ---- Code generation ----

// arr calls a function for arrays of type t, such as "elem".
func (g *generator) arr(name string, t Type) {
	shift := t.elem().shift()
	if shift != 3 || g.regions && (name == "slot" || name == "elem_w") {
		g.callKernel("%s:%d", name, shift)
	} else {
		g.call(name)
	}
}

// loadElem reads an element of an array or grid of type t; its address is on the stack.
func (g *generator) loadElem(t Type) {
	switch t.elem() {
	case Float:
		g.op("f32.load")
		g.op("f64.promote_f32")
	case Int:
		g.op("i32.load")
		g.op("f64.convert_i32_s")
	case Byte:
		g.op("i32.load8_u")
		g.op("f64.convert_i32_u")
	case Tiny:
		g.op("i32.load8_s")
		g.op("f64.convert_i32_s")
	case Half:
		g.op("i32.load16_u")
		g.callKernel("half_num")
	default:
		g.load(t.elem(), 0)
	}
}

func (g *generator) storeElem(t Type, offset int) {
	switch t.elem() {
	case Float:
		g.demote()
		g.op("f32.store", offset)
	case Int:
		g.toInt(false)
		g.op("i32.store", offset)
	case Byte, Tiny:
		g.toInt(false)
		g.op("i32.store8", offset)
	case Half:
		g.callKernel("num_half")
		g.op("i32.store16", offset)
	default:
		g.store(t.elem(), offset)
	}
}

// narrow rounds the number on the stack to what a t can hold.
func (g *generator) narrow(t Type) {
	switch t {
	case Float:
		g.demote()
		g.op("f64.promote_f32")
	case Int:
		g.toInt(false)
		g.op("f64.convert_i32_s")
	case Byte:
		g.toInt(false)
		g.op("i32.const", 255)
		g.op("i32.and")
		g.op("f64.convert_i32_u")
	case Tiny:
		g.toInt(false)
		g.op("i32.extend8_s")
		g.op("f64.convert_i32_s")
	case Half:
		g.callKernel("num_half")
		g.callKernel("half_num")
	}
	if g.taping && t.isWhole() {
		g.noCell() // steps have no slope
	}
}

// isFresh reports whether nothing else refers to the value of e, so that it can
// hold the next result.
func isFresh(e Expr) bool {
	switch e := e.(type) {
	case *Binary, *Unary, *ArrayLit:
		return e.typ().isFloats() && sigilOf(e) == nil
	case *Index:
		return e.Make != ""
	case *Call:
		return e.typ().isFloats() && strings.HasPrefix(e.Builtin, "grid.")
	}
	return false
}

// gridOp emits an operator on vectors and matrices whose operands are on the
// stack. For reuse, see "bin" in tensors.go.
func (g *generator) gridOp(op string, l, r Type, reuse int) {
	a, b := 0, 0
	if l != Number {
		a = l.rank()
	}
	if r != Number {
		b = r.rank()
	}
	switch {
	case op == "@" && a == 1 && b == 1:
		g.callKernel("dot")
	case op == "@" && b == 1:
		g.callKernel("matvec")
	case op == "@" && a == 1:
		g.callKernel("vecmat")
	case op == "@":
		g.callLoose(reuse, "matmul:%d:%d", a, b)
	case op == "**":
		g.op("i32.const", reuse&1)
		g.callKernel("pow:%d", a)
	default:
		g.op("i32.const", reuse)
		g.callKernel("bin:%s:%d:%d", gridOps[op], a, b)
	}
}

func (g *generator) gridBinary(e *Binary) {
	g.expr(e.L)
	if g.taping && e.L.typ() == Number { // the right side would replace its cell
		cell := g.temp(Boolean)
		g.loadCell(cell)
		g.expr(e.R)
		g.setCell(cell)
		g.release(Boolean, cell)
	} else {
		g.expr(e.R)
	}
	reuse := 0
	if isFresh(e.L) {
		reuse = 1
	}
	if isFresh(e.R) {
		reuse |= 2
	}
	g.gridOp(e.Op, e.L.typ(), e.R.typ(), reuse)
}

// setting is for a number that gradients do not go back to.
func (g *generator) setting(e Expr) {
	g.expr(e)
	if g.taping {
		g.callKernel("ad_still")
	}
}

func (g *generator) sizes(list ...Expr) {
	for _, x := range list {
		g.expr(x)
		g.callKernel("dim")
	}
}

func (g *generator) makeGrid(e *Index) {
	g.sizes(append([]Expr{e.I}, e.More...)...)
	if rank := e.Make.rank(); rank == 1 {
		g.callKernel("vector:%d", e.Make.elem().shift())
	} else {
		g.callKernel("grid:%d:%d", e.Make.elem().shift(), rank)
	}
}

// indices pushes the indices of an element, and address turns the array or grid
// and those into an address.
func (g *generator) indices(e *Index) {
	if _, _, ok := g.counterOf(e); ok {
		return
	}
	whole := g.hasWhole(e)
	for _, x := range append([]Expr{e.I}, e.More...) {
		if whole {
			g.whole(x)
		} else {
			g.expr(x)
		}
	}
}

func (g *generator) address(ix *Index, writes bool) {
	if local, add, ok := g.counterOf(ix); ok {
		g.counted(ix, writes, local, add)
		return
	}
	if g.hasWhole(ix) {
		g.wholeAddress(ix, writes)
		return
	}
	t := ix.X.typ()
	if t == Mat4 {
		t = "float[,]"
	}
	if ix.Flat && !g.taping { // the loop around it makes sure that the index is right
		at := g.temp(Boolean)
		g.op("i32.trunc_sat_f64_u")
		g.op("i32.const", t.elem().shift())
		g.op("i32.shl")
		g.op("local.set", at)
		g.op("i32.load", 8)
		g.op("local.get", at)
		g.op("i32.add")
		g.release(Boolean, at)
		return
	}
	if ix.Flat { // its length and data are where an array has them
		t = t.elem() + "[]"
	}
	if t.isGrid() && writes {
		g.callKernel("at_w:%d:%d", t.elem().shift(), t.rank())
	} else if t.isGrid() {
		g.callKernel("at:%d:%d", t.elem().shift(), t.rank())
	} else if writes {
		g.arr("elem_w", t)
	} else {
		g.arr("elem", t)
	}
}

func (g *generator) gridCall(e *Call) {
	name := strings.TrimPrefix(e.Builtin, "grid.")
	if m, ok := e.Callee.(*Member); ok {
		t := m.X.typ()
		shift, rank := t.elem().shift(), t.rank()
		g.expr(m.X)
		loose := b2i(isFresh(m.X))
		floats := "" // those can stay on the graphics card
		if g.cards != nil && t.isFloats() {
			floats = "f"
		}
		switch name {
		case "copy":
			g.callLoose(loose, "copy%s:%d:%d", floats, shift, rank)
		case "reshape":
			g.sizes(e.Args...)
			g.callLoose(loose, "reshape%s:%d:%d:%d", floats, shift, rank, len(e.Args))
		case "fill":
			if e.Args[0].typ() == Number && t.elem() != Float {
				g.setting(e.Args[0]) // no gradient goes through these
			} else {
				g.expr(e.Args[0])
			}
			if t.elem().isVec() {
				g.callKernel("fill:v%d", shift)
			} else {
				g.callKernel("fill:%s", t.elem().code())
			}
			g.notify(arraySource(t))
		case "row":
			g.expr(e.Args[0])
			if t == Mat4 {
				g.callKernel("row4")
			} else {
				g.callLoose(loose, "row%s:%d:%d", floats, shift, rank)
			}
		case "slice":
			g.expr(e.Args[0])
			g.expr(e.Args[1])
			g.callLoose(loose, "slice%s:%d:%d", floats, shift, rank)
		}
		return
	}
	x := e.Args[0]
	t := x.typ()
	loose := b2i(isFresh(x))
	g.expr(x)
	switch name {
	case "sum", "mean", "max", "min":
		if len(e.Args) == 1 {
			g.callLoose(loose, "%s:%d", name, t.rank())
			return
		}
		g.expr(e.Args[1])
		g.callLoose(loose, "reduce:%s:%d", name, t.rank())
	case "transpose":
		g.callLoose(loose, "transpose:%d", t.rank())
	case "cumsum":
		if len(e.Args) > 1 {
			g.expr(e.Args[1])
		} else {
			g.f64(-1)
		}
		g.f64(0)
		g.callLoose(loose, "cumsum:%d", t.rank())
	case "patches", "packed", "unpacked":
		for _, a := range e.Args[1:] {
			g.expr(a)
		}
		g.callLoose(loose, "%s", name)
	case "equal", "join", "take", "permute", "crossEntropy":
		for _, a := range e.Args[1:] {
			g.expr(a)
		}
		switch name {
		case "equal":
			g.op("i32.const", 0)
			if u := e.Args[1].typ(); u == Number {
				g.callKernel("bin:eq:%d:0", t.rank())
			} else {
				g.callKernel("bin:eq:%d:%d", t.rank(), u.rank())
			}
		case "join":
			if len(e.Args) == 2 {
				g.f64(0)
			}
			g.callLoose(loose|b2i(isFresh(e.Args[1]))<<1, "join:%d", t.rank())
		case "crossEntropy":
			g.callLoose(loose, "cross_entropy")
		default:
			g.callLoose(loose, "%s:%d", name, t.rank())
		}
	case "where":
		ranks := []int{t.rank(), 1, 1}
		for i, a := range e.Args[1:] {
			g.expr(a)
			if a.typ() == Number {
				g.callKernel("one")
				loose |= 2 << i
			} else {
				ranks[i+1] = a.typ().rank()
				loose |= b2i(isFresh(a)) << (i + 1)
			}
		}
		g.callLoose(loose, "where:%d:%d:%d", ranks[0], ranks[1], ranks[2])
	case "uniform", "normal":
		seed := g.temp(Number)
		g.op("local.set", seed)
		g.sizes(e.Args[1:]...)
		if e.T.isGrid() {
			g.callKernel("grid:2:%d", e.T.rank())
		} else {
			g.callKernel("vector:2")
		}
		g.op("local.get", seed)
		g.callKernel("%s", name)
		g.release(Number, seed)
	case "dropout":
		x := g.temp(Boolean)
		g.op("local.tee", x)
		g.op("local.get", x)
		g.setting(e.Args[1])
		g.expr(e.Args[2])
		g.callKernel("drops:%d", t.rank())
		g.op("i32.const", 2)
		g.callKernel("bin:mul:%d:%d", t.rank(), t.rank())
		g.release(Boolean, x)
	case "argmax":
		g.callLoose(loose, "argmax:%d", t.rank())
	case "floats", "halves", "ints", "bytes", "tinies", "numbers":
		if t == e.T {
			g.callKernel("copy:%d:%d", t.elem().shift(), t.rank())
		} else {
			g.callKernel("convert:%s:%s:%d", t.elem().code(), e.T.elem().code(), t.rank())
		}
	case "matrix":
		if t.elem().isVec() {
			g.callKernel("pile:%d", t.elem().lanes())
		} else {
			g.callKernel("gather:%s", t.elem().elem().code())
		}
	case "toHex":
		g.callKernel("to_hex")
	case "fromHex":
		g.typeIndex(e.T)
		g.op("i32.const", 0)
		g.call("parse_hex")
		g.checkFault(&Func{Falters: String})
		g.load(e.T, 0)
	default:
		if name == "leakyRelu" && len(e.Args) == 1 {
			g.f64(0.01)
		}
		for _, a := range e.Args[1:] {
			g.setting(a)
		}
		if isFresh(x) {
			g.op("i32.const", 1)
		} else {
			g.op("i32.const", 0)
		}
		if k := map[string]string{"softmax": "softmax", "logSoftmax": "log_softmax", "leakyRelu": "leaky", "clamp": "clamp"}[name]; k != "" {
			g.callKernel("%s:%d", k, t.rank())
		} else {
			g.callKernel("un:%s:%d", name, t.rank())
		}
	}
}
