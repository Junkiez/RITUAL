package compiler

import (
	"slices"
	"strings"
)

// Chants that go on without waiting
//
// Waiting for the graphics card takes milliseconds, even if the chant itself takes almost
// nothing. So once a chant has worked there, the hosts only send it, and the program goes on.
// But now and then the card finds something that only the processor can deal with; see
// shaders.go. The host then takes back what this chant and those after it have done there, and
// the processor does them all after all, in the same order.
//
// By then, the program is somewhere else. So before a chant, it saves everything that the loop
// may need: its variables, the global ones that change, and the same for the fields and
// matrices that the shader gets. For each chant there is a function "$redo" with a number,
// which works with what is saved:
//
//	$redo(0) exchanges the global variables and fields with those that were saved,
//	$redo(1) runs the loop,
//	$redo(2) exchanges them again.
//
// The hosts wait for all chants before the program changes one of the lists that they need, or
// moves anything in the memory. So nothing else can be different.

type redo struct {
	chant    int
	fn       *Func
	declared int // how many variables that has
	loop     Stmt
	arr      int // where the address of the list is, for a chant over one
	locals   int // where the variables start
	fields   []redoField
	globals  int // where the global ones start
	totals   int // where the sums of the script go
	sh       *script
	mats     []redoField
}

type redoField struct {
	x  Expr
	at int
}

func sizeSaved(t Type) int {
	if t.isVec() {
		return 16
	}
	return 8
}

// changing adds the fields on the way to e that the program changes somewhere, and reports
// whether it understands e.
func (g *generator) changing(e Expr, out *[]redoField) bool {
	found := 0
	walk(e, func(n any) {
		if m, ok := n.(*Member); ok && g.changes(m) {
			found++
		}
	})
	before := len(*out)
	var add func(e Expr)
	add = func(e Expr) {
		if e.swap() != nil {
			return
		}
		switch e := e.(type) {
		case *Member:
			if e.Flow != nil {
				return
			}
			if e.X.typ() != "" {
				add(e.X)
			}
			if g.changes(e) {
				*out = append(*out, redoField{x: e})
			}
		case *Binary:
			add(e.L)
			add(e.R)
		case *Unary:
			add(e.X)
		}
	}
	add(e)
	return len(*out)-before == found
}

func (g *generator) changes(m *Member) bool {
	return m.Field >= 0 && m.Flow == nil && slices.ContainsFunc(fieldSources(g.prog, m.X.typ(), m.Name), func(s source) bool { return g.cards.changes[s] })
}

// saveForRedo saves what a loop needs before the card gets it, if the host may do so later. That
// goes for one with totals only if they may be owed; see owed.go.
func (g *generator) saveForRedo(id int, s Stmt, sh *script, totals int, owing bool) bool {
	if len(sh.totals) > 0 && !owing || g.taping {
		return false
	}
	r := &redo{chant: id, fn: g.fn, declared: g.declared, loop: s, totals: totals, sh: sh}
	exprs := []Expr{}
	for _, in := range sh.inputs {
		exprs = append(exprs, in.x)
	}
	for _, l := range sh.lists {
		if strings.HasPrefix(l.key, "codes ") { // nobody notices if words change meanwhile
			return false
		}
		if l.vision == nil {
			exprs = append(exprs, l.x)
		}
	}
	for _, c := range sh.columns {
		exprs = append(exprs, c.from, c.to)
	}
	for _, e := range exprs {
		if !g.changing(e, &r.fields) {
			return false
		}
	}
	size := 8
	r.locals = size
	for i := range r.declared {
		size += sizeSaved(g.fn.locals[i])
	}
	r.globals = size
	for _, v := range g.globals {
		if !v.Const {
			size += sizeSaved(v.Type)
		}
	}
	for i := range r.fields {
		r.fields[i].at = size
		size += sizeSaved(r.fields[i].x.typ())
	}
	for _, in := range sh.inputs {
		if in.kind == "mat4x4f" {
			r.mats = append(r.mats, redoField{in.x, size})
			size += 64
		}
	}
	at := g.reserve(size)
	g.redos = append(g.redos, r)
	g.kernel("redo:" + itoa(id))
	g.chants[id].Save, g.chants[id].Saved = at, size
	r.arr, r.locals, r.globals = at, at+r.locals, at+r.globals

	if sh.over != nil {
		g.op("i32.const", 0)
		sh.over.get()
		g.op("i32.store", at)
	}
	to := r.locals
	for i := range r.declared {
		t := g.fn.locals[i]
		g.op("i32.const", 0)
		g.op("local.get", i+g.shift)
		if i >= len(g.fn.Params) && g.shift == 0 { // see isSlim; the function has no such variables, because it is not at 0
			switch t {
			case Int:
				g.op("f64.convert_i32_s")
			case Float:
				g.op("f64.promote_f32")
			}
		}
		g.store(t, to)
		to += sizeSaved(t)
	}
	for _, v := range g.globals {
		if !v.Const {
			g.op("i32.const", 0)
			g.op("global.get", v.Index+1)
			g.store(v.Type, to)
			to += sizeSaved(v.Type)
		}
	}
	for i := range r.fields {
		f := &r.fields[i]
		f.at += at
		m := f.x.(*Member)
		g.op("i32.const", 0)
		g.expr(m.X)
		g.load(g.fieldType(m), g.placeOf(m))
		g.store(g.fieldType(m), f.at)
	}
	for i := range r.mats {
		m := &r.mats[i]
		m.at += at
		g.op("i32.const", m.at)
		g.expr(m.x)
		g.op("i32.load", 8)
		g.op("i32.const", 64)
		g.op("memory.copy")
	}
	return true
}

