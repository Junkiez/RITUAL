package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// Small vectors: float2, float3 and float4. They are values, like numbers: a variable
// has its own, "=" copies it, and it sits right inside an archetype or array. While the
// program works with one, it is a single 128-bit value of WebAssembly. What is in the
// lanes that a float2 or float3 does not have means nothing.
//
// In memory, a float2 takes 8 bytes, and the others 16, also a float3.
//
// A float4x4 is a matrix that always has 4 rows and 4 columns. In memory it looks like
// any float[,], but nothing can change it, so sharing it is the same as copying it.
//
// JavaScript and package host cannot pass 128 bits, so on the way there and back a small
// vector is in memory, and they get its address.

const Mat4 Type = "float4x4"

// lanes returns how many numbers a small vector has, or 0 for other types.
func (t Type) lanes() int {
	switch t {
	case "float2":
		return 2
	case "float3":
		return 3
	case "float4":
		return 4
	}
	return 0
}

func (t Type) isVec() bool   { return t.lanes() > 0 }
func (t Type) isFixed() bool { return t.isVec() || t == Mat4 }

func vecOf(lanes int) Type { return Type("float" + itoa(lanes)) }

// slots is how many times 8 bytes a value takes in an archetype or a frame.
func (t Type) slots() int {
	if t.lanes() > 2 {
		return 2
	}
	return 1
}

// slotOf returns where value i of a list is, in slots.
func slotOf(types []Type, i int) int {
	n := 0
	for _, t := range types[:i] {
		n += t.slots()
	}
	return n
}

// fieldSlot does that for the fields of an archetype.
func fieldSlot(fields []Param, i int) int {
	n := 0
	for _, f := range fields[:i] {
		n += f.Type.slots()
	}
	return n
}

// ---- Checking ----

// lanesOf reads the name of one or more lanes, such as x or zyx. It returns nil if t has none.
func lanesOf(name string, t Type) []int {
	if len(name) > 4 {
		return nil
	}
	for _, names := range []string{"xyzw", "rgba"} {
		var out []int
		for _, r := range name {
			if i := strings.IndexRune(names[:t.lanes()], r); i >= 0 {
				out = append(out, i)
			}
		}
		if len(out) == len(name) {
			return out
		}
	}
	return nil
}

// lane checks v.x and v.zyx.
func (c *checker) lane(e *Member, t Type) Type {
	e.Lanes = lanesOf(e.Name, t)
	switch len(e.Lanes) {
	case 0:
		fail(e.Pos, "%s has no '%s', only %s", t, e.Name, map[Type]string{"float2": "x and y", "float3": "x, y and z", "float4": "x, y, z and w"}[t]+
			", or several of them, such as "+"xyzw"[:t.lanes()])
	case 1:
		c.prog.study.lane(e, Float)
		return e.readFrom(Float)
	}
	c.prog.study.lane(e, vecOf(len(e.Lanes)))
	return vecOf(len(e.Lanes))
}

// pack checks float3(1, 2, 3), float3(0), float4(v, 1) and [1, 2, 3] where a float3 is wanted.
func (c *checker) pack(pos Pos, t Type, parts []Expr, list bool) Type {
	n := 0
	for _, x := range parts {
		u := c.expr(x, "")
		if !u.isVec() || list {
			c.want(x, Number)
			n++
		}
		n += u.lanes()
	}
	if n != t.lanes() && (list || n != 1) {
		fail(pos, "a %s has %d numbers, got %d", t, t.lanes(), n)
	}
	return t
}

// packMatrix checks float4x4(rows), with 4 rows that are float4, or a matrix.
func (c *checker) packMatrix(e *Call) Type {
	switch len(e.Args) {
	case 1:
		if e.Args[0].isDone() || literal(e.Args[0]) == "" {
			c.need(e.Args[0], "float[,]")
			break
		}
		c.need(e.Args[0], Mat4)
	case 4:
		for _, a := range e.Args {
			c.need(a, "float4")
		}
	default:
		fail(e.Pos, "float4x4() takes 4 rows, each a float4, or a matrix")
	}
	return Mat4
}

// smallBinary returns the type of an operator if there is a small vector or a float4x4.
func (c *checker) smallBinary(op string, l, r Type, pos Pos) Type {
	same := l == r || l == Number || r == Number
	switch {
	case op == "@" && l.isVec() && l == r:
		return Number
	case op == "@" && l == Mat4 && (r == Mat4 || r == "float4"):
		return r
	case op == "@" && l == "float4" && r == Mat4:
		return l
	case op == "@" && l == Mat4 && r == "float3":
		fail(pos, "a float4x4 needs a float4: use float4(v, 1) for a place, or float4(v, 0) for a direction")
	case same && (op == "+" || op == "-" || op == "*" || op == "/") && !(l == Mat4 && r == Mat4 && (op == "*" || op == "/")) && !(l == Number && r == Mat4 && op == "/"):
		if l == Number {
			return r
		}
		return l
	}
	hint := ""
	if l == Mat4 && r == Mat4 && op == "*" {
		hint = "; to multiply matrices, use @"
	} else if l.isTensor() || r.isTensor() {
		hint = "; a float4x4 becomes a matrix with copy(), and a matrix a float4x4 with float4x4(m)"
	}
	fail(pos, "operator '%s' cannot be applied to %s and %s%s", op, l, r, hint)
	return ""
}

