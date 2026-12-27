package compiler

import (
	"slices"
	"strings"
)

// Learning through chants on the graphics card
//
// A gradient goes through a chant with @gpu on the card as well. The way there is the usual
// shader. For the way back there is a second one: every round does its work again, but notes
// each step that a gradient depends on, and then goes back over its own notes, from the last
// to the first. That is how the program does it, too; see gradients.go. So everything that a
// round can do works here as well, with chants, asks and other rituals.
//
//   - Every float has a cell: the number of the note that made it, or 0 if it does not depend
//     on what is learned. A small vector has one for each lane.
//   - A note has up to two cells and how the result changes with each of them. Others stand
//     for a float from a list, one that goes into a list, and the like.
//   - What rounds find out for the floats of a list or of an input gets added there, by many of
//     them at the same time.
//   - If a list that the rounds read changes, by them or later, the host keeps a copy of how it
//     was before the chant. The way back reads that one, and may change it like the first time.
//
// The notes are in a buffer that the host shares out among as many rounds as have room for
// theirs. If that is not enough, it does fewer rounds at once.

const (
	noteTotal = "0x80000000u" // cell, how the loss changes with it
	noteInput = "0x90000000u" // which float of the inputs
	noteRead  = "0xa0000000u" // | which list, place
	noteSet   = "0xb0000000u" // | which list, place, cell: what was there does not matter anymore
	noteAdd   = "0xc0000000u" // | which list, place, cell, 1 or -1

	// If many rounds add to the same place at once, they wait for each other. So there are more
	// places for the same: for inputs, and for lists that are not large.
	inputCopies = 256
	copiedSize  = 1 << 16 // floats, for all copies of a list

	noWay = "there is no way back" // nobody gets to see this: the processor does the chant then
)