// fieldType is that of a field as it is in memory.
func (g *generator) fieldType(m *Member) Type { return g.fields[g.kindOf(m.X.typ())][m.Field].Type }

func (g *generator) kindOf(t Type) Type {
	if s := g.spirit(t.base()); s != nil {
		return s.Of[0].Type
	}
	return t.base()
}

func (g *generator) redoFunction(chant int) wasmFunc {
	r := g.redos[slices.IndexFunc(g.redos, func(r *redo) bool { return r.chant == chant })]
	f := *r.fn
	f.locals = slices.Clone(f.locals[:r.declared])
	g.code, g.fn, g.free, g.regs, g.declared = code{}, &f, map[Type][]int{}, nil, r.declared
	g.counters, g.shift = map[*Var]int{}, 1
	defer func() { g.shift = 0 }()
	g.forget()
	at := r.locals
	for i := range r.declared {
		t := f.locals[i]
		g.op("i32.const", 0)
		g.load(t, at)
		g.op("local.set", i+1)
		at += sizeSaved(t)
	}
	g.op("local.get", 0)
	g.op("i32.const", 1)
	g.op("i32.eq")
	g.op("if")
	for _, t := range r.sh.totals {
		if t.x.typ().isVec() {
			g.f32(0)
			g.op("f32x4.splat")
		} else {
			g.f64(0)
		}
		g.setVar(t.x.(*Ident).Var)
	}
	switch s := r.loop.(type) {
	case *For:
		g.guardLoop(s)
		g.countLoop(s)
	case *ForOf:
		arr, i := g.temp(Boolean), g.temp(Boolean)
		g.op("i32.const", 0)
		g.op("i32.load", r.arr)
		g.op("local.set", arr)
		g.guardLoop(s)
		g.listLoop(s, arr, i)
	}
	for i, t := range r.sh.totals {
		g.op("i32.const", 0)
		g.getVar(t.x.(*Ident).Var)
		g.store(t.x.typ(), r.totals+16*i)
	}
	g.op("else")
	g.op("local.get", 0)
	g.op("i32.eqz")
	g.op("if")
	g.exchangeGlobals(r)
	for i := range r.fields {
		g.exchangeField(r.fields[i])
	}
	for i := range r.mats {
		g.exchangeMat(r.mats[i])
	}
	g.op("else")
	for i := range r.mats {
		g.exchangeMat(r.mats[len(r.mats)-1-i])
	}
	for i := range r.fields {
		g.exchangeField(r.fields[len(r.fields)-1-i])
	}
	g.exchangeGlobals(r)
	g.op("end")
	g.op("end")
	var locals []byte
	for _, t := range f.locals {
		locals = append(locals, valType(t))
	}
	return wasmFunc{"$redo" + itoa(chant), signature{params: valTypes("i")}, locals, g.buf}
}

func (g *generator) exchangeGlobals(r *redo) {
	at := r.globals
	for _, v := range g.globals {
		if v.Const {
			continue
		}
		g.op("i32.const", 0)
		g.op("global.get", v.Index+1)
		g.op("i32.const", 0)
		g.load(v.Type, at)
		g.op("global.set", v.Index+1)
		g.store(v.Type, at)
		at += sizeSaved(v.Type)
	}
}

func (g *generator) exchangeField(f redoField) {
	m := f.x.(*Member)
	t, x := g.fieldType(m), g.temp(Boolean)
	g.expr(m.X)
	g.op("local.set", x)
	g.op("i32.const", 0)
	g.op("local.get", x)
	g.load(t, g.placeOf(m))
	g.op("local.get", x)
	g.op("i32.const", 0)
	g.load(t, f.at)
	g.store(t, g.placeOf(m))
	g.store(t, f.at)
	g.release(Boolean, x)
}

// exchangeMat goes over the 16 numbers, four at a time.
func (g *generator) exchangeMat(f redoField) {
	x := g.temp(Boolean)
	g.expr(f.x)
	g.op("i32.load", 8)
	g.op("local.set", x)
	for i := range 4 {
		g.op("i32.const", 0)
		g.op("local.get", x)
		g.op("v128.load", 16*i)
		g.op("local.get", x)
		g.op("i32.const", 0)
		g.op("v128.load", f.at+16*i)
		g.op("v128.store", 16*i)
		g.op("v128.store", f.at+16*i)
	}
	g.release(Boolean, x)
}