// laneCall checks the functions that also work lane by lane, such as max(v, 0). It
// returns "" if there is no small vector among the arguments.
func (c *checker) laneCall(e *Call, name string) Type {
	switch name {
	case "abs", "sqrt", "floor", "round", "min", "max", "clamp":
	default:
		return ""
	}
	t := Type("")
	for i, a := range e.Args {
		if i == 0 || i == 1 && (name == "min" || name == "max") { // the others are numbers for a vector
			if literal(a) == "" && c.expr(a, "").isVec() && t == "" {
				t = a.typ()
			}
		}
	}
	if t == "" {
		return ""
	}
	low, high := 1, 1
	switch name {
	case "min", "max":
		high = 2
	case "clamp":
		low, high = 3, 3
	}
	if len(e.Args) < low || len(e.Args) > high {
		fail(e.Pos, "for a small vector, %s() is used like this: %s", name, map[string]string{"min": "min(v), min(v, w) or min(v, 1)", "max": "max(v), max(v, w) or max(v, 0)",
			"clamp": "clamp(v, low, high), with numbers or vectors"}[name]+map[bool]string{true: name + "(v)"}[high == 1])
	}
	for _, a := range e.Args {
		if c.expr(a, t) != Number {
			c.want(a, t)
		}
	}
	e.Builtin = "lane." + name
	if high == 2 && len(e.Args) == 1 {
		return Number
	}
	return t
}

// ---- Code generation ----

// fieldAt returns the offset of a field in bytes.
func (g *generator) fieldAt(t Type, field int) int {
	t = t.base()
	for _, s := range g.prog.Spirits {
		if Type(s.Name) == t {
			t = s.Of[0].Type // the others have it at the same place
			break
		}
	}
	return 8 * fieldSlot(g.fields[t], field)
}

func (g *generator) placeOf(m *Member) int { return g.fieldAt(m.X.typ(), m.Field) }

// toLanes makes a small vector of the number on the stack.
func (g *generator) toLanes() {
	g.demote()
	g.op("f32x4.splat")
}

// getLane reads a number from the vector on the stack.
func (g *generator) getLane(i int) {
	g.op("f32x4.extract_lane", i)
	g.op("f64.promote_f32")
}

// shuffle takes lanes from the two vectors on the stack: 0 to 3 from the first, and 4 to
// 7 from the second.
func (g *generator) shuffle(lanes ...int) {
	g.op("i8x16.shuffle")
	for i := range 4 {
		l := 0
		if i < len(lanes) {
			l = lanes[i]
		}
		for b := range 4 {
			g.buf = append(g.buf, byte(4*l+b))
		}
	}
}

// packing makes a small vector of its parts. "each", if not nil, comes after computing one.
func (g *generator) packing(parts []Expr, each func(lanes, at int)) {
	at := 0
	for _, x := range parts {
		g.expr(x)
		n := x.typ().lanes()
		if each != nil {
			each(n, at)
		}
		switch {
		case n == 0 && at == 0:
			g.toLanes()
		case n == 0:
			g.demote()
			g.op("f32x4.replace_lane", at)
		case at > 0:
			lanes := []int{0, 1, 2, 3}
			for i := range n {
				lanes[at+i] = 4 + i
			}
			g.shuffle(lanes...)
		}
		at += max(n, 1)
	}
}

// swizzle reads one or more lanes of the vector on the stack.
func (g *generator) swizzle(lanes []int) {
	if len(lanes) == 1 {
		g.getLane(lanes[0])
		return
	}
	v := g.temp("float4")
	g.op("local.tee", v)
	g.op("local.get", v)
	g.shuffle(lanes...)
	g.release("float4", v)
}

var laneOps = map[string]string{"+": "f32x4.add", "-": "f32x4.sub", "*": "f32x4.mul", "/": "f32x4.div"}