const backLibrary = `var<private> slot: u32;
var<private> lots: u32;
var<private> room: u32;
var<private> used: u32;
var<private> rc: vec4u;
fn note(t: vec4u) -> u32 {
if (used >= room) { atomicStore(&out.bad, 2u); return 0u; }
tape[used * lots + slot] = t;
tape[(room + used / 4u) * lots + slot][used % 4u] = 0u;
used++;
return used;
}
fn grad(i: u32) -> f32 { return bitcast<f32>(tape[(room + (i - 1u) / 4u) * lots + slot][(i - 1u) % 4u]); }
fn give(i: u32, x: f32) { tape[(room + (i - 1u) / 4u) * lots + slot][(i - 1u) % 4u] = bitcast<u32>(grad(i) + x); }
fn one(a: u32, x: f32) -> u32 { if (a == 0u) { return 0u; } return note(vec4u(a, 0u, bitcast<u32>(x), 0u)); }
fn two(a: u32, x: f32, b: u32, y: f32) -> u32 { if ((a | b) == 0u) { return 0u; } return note(vec4u(a, b, bitcast<u32>(x), bitcast<u32>(y))); }
fn both(a: u32, b: u32) -> u32 { return two(a, 1f, b, 1f); }
fn one2(a: vec2u, x: vec2f) -> vec2u { return vec2u(one(a.x, x.x), one(a.y, x.y)); }
fn one3(a: vec3u, x: vec3f) -> vec3u { return vec3u(one2(a.xy, x.xy), one(a.z, x.z)); }
fn one4(a: vec4u, x: vec4f) -> vec4u { return vec4u(one3(a.xyz, x.xyz), one(a.w, x.w)); }
fn two2(a: vec2u, x: vec2f, b: vec2u, y: vec2f) -> vec2u { return vec2u(two(a.x, x.x, b.x, y.x), two(a.y, x.y, b.y, y.y)); }
fn two3(a: vec3u, x: vec3f, b: vec3u, y: vec3f) -> vec3u { return vec3u(two2(a.xy, x.xy, b.xy, y.xy), two(a.z, x.z, b.z, y.z)); }
fn two4(a: vec4u, x: vec4f, b: vec4u, y: vec4f) -> vec4u { return vec4u(two3(a.xyz, x.xyz, b.xyz, y.xyz), two(a.w, x.w, b.w, y.w)); }
fn dots2(a: vec2u, x: vec2f, b: vec2u, y: vec2f) -> u32 { return both(two(a.x, y.x, b.x, x.x), two(a.y, y.y, b.y, x.y)); }
fn dots3(a: vec3u, x: vec3f, b: vec3u, y: vec3f) -> u32 { return both(dots2(a.xy, x.xy, b.xy, y.xy), two(a.z, y.z, b.z, x.z)); }
fn dots4(a: vec4u, x: vec4f, b: vec4u, y: vec4f) -> u32 { return both(dots2(a.xy, x.xy, b.xy, y.xy), dots2(a.zw, x.zw, b.zw, y.zw)); }
fn rows(m: mat4x4f, c: vec4u) -> vec4u {
var r: vec4u;
for (var i = 0; i < 4; i++) { r[i] = both(two(c.x, m[i].x, c.y, m[i].y), two(c.z, m[i].z, c.w, m[i].w)); }
return r;
}
fn lowest(v: vec4f, c: vec4u, n: i32) -> u32 {
var best = 0;
for (var i = 1; i < n; i++) { if (!(v[best] <= v[i])) { best = i; } }
return c[best];
}
fn highest(v: vec4f, c: vec4u, n: i32) -> u32 {
var best = 0;
for (var i = 1; i < n; i++) { if (!(v[best] >= v[i])) { best = i; } }
return c[best];
}
fn cellRow(a: u32, by: u32) -> vec4u { return vec4u(a, a + by, a + 2u * by, a + 3u * by); }
fn turned(m: mat4x4f, a: u32, one: u32, next: u32, v: vec4f, c: vec4u) -> vec4u {
if (a == 0u) { return rows(m, c); }
var r: vec4u;
for (var i = 0; i < 4; i++) { r[i] = dots4(cellRow(a + u32(i) * next, one), m[i], c, v); }
return r;
}
fn spotOf(a: u32, i: i32, j: i32) -> u32 { if (a == 0u) { return 0u; } return a + u32(i * 4 + j); }
fn sixteen(c: array<u32, 16>) -> u32 {
var all = c;
let at = used + 1u;
for (var i = 0; i < 16; i++) { _ = note(vec4u(all[i], 0u, bitcast<u32>(1f), 0u)); }
return at;
}
fn four(a: vec4u, b: vec4u, c: vec4u, d: vec4u) -> u32 {
if (all((a | b | c | d) == vec4u())) { return 0u; }
return sixteen(array<u32, 16>(a.x, a.y, a.z, a.w, b.x, b.y, b.z, b.w, c.x, c.y, c.z, c.w, d.x, d.y, d.z, d.w));
}
fn alike(x: f32) -> mat4x4f { let v = vec4f(x); return mat4x4f(v, v, v, v); }
fn among(a: u32, i: u32) -> u32 { if (a == 0u) { return 0u; } return a + i; }
fn each16(a: u32, by: u32, x: mat4x4f, b: u32, next: u32, y: mat4x4f) -> u32 {
if ((a | b) == 0u) { return 0u; }
let at = used + 1u;
for (var i = 0u; i < 16u; i++) { _ = note(vec4u(among(a, i * by), among(b, i * next), bitcast<u32>(x[i / 4u][i % 4u]), bitcast<u32>(y[i / 4u][i % 4u]))); }
return at;
}
fn product(m: mat4x4f, a: u32, n: mat4x4f, b: u32) -> u32 {
if ((a | b) == 0u) { return 0u; }
var c: array<u32, 16>;
for (var i = 0u; i < 4u; i++) {
for (var j = 0u; j < 4u; j++) {
var t: vec4u;
for (var k = 0u; k < 4u; k++) { t[k] = two(among(a, i * 4u + k), n[k][j], among(b, k * 4u + j), m[i][k]); }
c[i * 4u + j] = both(both(t.x, t.y), both(t.z, t.w));
}
}
return sixteen(c);
}
fn powers(x: f32, y: f32) -> f32 { if (y == 0f) { return 0f; } return y * power(x, y - 1f); }
fn leaf(on: i32, l: u32, i: i32) -> u32 { if (on == 0) { return 0u; } return note(vec4u(` + noteRead + ` | l, u32(i), 0u, 0u)); }
fn leaves(on: i32, l: u32, i: i32) -> u32 {
if (on == 0) { return 0u; }
let at = used + 1u;
for (var k = 0; k < 16; k++) { _ = note(vec4u(` + noteRead + ` | l, u32(i + k), 0u, 0u)); }
return at;
}
fn total(c: u32, x: f32) { if (c != 0u) { _ = note(vec4u(` + noteTotal + `, c, bitcast<u32>(x), 0u)); } }
fn enter(on: i32, l: u32, i: i32, c: u32) { if (on != 0) { _ = note(vec4u(` + noteSet + ` | l, u32(i), c, 0u)); } }
fn more(on: i32, l: u32, i: i32, c: u32, x: f32) { if (on != 0 && c != 0u) { _ = note(vec4u(` + noteAdd + ` | l, u32(i), c, bitcast<u32>(x))); } }
fn sweep() {
for (var i = used; i > 0u; i--) {
let t = tape[(i - 1u) * lots + slot];
let l = t.x & 0xffffffu;
switch (t.x >> 28u) {
case 8u: { give(t.y, bitcast<f32>(t.z)); }
case 9u: { inputs(t.y, grad(i)); }
case 10u: { addTo(l, i32(t.y), grad(i)); }
case 11u: { let g = takeFrom(l, i32(t.y), true); if (t.z != 0u) { give(t.z, g); } }
case 12u: { give(t.z, takeFrom(l, i32(t.y), false) * bitcast<f32>(t.w)); }
default: {
let g = grad(i);
if (t.x != 0u) { give(t.x, g * bitcast<f32>(t.z)); }
if (t.y != 0u) { give(t.y, g * bitcast<f32>(t.w)); }
}
}
}
}
`

