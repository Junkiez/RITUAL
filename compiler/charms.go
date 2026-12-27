package compiler

import "slices"

// Enchantments and wards on archetypes:
//
//	@counted @alive archetype Hero { hp, name: words }
//
// Both run once for every "evoke Hero". They wrap a ritual that gets the fields and makes
// the Hero, as they would wrap any other; "evoke Hero" then calls that.
//
// A ward also runs whenever one of the fields that it names gets another value, and sees
// that value before it is stored. The checker writes hero.hp = 5 as
//
//	{ immortal o = hero; mortal n = 5; alive(n); o.hp = n; }
//
// All of this happens when compiling: an archetype without them, and a field that no ward
// names, is made and changed as if they did not exist.

// enchant sorts the charms of an archetype, once all of them are known.
func (p *parser) enchantArchetype(r *Archetype) {
	var around []charm
	var falters Type
	for _, c := range r.charms {
		p.prog.try(func() {
			if c.name == "relic" {
				fail(c.pos, "@relic is only for rituals so far")
			}
			ward := p.prog.Wards[p.prog.key(c.name, c.pos)]
			if ward == nil {
				around = append(around, c)
				return
			}
			if len(c.args) > 0 {
				fail(c.pos, "ward '%s' takes no values; it sees the fields of the archetype", c.name)
			}
			for _, want := range ward.Params {
				i := r.field(want.Name)
				if i < 0 {
					fail(c.pos, "ward '%s' needs a field named '%s', which archetype '%s' does not have", c.name, want.Name, r.Name)
				}
				if have := r.Fields[i].Type; have != want.Type {
					fail(c.pos, "ward '%s' needs '%s' to be %s, but in archetype '%s' it is %s", c.name, want.Name, want.Type, r.Name, have)
				}
			}
			if ward.Falters != "" && falters != "" && ward.Falters != falters {
				fail(c.pos, "ward '%s' falters with %s, but another ward of archetype '%s' with %s", c.name, ward.Falters, r.Name, falters)
			}
			if ward.Falters != "" {
				falters = ward.Falters
			}
			around = append(around, c)
			r.wards = append(r.wards, ward)
			p.prog.warded = true
		})
	}
	if len(around) == 0 {
		return
	}
	f := &Func{Name: r.Name, Pos: r.Pos, Result: Type(r.Name), Falters: falters, explicitResult: true, hidden: true, kind: "archetype", charms: around}
	lit := &ArchetypeLit{exprBase: exprBase{Pos: r.Pos}, Name: r.Name, At: r.Pos, Bare: true}
	for _, field := range r.Fields {
		name := "#" + field.Name // no name that a program can have
		f.Params = append(f.Params, Param{name, field.Type, field.Pos})
		lit.Fields = append(lit.Fields, &FieldInit{Name: field.Name, Pos: field.Pos, Value: &Ident{exprBase: exprBase{Pos: field.Pos}, Name: name}})
	}
	f.Body = []Stmt{&Return{r.Pos, lit}}
	r.maker = f
	p.prog.Funcs = append(p.prog.Funcs, f)
}

// make turns "evoke Hero { }", which has been checked, into a call of its enchantments and wards.
func (c *checker) make(e *ArchetypeLit, r *Archetype) {
	if r.maker.Falters != "" {
		c.mayFalter(e.Pos, r.maker.Falters, "'evoke "+r.Name+"'")
	}
	flow := &Flow{}
	args := make([]Expr, len(r.Fields))
	sorted := slices.IsSortedFunc(e.Fields, func(a, b *FieldInit) int { return a.Index - b.Index })
	for _, f := range e.Fields {
		args[f.Index] = f.Value
		if !sorted { // the values still come in the order they are written in
			v := c.hidden(r.Fields[f.Index].Type)
			flow.Body = append(flow.Body, setTo(v, f.Value))
			args[f.Index] = useVar(v)
		}
	}
	flow.Out = &Call{exprBase: exprBase{Pos: e.Pos, T: Type(r.Name)}, Callee: &Ident{Name: r.Name}, Args: args, Fn: r.maker}
	e.Swap = flow
}

// guard is a ward that a change of a field has to pass. It has a kind if the field is one
// of a spirit, and only that archetype has the ward.
type guard struct {
	kind Type
	ward *Func
}