// smallBinary emits an operator on small vectors or a float4x4.
func (g *generator) smallBinary(op string, l, r Type, left, right func()) {
	if g.taping && (l.isVec() || r.isVec()) && (laneOps[op] != "" || op == "@") {
		g.tapeLanes(op, l, r, left, right)
		return
	}
	side := func(t Type, push func()) {
		push()
		if t == Number && l != Mat4 && r != Mat4 {
			g.toLanes()
		}
	}
	if g.taping && l == Number && r == Mat4 { // the right side would replace its cell
		cell := g.temp(Boolean)
		left()
		g.loadCell(cell)
		right()
		g.setCell(cell)
		g.release(Boolean, cell)
	} else {
		side(l, left)
		side(r, right)
	}
	switch {
	case op == "@" && l.isVec() && r.isVec():
		g.op("f32x4.mul")
		v := g.temp(l)
		g.op("local.tee", v)
		g.op("f32x4.extract_lane", 0)
		for i := 1; i < l.lanes(); i++ {
			g.op("local.get", v)
			g.op("f32x4.extract_lane", i)
			g.op("f32.add")
		}
		g.op("f64.promote_f32")
		g.release(l, v)
	case op == "@" && l == Mat4 && r == Mat4:
		g.callKernel("mul4")
	case op == "@" && r.isVec():
		g.callKernel("mat_vec")
	case op == "@" && l.isVec():
		g.callKernel("vec_mat")
	case l == Mat4 || r == Mat4:
		g.gridOp(op, l, r, 0)
	case op == "===" || op == "!==":
		g.op("f32x4.eq")
		g.op("i32x4.bitmask")
		all := 1<<l.lanes() - 1
		g.op("i32.const", all)
		g.op("i32.and")
		g.op("i32.const", all)
		g.op(signOps[op])
	default:
		g.op(laneOps[op])
	}
}

// laneCall emits one of the functions of the checker's laneCall.
func (g *generator) laneCall(e *Call) {
	name := strings.TrimPrefix(e.Builtin, "lane.")
	t := e.Args[0].typ()
	arg := func(i int) func() { return func() { g.expr(e.Args[i]) } }
	switch {
	case name == "clamp":
		low := func() { g.pick("max", e.T, t, e.Args[1].typ(), arg(0), arg(1)) }
		g.pick("min", e.T, e.T, e.Args[2].typ(), low, arg(2))
	case len(e.Args) == 2:
		g.pick(name, e.T, t, e.Args[1].typ(), arg(0), arg(1))
	case name == "min" || name == "max":
		g.expr(e.Args[0])
		if g.taping {
			g.cell()
			g.callKernel("ad_best:%s:%d", name, t.lanes())
			return
		}
		v := g.temp(t)
		g.op("local.tee", v)
		g.getLane(0)
		for i := 1; i < t.lanes(); i++ {
			g.op("local.get", v)
			g.getLane(i)
			g.op("f64." + name)
		}
		g.release(t, v)
	default:
		g.expr(e.Args[0])
		if g.taping && mathDerivatives[name].x != "" {
			g.callKernel("ad_each:%s:%d", name, t.lanes())
			return
		}
		if name == "round" {
			g.callKernel("round_lanes")
		} else {
			g.op("f32x4." + name)
		}
		if g.taping {
			g.noCell()
		}
	}
}

// pick takes the smaller or larger number of each lane. One of the sides may be a number.
func (g *generator) pick(name string, t, l, r Type, left, right func()) {
	side := func(u Type, push func()) {
		push()
		if u == Number {
			g.toLanes()
			if g.taping {
				g.callKernel("ad_splat")
			}
		}
	}
	if !g.taping {
		side(l, left)
		side(r, right)
		g.op("f32x4." + name)
		return
	}
	x, cx := g.temp(t), g.temp(Boolean)
	side(l, left)
	g.op("local.set", x)
	g.loadCell(cx)
	g.op("local.get", x)
	side(r, right)
	g.op("local.get", cx)
	g.cell()
	g.callKernel("ad_pick:%s:%d", name, t.lanes())
	g.release(t, x)
	g.release(Boolean, cx)
}

// boxed puts the small vector on the stack into memory if t is one, for the host.
func (g *generator) boxed(t Type) {
	if t.isVec() {
		g.callKernel("box")
	}
}

// callUser calls a ritual whose arguments are on the stack.
func (g *generator) callUser(f *Func) {
	g.op("call", g.user[f])
	g.ranFn(f)
	if f.Declared && f.Result.isVec() && !f.Distant {
		g.load(f.Result, 0)
	}
}

// boxType is the type of a value on the way to the host and back.
func boxType(t Type) byte {
	if t.isVec() {
		return valI32
	}
	return valType(t)
}

func (f *Func) needsDoor() bool {
	for _, p := range f.Params {
		if p.Type.isVec() {
			return true
		}
	}
	return f.Result.isVec() && !f.waits
}

// exported returns the function that the host calls for f.
func (g *generator) exported(f *Func) int {
	if !f.needsDoor() {
		return g.user[f]
	}
	for i, d := range g.doors {
		if d == f {
			return g.kernel("door:" + itoa(i))
		}
	}
	g.doors = append(g.doors, f)
	return g.kernel("door:" + itoa(len(g.doors)-1))
}