type (
	// backward is what the second shader of a chant has besides the usual.
	backward struct {
		seeds  []*seed
		grads  []*grad
		inputs *listing // where rounds add for the inputs, or nil
		floats int      // how many of those there are
	}
	// seed tells the shader how the loss changes with a total.
	seed struct {
		key         string
		word, lanes int
	}
	// grad is the gradient of a list.
	grad struct {
		of     *listing
		to     *listing
		on     int         // the word that says how many copies there are; with 0, there is no gradient
		fields []fieldCell // of archetypes
		lanes  int         // of all these
	}
	// fieldCell is where a gradient has a field.
	fieldCell struct {
		index, at, lanes int // the index is -1 for the elements of a list of float4x4
		enters           bool
		kept             bool // it gets other values elsewhere, so the program has to note its cells
	}
)

// shadeBack writes the shader for the way back, or gives nil if the program has to do that.
func (r *rounds) shadeBack(loop Stmt, before []Stmt) *script {
	broken, shared, alone := map[string]bool{}, map[string]bool{}, len(r.nests) == 0
	for {
		s := r.shading(broken, shared, alone)
		s.back = &backward{}
		s.chant(loop, before)
		for _, l := range s.out.lists {
			s.lasting(l)
		}
		if s.why != "" {
			return nil
		}

		if !s.again {
			s.finishBack()
			return s.out
		}
	}
}

// lasting makes sure that the way back sees a list as it was on the way there. The program sees
// to that for vectors, matrices and lists of small vectors that a chant only reads. For others,
// the host keeps a copy, if anything changes them.
func (s *shading) lasting(l *listing) {
	made := s.c.archetypes[string(l.elem)]
	changes := s.c.learned.changes[arraySource(l.x.typ())]
	inside := func(t Type) bool { return t == Mat4 && s.c.learned.changes[arraySource(Mat4)] }
	old := made == nil && l.plain && l.write || changes && made == nil && l.elem != Float && !l.elem.isVec() && !l.write || inside(l.elem)
	l.moves = changes && (made != nil || l.elem == Mat4)
	for _, f := range l.fields {
		changes := s.c.learned.changes[fieldSource(l.elem, made.Fields[f.index].Name)]
		old = old || f.reads && (f.write || changes || inside(made.Fields[f.index].Type))
		for _, g := range s.back.grads {
			for i := range g.fields {
				if g.of == l && g.fields[i].index == f.index {
					g.fields[i].kept = changes
				}
			}
		}
	}
	if old && !s.isOld(l) {
		s.broken["old "+l.key], s.again = true, true
	}
	if s.isOld(l) {
		l.old = s.out.words
		s.out.words++
		return
	}
	for _, f := range l.fields {
		f.write = false
	}
	l.write = false // that was on the way there
}

