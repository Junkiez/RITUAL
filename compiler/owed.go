package compiler

import "slices"

// Totals that the program does not wait for
//
// A chant with "total += x" can go on without waiting as well, as long as the program does
// something else before it looks at the total. The host then says 1 plus the number of what it
// owes. The program asks for that before the next statement in the same list that has to do
// with the variable, or that may leave the list, and at its end. Then the total gets added as
// always. Other chants that only add to the same variable do not matter.
//
// If the processor has to do such a chant again, the loop starts with a total of 0, and what it
// adds up goes where the host would have put it; see redo.go.

type owed struct {
	sh     *script
	id     int
	totals int // address
	number int // local with what the host owes
	vars   []*Var
}

// mayOwe returns the chant in a list of statements, if it should not wait for its totals.
func (g *generator) mayOwe(list []Stmt, i int) Stmt {
	s, sh := cardOf(list[i])
	if g.cards == nil || g.taping || !g.isCarded(sh) || len(sh.totals) == 0 || i+1 == len(list) {
		return nil
	}
	vars := totalVars(sh)
	if vars == nil || slices.ContainsFunc(vars, func(v *Var) bool { return v.Global && len(g.curses) > 0 }) {
		return nil
	}
	buried := false // cleanup may run at any time
	for _, s := range g.fn.Body {
		walk(s, func(n any) {
			if b, ok := n.(*Bury); ok && mentions(b, vars) {
				buried = true
			}
		})
	}
	if buried || g.touches(list[i+1], vars) || isLast(list[i+1:]) {
		return nil
	}
	return s
}

// isLast reports whether nothing in the list takes long.
func isLast(list []Stmt) bool {
	for _, s := range list {
		long := false
		walk(s, func(n any) {
			switch n := n.(type) {
			case *For, *ForOf, *While, *DoWhile:
				long = true
			case *Call:
				long = long || n.Fn != nil
			}
		})
		if long {
			return false
		}
	}
	return true
}

// cardOf returns the chant that a statement is, and its shader. One over a range is at the end
// of a block of its own.
func cardOf(s Stmt) (Stmt, *script) {
	switch s := s.(type) {
	case *For:
		return s, s.card
	case *ForOf:
		if b, ok := s.As.(*Block); ok && len(b.Body) > 0 {
			for _, x := range b.Body[:len(b.Body)-1] {
				if _, ok := x.(*VarDecl); !ok {
					return s, nil
				}
			}
			return cardOf(b.Body[len(b.Body)-1])
		}
		return s, s.card
	}
	return s, nil
}

// totalVars returns the variables that a chant adds to, or nil if there is something else.
func totalVars(sh *script) []*Var {
	var out []*Var
	for _, t := range sh.totals {
		id, ok := t.x.(*Ident)
		if !ok || id.Var == nil || id.swap() != nil {
			return nil
		}
		out = append(out, id.Var)
	}
	return out
}

func mentions(n any, vars []*Var) bool {
	found := false
	walk(n, func(n any) {
		if id, ok := n.(*Ident); ok && slices.Contains(vars, id.Var) {
			found = true
		}
	})
	return found
}

// touches reports whether a statement may need the variables, or may go somewhere else.
func (g *generator) touches(s Stmt, vars []*Var) bool {
	_, sh := cardOf(s)
	carded := g.isCarded(sh) && (len(sh.totals) == 0 || totalVars(sh) != nil)
	if carded { // totals cannot be read in their own chant
		for _, x := range sh.totals {
			if id := x.x.(*Ident); slices.Contains(vars, id.Var) {
				vars = slices.DeleteFunc(slices.Clone(vars), func(v *Var) bool { return v == id.Var })
			}
		}
		for _, in := range sh.inputs {
			if mentions(in.x, vars) {
				return true
			}
		}
	}
	return mentions(s, vars) || leaves(s, false) || !carded && slices.ContainsFunc(vars, func(v *Var) bool { return v.Global }) && callsOut(s)
}

// callsOut reports whether other rituals may run during a statement.
func callsOut(s Stmt) bool {
	found := false
	walk(s, func(n any) {
		switch n := n.(type) {
		case *While, *DoWhile, *For, *ForOf, *Pass:
			found = true
		case *Call:
			found = found || n.Fn != nil
		}
	})
	return found
}

// leaves reports whether the statement after this one may be skipped, or has to wait.
func leaves(n any, inLoop bool) bool {
	switch n := n.(type) {
	case *Branch:
		return !inLoop
	case *Return, *Falter, *Bury, *Coven, *Curse, *Pass:
		return true
	case *Call:
		if n.Fn != nil && (n.Fn.Falters != "" || n.Fn.waits || n.Fn.Distant) {
			return true
		}
	case *While, *DoWhile, *For:
		inLoop = true
	case *ForOf:
		inLoop = inLoop || n.As == nil
	}
	return slices.ContainsFunc(children(n), func(x any) bool { return x != nil && leaves(x, inLoop) })
}

// owe is for the start of a statement: it asks for everything that this one may need, of what
// is owed in the same list.
func (g *generator) owe(s Stmt, from int) {
	left := slices.Clone(g.debts[:from])
	for _, o := range g.debts[from:] {
		if s != nil && !g.touches(s, o.vars) && !(g.w != nil && mayWait(s)) {
			left = append(left, o)
			continue
		}
		g.collect(o)
		g.release(Boolean, o.number)
	}
	g.debts = left
}

// collect asks for a total, unless it is there already.
func (g *generator) collect(o *owed) {
	g.op("local.get", o.number)
	g.op("i32.const", 1)
	g.op("i32.gt_u")
	g.op("if")
	g.op("local.get", o.number)
	g.op("i32.const", 2)
	g.call("gpu")
	g.op("drop")
	g.addTotals(o.sh, o.totals, nil)
	g.op("i32.const", 0)
	g.op("local.set", o.number)
	g.op("end")
}
