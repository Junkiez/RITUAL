package compiler

import "strings"

// Chants right inside of a chant with @gpu, as for the rows and columns of a picture:
//
//	@gpu chant (immortal y := range(sky.high)) chant (immortal x := range(sky.wide)) sky[y, x] = ...;
//
// A graphics card wants thousands of rounds at once, and there are not that many rows. So
// if every round of the inner chant only changes its own place too, each of them is one of
// its own there.

type (
	// nest is a chant with a counter in another one, which has nothing else in it than some
	// variables before.
	nest struct {
		vars []Stmt
		loop *For
		step int
	}
	// column is a nest that became a part of the number of a round.
	column struct {
		from, to Expr
		op       string
		step     int
		word     int // where the shader finds how many rounds it has
	}
)

// nestsIn finds the chants in the body of another.
func nestsIn(body Stmt) []nest {
	var out []nest
	var vars []Stmt
	for {
		switch s := body.(type) {
		case *Block:
			if len(s.Body) == 0 {
				return out
			}
			for _, v := range s.Body[:len(s.Body)-1] {
				if _, ok := v.(*VarDecl); !ok {
					return out
				}
				vars = append(vars, v)
			}
			body = s.Body[len(s.Body)-1]
		case *If:
			if by, ok := s.Cond.(*Call); !ok || by.Builtin != "$onCard" {
				return out
			}
			body = s.Then
		case *ForOf:
			if s.As == nil {
				return out
			}
			body = s.As
		case *For:
			init, ok := s.Init.(*VarDecl)
			cond, compares := s.Cond.(*Binary)
			if !ok || !compares || s.Post == nil || len(init.Decls) != 1 || init.Decls[0].Init == nil || !strings.Contains("< > <= >=", cond.Op) {
				return out
			}
			by, whole := signedStep(s.Post)
			own := init.Decls[0].Var
			if !whole || !isVar(cond.L, own) || !isVar(targetOf(s.Post), own) || endsEarly(s.Body) {
				return out
			}
			fixed := map[localVar]bool{key(own): true}
			for _, v := range vars {
				for _, d := range v.(*VarDecl).Decls {
					fixed[key(d.Var)] = true
				}
			}
			if sets(s.Body, fixed) {
				return out
			}
			out = append(out, nest{vars, s, by})
			vars, body = nil, s.Body
		default:
			return out
		}
	}
}

// sets reports whether something changes one of the variables.
func sets(body Stmt, vars map[localVar]bool) bool {
	found := false
	walk(body, func(n any) {
		var target Expr
		switch n := n.(type) {
		case *Assign:
			target = n.Target
		case *Update:
			target = n.Target
		}
		if m, ok := target.(*Member); ok && m.Lanes != nil {
			target = m.X
		}
		if id, ok := target.(*Ident); ok && id.Var != nil && !id.Var.Global && vars[key(id.Var)] {
			found = true
		}
	})
	return found
}

// endsEarly reports whether a chant with this body has a banish.
func endsEarly(s Stmt) bool {
	switch s := s.(type) {
	case *Block:
		for _, x := range s.Body {
			if endsEarly(x) {
				return true
			}
		}
	case *If:
		return endsEarly(s.Then) || s.Else != nil && endsEarly(s.Else)
	case *Branch:
		return !s.Continue
	}
	return false
}

// depth is how many of the nests can become rounds: in those, everything that rounds change
// is at a place that no other round has.
func (r *rounds) depth(nests int) int {
	own := map[string]bool{}
	for _, t := range r.touches {
		if t.write && t.key != "" {
			own[t.root] = true
		}
	}
	for _, t := range r.touches {
		if own[t.root] {
			for i := range nests {
				if !strings.Contains(t.key, "|"+itoa(i)+"|") {
					nests = i
					break
				}
			}
		}
	}
	return nests
}

// steady reports whether an expression is the same for all rounds, and easy to work out.
func (s *shading) steady(e Expr) bool {
	switch e := e.(type) {
	case *NumLit:
		return true
	case *Ident:
		return e.Var != nil && (e.Var.Global || !s.inside[key(e.Var)])
	case *Member:
		return e.Flow == nil && e.Glyph < 0 && (e.Field >= 0 || e.Lanes == nil) && s.steady(e.X)
	case *Binary:
		return e.Call == nil && strings.Contains("+-*/", e.Op) && s.steady(e.L) && s.steady(e.R)
	case *Call:
		if !strings.HasPrefix(e.Builtin, "Math.") || e.Builtin == "Math.random" {
			return false
		}
		for _, a := range e.Args {
			if !s.steady(a) {
				return false
			}
		}
		return true
	}
	return false
}

// columns makes the nests a part of the rounds, and returns the code for the number of the
// outer one. It gives "" if that does not work.
func (s *shading) columns(outer *Var, nests []nest) string {
	var out []column
	s.inside = map[localVar]bool{key(outer): true}
	for _, n := range nests {
		for _, v := range append(n.vars[:len(n.vars):len(n.vars)], n.loop.Init) {
			for _, d := range v.(*VarDecl).Decls {
				s.inside[key(d.Var)] = true
			}
		}
	}
	for _, n := range nests {
		before := map[localVar]Expr{}
		for _, v := range n.vars {
			for _, d := range v.(*VarDecl).Decls {
				before[key(d.Var)] = d.Init
			}
		}
		plain := func(e Expr) Expr {
			if id, ok := e.(*Ident); ok && id.Var != nil && !id.Var.Global && before[key(id.Var)] != nil {
				return before[key(id.Var)]
			}
			return e
		}
		cond := n.loop.Cond.(*Binary)
		c := column{from: plain(n.loop.Init.(*VarDecl).Decls[0].Init), to: plain(cond.R), op: cond.Op, step: n.step}
		if !s.steady(c.from) || !s.steady(c.to) || !s.isWhole(c.from) {
			return ""
		}
		out = append(out, c)
	}
	rest := "n"
	for i := len(out) - 1; i >= 0; i-- {
		out[i].word = s.out.words
		s.out.words++
		size := "u.a" + itoa(out[i].word)
		s.emit("let p" + itoa(i) + " = " + rest + " % " + size + ";")
		s.emit("let q" + itoa(i) + " = " + rest + " / " + size + ";")
		rest = "q" + itoa(i)
	}
	s.out.columns = out
	return rest
}