// isOld reports whether the host keeps a copy of a list for the way back.
func (s *shading) isOld(l *listing) bool { return s.broken["old "+l.key] }

// learned is what the checker finds out about the rituals behind gradients.
type learned struct {
	chants  map[Stmt]bool
	changes map[source]bool // in them
}

func (l *learned) note(p *Program, n any) {
	target := func(e Expr) {
		if m, ok := e.(*Member); ok && m.Lanes != nil {
			e = m.X
		}
		switch e := e.(type) {
		case *Member:
			if e.Field >= 0 {
				for _, s := range fieldSources(p, e.X.typ(), e.Name) {
					l.changes[s] = true
				}
			}
		case *Index:
			l.changes[arraySource(e.X.typ())] = true
		}
	}
	switch n := n.(type) {
	case *For:
		l.chants[n] = n.gpu != nil
	case *ForOf:
		l.chants[n] = n.gpu != nil
	case *Assign:
		target(n.Target)
	case *Update:
		target(n.Target)
	case *Call:
		if m, ok := n.Callee.(*Member); ok && changesList(n.Builtin) {
			l.changes[arraySource(m.X.typ())] = true
		}
	}
}

// ---- Cells ----

func isFloaty(kind string) bool { return kind == "f32" || kind == "mat4x4f" || isVector(kind) }

// cellLanes is how many cells a value has. Those of a float4x4 come one after the other, so the
// first one is enough.
func cellLanes(kind string) int {
	if kind == "mat4x4f" {
		return 1
	}
	_, n := laneKind(kind)
	return n
}

// matrixCell is for an operator whose result is a float4x4.
func (s *shading) matrixCell(op string, l, r, out term) string {
	name := s.name("c")
	side := func(p term) string { // its cells, and how far it is to the next one
		if p.kind == "mat4x4f" {
			return p.cellAs(p.kind) + ", 1u"
		}
		return p.cellAs("f32") + ", 0u"
	}
	alike := func(code string) string { return "alike(" + code + ")" }
	x, y := alike("1f"), alike("1f")
	switch op {
	case "@":
		s.emit("let " + name + " = product(" + l.code + ", " + l.cellAs(l.kind) + ", " + r.code + ", " + r.cellAs(r.kind) + ");")
		return name
	case "-":
		y = alike("-1f")
	case "*":
		if r.kind == "mat4x4f" {
			l, r = r, l
		}
		x, y = alike(r.as("f32")), l.code
	case "/":
		x, y = alike("1f / "+r.as("f32")), out.code+" * (-1f / "+r.as("f32")+")"
	}
	s.emit("let " + name + " = each16(" + side(l) + ", " + x + ", " + side(r) + ", " + y + ");")
	return name
}

func cellKind(kind string) string {
	if isVector(kind) {
		return kind[:4] + "u"
	}
	return "u32"
}

// cellAs returns the code for the cells of a value of another kind.
func (p term) cellAs(kind string) string {
	switch {
	case p.cell == "" && isVector(kind):
		return cellKind(kind) + "()"
	case p.cell == "":
		return "0u"
	case isVector(kind) && !isVector(p.kind):
		return cellKind(kind) + "(" + p.cell + ")"
	}
	return p.cell
}

// link notes a step, and returns the cells of its result. Without b, there is one operand.
func (s *shading) link(kind string, a term, x string, b term, y string) string {
	if a.cell == "" {
		a, x, b, y = b, y, a, x
	}
	n := ""
	if isVector(kind) {
		n = kind[3:4]
	}
	as := func(d string) string {
		if n != "" && strings.HasSuffix(d, "1f") && len(d) < 4 {
			return kind + "(" + d + ")"
		}
		return d
	}
	name := s.name("c")
	if b.cell == "" {
		s.emit("let " + name + " = one" + n + "(" + a.cellAs(kind) + ", " + as(x) + ");")
	} else {
		s.emit("let " + name + " = two" + n + "(" + a.cellAs(kind) + ", " + as(x) + ", " + b.cellAs(kind) + ", " + as(y) + ");")
	}
	return name
}