func (g *generator) door(i int) wasmFunc {
	f := g.doors[i]
	g.code = code{}
	sig := signature{}
	for i, p := range f.Params {
		sig.params += string([]byte{boxType(p.Type)})
		g.op("local.get", i)
		if p.Type.isVec() {
			g.load(p.Type, 0)
		}
	}
	g.op("call", g.user[f])
	switch {
	case f.waits:
		sig.results = valTypes("i")
	case f.Result != Void:
		sig.results = string([]byte{boxType(f.Result)})
		g.boxed(f.Result)
	}
	return wasmFunc{f.Name + " (door)", sig, nil, g.buf}
}

func laneKernels(g *generator, name string) (kernel, bool) {
	lane := func(i int) string { // a vector with lane i of v everywhere
		return fmt.Sprintf("v f32x4.extract_lane %d f32x4.splat", i)
	}
	rows := func(vector func(i int) string) string { // the sum of the rows of b times those
		out := ""
		for i := range 4 {
			out += fmt.Sprintf(" %s b v128.load %d f*", vector(i), 16*i)
			if i > 0 {
				out += " f+"
			}
		}
		return out
	}
	if n, ok := strings.CutPrefix(name, "pile:"); ok { // pile:lanes (array of small vectors) -> a matrix with a row for each
		shift := strconv.Itoa(vecOf(atoi(n)).shift())
		copies := " q p v128.load v128.store"
		switch n {
		case "2":
			copies = " q p f64.load f64.store"
		case "3":
			copies = " q p f64.load f64.store q p f32.load 8 f32.store 8"
		}
		return kernel{"a:i", "i", "c:i i:i p:i q:i", "a .len #" + n + " $grid:2:2 =c a .data =p c .data =q" +
			count("i", "a .len", copies+" p #1 #"+shift+" << + =p q #"+strconv.Itoa(4*atoi(n))+" + =q") + "c"}, true
	}
	switch name {
	case "round_lanes":
		return kernel{"v:v", "v", "t:v one:v", "f32.const 1 f32x4.splat =one v " + functions["round"]}, true
	case "own4": // (address of a float4x4): gives that place one of its own, which can change
		body := "at at i32.load $copy:2:2 i32.store"
		if g.regions {
			body += " at #" + strconv.Itoa(Mat4.moveLayout()) + " $remember"
		}
		return kernel{"at:i", "", "", body}, true
	case "box": // (vector) -> its address
		return kernel{"v:v", "i", "p:i", "#16 $alloc :p v v128.store p"}, true
	case "mul4": // (a, b) -> a @ b
		body := "#4 #4 $grid:2:2 :o .data =c a .data =a b .data =b"
		for r := range 4 {
			body += fmt.Sprintf(" a v128.load %d =v c %s v128.store %d", 16*r, rows(lane), 16*r)
		}
		return kernel{"a:i b:i", "i", "o:i c:i v:v", body + " o"}, true
	case "vec_mat": // (v, b) -> v @ b
		return kernel{"v:v b:i", "v", "", "b .data =b" + rows(lane)}, true
	case "mat_vec": // (b, v) -> b @ v
		body := "b .data =b"
		for i := range 4 {
			body += fmt.Sprintf(" b v128.load %d v f* =r%d", 16*i, i)
		}
		// Turned around, the products of each column can be added.
		return kernel{"b:i v:v", "v", "r0:v r1:v r2:v r3:v s:v t:v", body + `
			r0 r1 f32x4.zip_low =s r2 r3 f32x4.zip_low =t
			s t i64x2.lows s t i64x2.highs f+
			r0 r1 f32x4.zip_high =s r2 r3 f32x4.zip_high =t
			s t i64x2.lows f+ s t i64x2.highs f+`}, true
	case "rows4": // (4 rows) -> float4x4
		return kernel{"a:v b:v c:v d:v", "i", "o:i p:i", "#4 #4 $grid:2:2 :o .data =p p a v128.store p b v128.store 16 p c v128.store 32 p d v128.store 48 o"}, true
	case "check4": // (matrix) -> the same, if it can become a float4x4
		return kernel{"m:i", "i", "", "m .d0 #4 != m .d1 #4 != | if " + g.words("a float4x4 needs a matrix with 4 rows and 4 columns") + " $doom unreachable end m"}, true
	case "row4": // (float4x4, row) -> float4
		return kernel{"m:i i:f", "v", "", "m .data i #4 $bounds #4 << + v128.load"}, true
	case "kids_results:4": // see runtime.go
		return kernel{"f:i", "i", "o:i i:i n:i", "f .len =n n $new_array:4 =o" +
			count("i", "n", "o .data i #4 << + f .data i #3 << + i32.load v128.load 16 v128.store") + "o"}, true
	}
	return kernel{}, false
}