func (c *checker) guards(t Type, field string) (out []guard) {
	of := func(r *Archetype, kind Type) {
		if r == nil {
			return
		}
		for _, w := range r.wards {
			if len(w.Params) == 0 || slices.ContainsFunc(w.Params, func(p Param) bool { return p.Name == field }) {
				out = append(out, guard{kind, w})
			}
		}
	}
	t = t.base()
	of(c.archetypes[string(t)], "")
	if s := c.spirits[t]; s != nil {
		for _, o := range s.Of {
			of(c.archetypes[string(o.Type)], o.Type)
		}
	}
	return out
}

// guarded checks an assignment or ++ whose target is a field with a ward, and returns
// what to do instead, or nil for any other. "change" makes the same expression for
// another target.
func (c *checker) guarded(target Expr, pos Pos, after bool, change func(target Expr) Expr) *Flow {
	place, ok := target.(*Member)
	if !c.prog.warded || !ok {
		return nil
	}
	c.expr(target, "")
	done(target)
	lane := ""
	if place.Lanes != nil {
		lane = place.Name
		if place, ok = place.X.(*Member); !ok {
			return nil
		}
	}
	if place.Field < 0 {
		return nil
	}
	guards := c.guards(place.X.typ(), place.Name)
	if guards == nil {
		return nil
	}
	c.target(target)

	of := place.X.typ().base()
	o := c.hidden(of)
	field := func(i int, kind Type) Expr {
		x := useVar(o)
		if kind != "" {
			x.setType(kind)
		} else {
			kind = of
		}
		f := Param{place.Name, place.T, pos}
		if r := c.archetypes[string(kind)]; r != nil {
			f = r.Fields[i]
		} else {
			f.Type = c.shared(c.spirits[kind], place).Type
		}
		m := &Member{exprBase: exprBase{Pos: place.Pos}, X: x, Name: f.Name, Glyph: -1, Field: i, At: place.At}
		m.T = m.readFrom(f.Type)
		return done(m)
	}
	old := field(place.Field, "")
	t := old.from()
	if t == "" {
		t = old.typ()
	}
	n := c.hidden(t)
	now := func() Expr {
		x := useVar(n)
		x.(*Ident).Pos = target.position()
		if lane == "" {
			return done(x)
		}
		m := &Member{exprBase: exprBase{Pos: target.position()}, X: done(x), Name: lane, Glyph: -1, Field: -1}
		c.expr(m, "")
		return done(m)
	}
	flow := &Flow{Body: []Stmt{setTo(o, place.X), setTo(n, old)}, Out: now()}
	inner := change(now())
	it := c.expr(inner, "")
	if after { // x++ gives what was there
		was := c.hidden(it)
		flow.Body, flow.Out = append(flow.Body, setTo(was, inner)), useVar(was)
	} else {
		flow.Body = append(flow.Body, &ExprStmt{inner})
	}
	for _, g := range guards {
		call := &Call{exprBase: exprBase{Pos: pos, T: Void}, Callee: &Ident{Name: g.ward.Name}, Fn: g.ward}
		r := c.archetypes[string(of)]
		if g.kind != "" {
			r = c.archetypes[string(g.kind)]
		}
		for _, p := range g.ward.Params {
			if p.Name == place.Name {
				call.Args = append(call.Args, useVar(n))
			} else {
				call.Args = append(call.Args, field(r.field(p.Name), g.kind))
			}
		}
		if g.ward.Falters != "" {
			c.mayFalter(pos, g.ward.Falters, "ward '"+g.ward.Name+"'")
		}
		var s Stmt = &ExprStmt{call}
		if g.kind != "" {
			s = &If{Cond: &Is{exprBase: exprBase{Pos: pos, T: Boolean}, X: useVar(o), Name: string(g.kind), Kind: g.kind, Tag: c.prog.tags[g.kind]}, Then: s}
		}
		flow.Body = append(flow.Body, s)
	}
	to := field(place.Field, "")
	to.setAs(to.from())
	store := &Assign{exprBase: exprBase{Pos: pos}, Target: to, Value: useVar(n)}
	store.T = store.readFrom(t)
	flow.Body = append(flow.Body, &ExprStmt{store})
	return flow
}