// arith is an operator on two values, and what it means for the way back.
func (s *shading) arith(op string, l, r term, wraps bool) term {
	if l.cell == "" && r.cell == "" {
		return arith(op, l, r, wraps)
	}
	l, r = s.keep(l), s.keep(r)
	out := arith(op, l, r, wraps)
	if !isFloaty(out.kind) {
		return out
	}
	out = s.keep(out)
	if out.kind == "mat4x4f" {
		out.cell = s.matrixCell(op, l, r, out)
		return out
	}
	if op == "@" {
		out.cell = s.name("c")
		switch {
		case l.kind == "mat4x4f" && l.cell != "":
			s.emit("let " + out.cell + " = turned(" + l.code + ", " + l.cell + ", 1u, 4u, " + r.code + ", " + r.cellAs(r.kind) + ");")
		case r.kind == "mat4x4f" && r.cell != "":
			s.emit("let " + out.cell + " = turned(transpose(" + r.code + "), " + r.cell + ", 4u, 1u, " + l.code + ", " + l.cellAs(l.kind) + ");")
		case l.kind == "mat4x4f":
			s.emit("let " + out.cell + " = rows(" + l.code + ", " + r.cell + ");")
		case r.kind == "mat4x4f":
			s.emit("let " + out.cell + " = rows(transpose(" + r.code + "), " + l.cell + ");")
		default:
			s.emit("let " + out.cell + " = dots" + l.kind[3:4] + "(" + l.cellAs(l.kind) + ", " + l.code + ", " + r.cellAs(r.kind) + ", " + r.code + ");")
		}
		return out
	}
	x, y := l.as(out.kind), r.as(out.kind)
	switch op {
	case "+":
		if r.cell == "" || l.cell == "" {
			out.cell = l.cellAs(out.kind)
			if l.cell == "" {
				out.cell = r.cellAs(out.kind)
			}
			return out
		}
		out.cell = s.link(out.kind, l, "1f", r, "1f")
	case "-":
		if r.cell == "" {
			out.cell = l.cellAs(out.kind)
			return out
		}
		out.cell = s.link(out.kind, l, "1f", r, "-1f")
	case "*":
		out.cell = s.link(out.kind, l, y, r, x)
	case "/":
		out.cell = s.link(out.kind, l, "(1f / "+y+")", r, "(-"+out.code+" / "+y+")")
	case "%":
		out.cell = s.link(out.kind, l, "1f", r, "(-trunc("+x+" / "+y+"))")
	case "**":
		out.cell = s.link(out.kind, l, "powers("+x+", "+y+")", r, "("+out.code+" * log("+x+"))")
	}
	return out
}

// derivative says how a function changes with its argument x, if the result is r.
func derivative(name, kind, x, r string) string {
	switch name {
	case "abs":
		return "select(" + kind + "(-1f), " + kind + "(1f), " + x + " >= " + kind + "(0f))"
	case "sqrt":
		return "(0.5f / " + r + ")"
	case "cbrt":
		return "(1f / (3f * " + r + " * " + r + "))"
	case "exp":
		return r
	case "log":
		return "(1f / " + x + ")"
	case "log2":
		return "(1.4426950408889634f / " + x + ")"
	case "log10":
		return "(0.4342944819032518f / " + x + ")"
	case "sin":
		return "cos(" + x + ")"
	case "cos":
		return "(-sin(" + x + "))"
	case "tan":
		return "(1f + " + r + " * " + r + ")"
	case "atan":
		return "(1f / (1f + " + x + " * " + x + "))"
	}
	return ""
}

