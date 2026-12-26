package compiler

// Counters: in chant (mortal i = 0; i < n; i++), i is a number like any other, so list[i]
// has to find out first whether it is a whole one. For a loop that only counts, the
// generator keeps i in an integer as well, and list[i] and list[i + 1] only compare that
// with the length.
//
// The number next to i can also be an immortal of the whole program, as in cells[i + across].
//
// The integer is only used where it is less than the length of the array. Otherwise the
// usual functions look at the number itself, so mistakes give the same messages. If i
// does not start as a whole number, the integer starts far below 0.

const notWhole = -1 << 31
const farthest = 1 << 16 // what can be added to an index

// findWhole notes which immortals always have the same small whole number.
func findWhole(main *Func) {
	for _, s := range main.Body {
		if s, ok := s.(*VarDecl); ok {
			for _, d := range s.Decls {
				if v := d.Var; v != nil && v.Const && v.Global && v.Type == Number && d.Init != nil {
					v.whole, _ = wholeOf(d.Init)
				}
			}
		}
	}
}

func wholeOf(e Expr) (n int, ok bool) {
	switch e := e.(type) {
	case *NumLit:
		if e.Val >= 0 && e.Val <= farthest && e.Val == float64(int(e.Val)) {
			return int(e.Val), true
		}
	case *Ident:
		if e.Var != nil {
			return e.Var.whole, e.Var.whole != 0
		}
	case *Binary:
		l, left := wholeOf(e.L)
		r, right := wholeOf(e.R)
		if !left || !right || e.Call != nil {
			return 0, false
		}
		switch e.Op {
		case "+":
			n = l + r
		case "-":
			n = l - r
		case "*":
			n = l * r
		default:
			return 0, false
		}
		return n, n >= -farthest && n <= farthest
	}
	return 0, false
}

// countedStep returns what a loop adds to v after each step, if that is all that it does.
func countedStep(s *For) (v *Var, by int) {
	d, ok := s.Init.(*VarDecl)
	if !ok || s.Cond == nil || len(d.Decls) != 1 || d.Decls[0].Init == nil {
		return nil, 0
	}
	v = d.Decls[0].Var
	if v.Global || v.Type != Number {
		return nil, 0
	}
	var target Expr
	op := ""
	switch p := s.Post.(type) {
	case *Update:
		target, op, by = p.Target, p.Op, 1
	case *Assign:
		n, ok := p.Value.(*NumLit)
		if !ok || p.Call != nil || n.Val != float64(int(n.Val)) || n.Val < 1 || n.Val > 1024 {
			return nil, 0
		}
		target, op, by = p.Target, p.Op, int(n.Val)
	}
	if id, ok := target.(*Ident); !ok || id.Var != v || op != "+" && op != "-" {
		return nil, 0
	}
	if op == "-" {
		by = -by
	}
	return v, by
}

// counts reports whether keeping v as an integer helps, and nothing in the loop changes v.
func counts(v *Var, cond Expr, body Stmt) bool {
	same := map[*Var]bool{v: true}
	useful, changes := false, false
	look := func(n any) {
		var target Expr
		switch n := n.(type) {
		case *VarDecl:
			for _, d := range n.Decls {
				if id, ok := d.Init.(*Ident); ok && same[id.Var] && isCopy(d) {
					same[d.Var] = true
				}
			}
		case *Index:
			if x, _ := offset(n.I); x != nil && same[x] && n.Make == "" && len(n.More) == 0 && n.X.typ().isArray() {
				useful = true
			}
		case *Assign:
			target = n.Target
		case *Update:
			target = n.Target
		}
		if id, ok := target.(*Ident); ok && same[id.Var] {
			changes = true
		}
	}
	walk(cond, look)
	walk(body, look)
	return useful && !changes
}

func isCopy(d *Declarator) bool { return !d.Var.Global && d.Var.Type == Number }

// offset splits an index such as i - 1 into the variable and the number.
func offset(e Expr) (*Var, int) {
	if id, ok := e.(*Ident); ok {
		return id.Var, 0
	}
	if b, ok := e.(*Binary); ok && b.Call == nil && (b.Op == "+" || b.Op == "-") {
		id, isVar := b.L.(*Ident)
		if n, ok := wholeOf(b.R); isVar && ok {
			if b.Op == "-" {
				n = -n
			}
			return id.Var, n
		}
	}
	return nil, 0
}

// startCounter returns the integer for a loop whose variable has its first value, or -1.
func (g *generator) startCounter(s *For) (v *Var, local, by int) {
	v, by = countedStep(s)
	if g.taping || v == nil || !counts(v, s.Cond, s.Body) {
		return nil, -1, 0
	}
	local = g.temp(Boolean)
	g.getVar(v)
	g.op("i32.trunc_sat_f64_s")
	g.op("local.tee", local)
	g.op("i32.const", notWhole)
	g.op("local.get", local)
	g.op("f64.convert_i32_s")
	g.getVar(v)
	g.op("f64.eq")
	g.op("select")
	g.op("local.set", local)
	g.counters[v] = local
	return v, local, by
}

func (g *generator) endCounter(v *Var, local int) {
	if v != nil {
		for u, l := range g.counters { // also its copies
			if l == local {
				delete(g.counters, u)
			}
		}
		g.release(Boolean, local)
	}
}

// counterOf returns the integer for the index of an element, and what to add to it.
func (g *generator) counterOf(ix *Index) (local, add int, ok bool) {
	if g.taping || len(ix.More) > 0 || !ix.X.typ().isArray() && !ix.Flat {
		return 0, 0, false
	}
	v, add := offset(ix.I)
	if v == nil {
		return 0, 0, false
	}
	local, ok = g.counters[v]
	return local, add, ok
}

// counted turns the array on the stack into the address of an element.
func (g *generator) counted(ix *Index, writes bool, local, add int) {
	t := ix.X.typ()
	if ix.Flat {
		t = t.elem() + "[]"
	}
	arr := g.temp(Boolean)
	index := func() {
		g.op("local.get", local)
		if add != 0 {
			g.op("i32.const", add)
			g.op("i32.add")
		}
	}
	quick := func() {
		g.op("i32.load", 8)
		index()
		g.op("i32.const", t.elem().shift())
		g.op("i32.shl")
		g.op("i32.add")
	}
	if ix.Flat { // the loop around it makes sure that the index is right
		quick()
		g.release(Boolean, arr)
		return
	}
	g.op("local.tee", arr)
	g.op("i32.load")
	index()
	g.op("i32.gt_u")
	g.op("if", valI32)
	g.op("local.get", arr)
	quick()
	g.op("else")
	g.op("local.get", arr)
	g.expr(ix.I)
	if writes {
		g.arr("elem_w", t)
	} else {
		g.arr("elem", t)
	}
	g.op("end")
	g.release(Boolean, arr)
}