// through is for a function of one or two values, whose code get makes.
func (s *shading) through(name string, args []term, get func(args []term) term) term {
	if !slices.ContainsFunc(args, func(p term) bool { return p.cell != "" }) {
		return get(args)
	}
	args = slices.Clone(args)
	for i := range args {
		args[i] = s.keep(args[i])
	}
	if name == "min" || name == "max" {
		if len(args) > 2 {
			first := s.through(name, args[:len(args)-1], get)
			return s.through(name, []term{first, args[len(args)-1]}, get)
		}
		out := get(args)
		if len(args) == 2 {
			first := " <= "
			if name == "max" {
				first = " >= "
			}
			out.cell = s.name("c")
			s.emit("let " + out.cell + " = select(" + args[1].cellAs(out.kind) + ", " + args[0].cellAs(out.kind) + ", " + args[0].as(out.kind) + first + args[1].as(out.kind) + ");")
		} else if isVector(args[0].kind) { // the lowest lane of one
			_, n := laneKind(args[0].kind)
			fill, cells := strings.Repeat(", 0f", 4-n), strings.Repeat(", 0u", 4-n)
			out.cell = s.name("c")
			s.emit("let " + out.cell + " = " + map[string]string{"min": "lowest", "max": "highest"}[name] + "(vec4f(" + args[0].code + fill + "), vec4u(" + args[0].cell + cells + "), " + itoa(n) + ");")
		} else {
			out.cell = args[0].cell
		}
		return out
	}
	out := get(args)
	if !isFloaty(out.kind) {
		return out
	}
	x := args[0].as(out.kind)
	switch name {
	case "pow", "hypot":
		out = s.keep(out)
		y := args[1].as(out.kind)
		if name == "pow" {
			out.cell = s.link(out.kind, args[0], "powers("+x+", "+y+")", args[1], "("+out.code+" * log("+x+"))")
		} else {
			out.cell = s.link(out.kind, args[0], "("+x+" / "+out.code+")", args[1], "("+y+" / "+out.code+")")
		}
	default:
		if derivative(name, out.kind, x, "r") != "" {
			out = s.keep(out)
			out.cell = s.link(out.kind, args[0], derivative(name, out.kind, x, out.code), term{}, "")
		}
	}
	return out
}

// cellsOf is what a ritual leaves in rc for its result.
func (s *shading) cellsOf(p term, kind string) {
	if s.back == nil || !isFloaty(kind) {
		return
	}
	s.emit("rc = vec4u(" + p.cellAs(kind) + strings.Repeat(", 0u", 4-cellLanes(kind)) + ");")
}

func (s *shading) cellOfResult(kind string) string {
	if s.back == nil || !isFloaty(kind) {
		return ""
	}
	name := s.name("c")
	s.emit("let " + name + " = rc." + "xyzw"[:cellLanes(kind)] + ";")
	return name
}

// ---- From and to the outside ----

// cellOfInput gives an input a cell, if the program says that it has one.
func (s *shading) cellOfInput(in *input) string {
	if s.back == nil {
		return ""
	}

	if !isFloaty(in.kind) || in.kind != "mat4x4f" && !in.x.typ().celled() {
		return ""
	}
	if in.on == 0 {
		in.on = s.out.words
		s.out.words++
		_, n := laneKind(in.kind)
		in.first = s.back.floats
		s.back.floats += n
	}
	return "i" + itoa(in.word)
}

func (s *shading) gradOf(l *listing) *grad {
	for _, g := range s.back.grads {
		if g.of == l {
			return g
		}
	}
	g := &grad{of: l, on: s.out.words}
	s.out.words++
	s.back.grads = append(s.back.grads, g)
	return g
}

// strideOf is how many floats of the card an element has.
func (s *shading) strideOf(l *listing) string {
	return map[string]string{"2": " * 2", "3": " * 4", "4": " * 4"}[s.codeOf(l.elem)]
}

// read is for an element of a list.
func (s *shading) read(l *listing, index string) term {
	if s.back == nil || l.elem != Float && !l.elem.isVec() && l.elem != Mat4 {
		return s.element(l, index)
	}
	i := s.keep(term{code: index, kind: "i32"})
	p := s.keep(s.element(l, i.code))
	if l.elem == Mat4 {
		p.cell = s.fieldCells(term{code: i.code, list: l}, -1, p.kind)
		return p
	}
	g := s.gradOf(l)
	which := "leaf(u.a" + itoa(g.on) + ", " + itoa(slices.Index(s.back.grads, g)) + "u, " + i.code + s.strideOf(l)
	_, n := laneKind(p.kind)
	var cells []string
	for lane := range n {
		more := ""
		if lane > 0 {
			more = " + " + itoa(lane)
		}
		cells = append(cells, which+more+")")
	}
	p.cell = s.name("c")
	code := cells[0]
	if n > 1 {
		code = cellKind(p.kind) + "(" + strings.Join(cells, ", ") + ")"
	}
	s.emit("let " + p.cell + " = " + code + ";")
	return p
}

// fieldCells is for a field of an archetype in a list, or for a float4x4 in one.
func (s *shading) fieldCells(p term, index int, kind string) string {
	g := s.gradOf(p.list)
	if kind == "mat4x4f" {
		number := slices.Index(s.back.grads, g)
		name := s.name("c")
		s.emit("let " + name + " = leaves(u.a" + itoa(g.on) + ", " + itoa(number) + "u, " + g.placeOf(p.code, index, 16, number).at + ");")
		return name
	}
	at := g.placeOf(p.code, index, cellLanes(kind), slices.Index(s.back.grads, g)).at
	var cells []string
	for lane := range cellLanes(kind) {
		cells = append(cells, "leaf(u.a"+itoa(g.on)+", "+itoa(slices.Index(s.back.grads, g))+"u, "+at+" + "+itoa(lane)+")")
	}
	name, code := s.name("c"), cells[0]
	if isVector(kind) {
		code = cellKind(kind) + "(" + strings.Join(cells, ", ") + ")"
	}
	s.emit("let " + name + " = " + code + ";")
	return name
}

type cellPlace struct {
	at    string
	field *fieldCell
}

// placeOf is where the gradient of a list of archetypes has a field.
func (g *grad) placeOf(element string, index, lanes, number int) cellPlace {
	i := slices.IndexFunc(g.fields, func(f fieldCell) bool { return f.index == index })
	if i < 0 {
		i = len(g.fields)
		g.fields = append(g.fields, fieldCell{index: index, at: g.lanes, lanes: lanes})
		g.lanes += lanes
	}
	f := &g.fields[i]
	return cellPlace{element + " * g" + itoa(number) + "s + " + itoa(f.at), f}
}

// enters is for an assignment to a place in a list, or to a field of an archetype in one, if
// that already has its new value and the way back needs nothing else.
func (s *shading) enters(to place, op string, used bool) bool {
	return s.back != nil && to.list != nil && !s.isOld(to.list) && !used && (op == "" || op == "+" || op == "-")
}

// there reads such a place before it changes.
func (s *shading) there(to place) term {
	if s.back == nil || to.list == nil {
		return s.load(to)
	}
	p := term{}
	if to.field != nil {
		p = s.fieldRead(to.term, to.field.index)
	} else {
		to.list.plain = true
		p = s.read(to.list, to.key)
	}
	p = s.keep(p)
	if to.lane != "" {
		p.code, p.kind = p.code+"."+to.lane, "f32"
		if p.cell != "" {
			p.cell += "." + to.lane
		}
	}
	return p
}

// enterList notes that p goes there, or is added.
func (s *shading) enterList(to place, op string, p term) term {
	l := to.list
	t := l.elem
	if to.field != nil {
		t = s.c.archetypes[string(l.elem)].Fields[to.field.index].Type
	}
	if t != Float && !t.isVec() {
		return term{}
	}
	g := s.gradOf(l)
	l.enters = true
	number := slices.Index(s.back.grads, g)
	kind := s.kindOf(t)
	at := to.key + s.strideOf(l)
	if to.field != nil {
		spot := g.placeOf(to.code, to.field.index, cellLanes(kind), number)
		at, spot.field.enters = spot.at, true
	}
	first := 0
	if to.lane != "" {
		first, kind = strings.Index("xyzw", to.lane), "f32"
	}
	cell := p.cellAs(kind)
	if isVector(kind) {
		cell = s.name("c")
		s.emit("let " + cell + " = " + p.cellAs(kind) + ";")
	}
	for i := range cellLanes(kind) {
		one, spot := cell, at
		if isVector(kind) {
			one += "." + "xyzw"[i:i+1]
		}
		if first+i > 0 {
			spot += " + " + itoa(first+i)
		}
		args := "(u.a" + itoa(g.on) + ", " + itoa(number) + "u, " + spot + ", " + one
		switch op {
		case "":
			s.emit("enter" + args + ");")
		case "+":
			s.emit("more" + args + ", 1f);")
		default:
			s.emit("more" + args + ", -1f);")
		}
	}
	return term{}
}

// addBack is for a total.
func (s *shading) addBack(x Expr, key, lane, op string, p term) {
	kind := s.kindOf(x.typ())
	_, n := laneKind(kind)
	if !isFloaty(kind) {
		return
	}
	if kind == "mat4x4f" {
		s.cannot(noWay)
		return
	}
	var to *seed
	for _, o := range s.back.seeds {
		if o.key == key {
			to = o
		}
	}
	if to == nil {
		to = &seed{key: key, word: s.out.words, lanes: n}
		s.out.words += n
		s.back.seeds = append(s.back.seeds, to)
	}
	if p.cell == "" {
		return
	}
	first := 0
	if lane != "" {
		first, n, kind = strings.Index("xyzw", lane), 1, "f32"
	}
	cell := s.name("c")
	s.emit("let " + cell + " = " + p.cellAs(kind) + ";")
	sign := ""
	if op == "-" {
		sign = "-"
	}
	for i := range n {
		of := cell
		if n > 1 {
			of += "." + "xyzw"[i:i+1]
		}
		s.emit("total(" + of + ", " + sign + "bitcast<f32>(u.a" + itoa(to.word+first+i) + "));")
	}
}

// finishBack adds the lists for the gradients, and puts the parts together.
func (s *shading) finishBack() {
	o := s.out
	list := func(name string, elem Type) *listing {
		t := elem + "[]"
		l := &listing{x: &Held{exprBase: exprBase{T: t}}, key: "$" + name, name: name, elem: elem, rank: 1, word: o.words, write: true}
		o.words++
		o.lists = append(o.lists, l)
		s.shared["$"+name] = true
		return l
	}
	var add, take strings.Builder
	for i, g := range s.back.grads {
		name, elem := "g"+itoa(i), g.of.elem
		if g.lanes > 0 {
			elem = Float
		}
		g.to = list(name, elem)
		at := "i"
		if !g.of.enters {
			at += " + i32(slot % u32(u.a" + itoa(g.on) + ")) * (u.a" + itoa(g.to.word) + " / u.a" + itoa(g.on) + ")" + s.strideOf(g.to)
		}
		add.WriteString("case " + itoa(i) + "u: { " + name + "add(" + at + ", x); }\n")
		take.WriteString("case " + itoa(i) + "u: { if (all) { return bitcast<f32>(atomicExchange(&" + name + "[i], 0u)); } return bitcast<f32>(atomicLoad(&" + name + "[i])); }\n")
	}
	if s.back.floats > 0 {
		s.back.inputs = list("gi", Float)
	}
	var b strings.Builder
	for i, g := range s.back.grads {
		if g.lanes > 0 {
			b.WriteString("const g" + itoa(i) + "s = " + itoa(g.lanes) + ";\n")
		}
	}
	b.WriteString("fn inputs(i: u32, x: f32) { ")
	if s.back.floats > 0 {
		b.WriteString("giadd(i32(i * " + itoa(inputCopies) + "u + slot % " + itoa(inputCopies) + "u), x); ")
	}
	b.WriteString("}\nfn addTo(l: u32, i: i32, x: f32) {\nswitch (l) {\n" + add.String() + "default: { }\n}\n}\n" +
		"fn takeFrom(l: u32, i: i32, all: bool) -> f32 {\nswitch (l) {\n" + take.String() + "default: { }\n}\nreturn 0f;\n}\n" + backLibrary)
	for _, in := range o.inputs {
		if in.on != 0 {
			b.WriteString("var<private> i" + itoa(in.word) + ": " + cellKind(in.kind) + ";\n")
		}
	}
	b.WriteString("fn begin() {\n")
	for _, in := range o.inputs {
		if in.on == 0 {
			continue
		}
		if in.kind == "mat4x4f" {
			b.WriteString("if (u.a" + itoa(in.on) + " != 0) {\ni" + itoa(in.word) + " = used + 1u;\nfor (var i = 0u; i < 16u; i++) { _ = note(vec4u(" + noteInput + ", " + itoa(in.first) + "u + i, 0u, 0u)); }\n}\n")
			continue
		}
		var cells []string
		for i := range cellLanes(in.kind) {
			cells = append(cells, "note(vec4u("+noteInput+", "+itoa(in.first+i)+"u, 0u, 0u))")
		}
		b.WriteString("if (u.a" + itoa(in.on) + " != 0) { i" + itoa(in.word) + " = " + cellKind(in.kind) + "(" + strings.Join(cells, ", ") + "); }\n")
	}
	b.WriteString("}\n")
	s.library = b.String()
	o.back = s.back
	s.finish()
}
