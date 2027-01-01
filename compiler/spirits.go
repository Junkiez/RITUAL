package compiler

import (
	"slices"
	"strings"
	"unicode/utf16"
)

// Spirits are one of several archetypes, and "T?" is a T or void:
//
//	spirit Shape { Circle, Square }
//	ritual area(s: Shape): number {
//	  divine (s) {
//	    Circle c => give c.r * c.r * 3;
//	    Square q => give q.side * q.side;
//	  }
//	}
//
// Both are the pointer to the archetype itself, so making one of it costs nothing. An
// archetype that belongs to a spirit has its tag in the 8 bytes before its fields, and
// void is a null pointer.
//
// What a condition finds out about a variable is known where it holds: after
// "ask (x === void) give;" x is a T. That only works for variables that never change.

const nothing Type = "void?" // the type of "void" where nothing else is known

func (t Type) isMaybe() bool { return strings.HasSuffix(string(t), "?") }
func (t Type) base() Type    { return Type(strings.TrimSuffix(string(t), "?")) }

type Spirit struct {
	Name string
	Pos  Pos
	Of   []Param // names and types of its archetypes
}

type (
	VoidLit struct{ exprBase }
	// Is asks whether X, a spirit, is the archetype Name.
	Is struct {
		exprBase
		X    Expr
		Name string
		At   Pos  // of the name
		Kind Type // the archetype; filled in by the checker
		Tag  int
	}
	// Divine is noted at the first "ask" that a divine becomes.
	Divine struct {
		Pos    Pos
		X      Expr // the hidden variable
		Kinds  []Param
		Values []Expr
		Void   bool
		last   *If // without an else
	}
)

// spiritDecl parses: spirit Name { First, Second }
func (p *parser) spiritDecl() {
	p.advance()
	name := p.ident()
	checkTypeName(name, "a spirit")
	p.declare(name)
	s := &Spirit{Name: p.prog.typeName(name.text, name.pos), Pos: name.pos}
	p.expect("{")
	for !p.at("}") {
		n := p.ident()
		p.prog.study.evoked(p, n)
		t := Type(p.prog.typeName(n.text, n.pos))
		if t == "" {
			fail(n.pos, "no archetype is named '%s'", n.text)
		}
		if slices.ContainsFunc(s.Of, func(o Param) bool { return o.Type == t }) {
			fail(n.pos, "'%s' is there twice", n.text)
		}
		s.Of = append(s.Of, Param{n.text, t, n.pos})
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	if len(s.Of) == 0 {
		fail(name.pos, "spirit '%s' needs at least one archetype", s.Name)
	}
	p.prog.Spirits = append(p.prog.Spirits, s)
}

// askStmt parses: ask (cond) { } else { }, and ask (immortal x := maybe) { }
func (p *parser) askStmt() Stmt {
	p.advance()
	s := &If{}
	var out Stmt = s
	if p.i+1 < len(p.toks) && (p.toks[p.i+1].text == "immortal" || p.toks[p.i+1].text == "mortal") && p.toks[p.i+1].kind == tKeyword {
		p.expect("(")
		d := &VarDecl{Const: true}
		if t := p.advance(); t.text == "mortal" {
			fail(t.pos, "write: ask (immortal x := something); what is known about it only stays true if it cannot change")
		}
		n := p.ident()
		dc := &Declarator{Name: n.text, Pos: n.pos}
		if !p.at(":=") {
			fail(p.cur().pos, "expected ':=', found %s; this asks whether there is something: ask (immortal x := list.find())", p.cur().describe())
		}
		at := p.advance().pos
		dc.Init = p.expr()
		d.Decls = []*Declarator{dc}
		p.expect(")")
		s.Cond = &Binary{exprBase: exprBase{Pos: at}, Op: "!==", L: &Ident{exprBase: exprBase{Pos: n.pos}, Name: n.text}, R: &VoidLit{exprBase{Pos: at}}}
		out = &Block{[]Stmt{d, s}}
	} else {
		s.Cond = p.parenExpr()
	}
	s.Then = p.statement()
	if !p.elseArm() && p.accept("else") {
		s.Else = p.statement()
	}
	return out
}

// divineStmt parses
//
//	divine (x) {
//	  Num n => give n.value;     // an archetype of a spirit, with a name for it
//	  Add, Sub => { }            // several
//	  void => { }
//	  Color.red, Color.blue => { } // values, also words and numbers
//	  else => { }
//	}
//
// and makes a chain of ask and else of it.
func (p *parser) divineStmt() Stmt {
	pos := p.advance().pos
	base := exprBase{Pos: pos}
	name := " divined" + itoa(p.i)
	x := func() Expr { return &Ident{exprBase: base, Name: name} }
	out := &Block{[]Stmt{&VarDecl{Const: true, Decls: []*Declarator{{Name: name, Pos: pos, Init: p.parenExpr()}}}}}
	d := &Divine{Pos: pos, X: x()}
	p.expect("{")
	var last *If
	add := func(s Stmt) {
		if last == nil {
			out.Body = append(out.Body, s)
		} else {
			last.Else = s
		}
	}
	for !p.at("}") {
		if last != nil && last.Else != nil {
			fail(p.cur().pos, "'else' has to be the last one, because it takes all that is left")
		}
		if p.at("else") {
			p.advance()
			p.expect("=>")
			if last == nil {
				fail(p.cur().pos, "'else' cannot be the only one")
			}
			last.Else = p.statement()
			continue
		}
		s := &If{}
		var bound *token
		for {
			t := p.cur()
			next := p.toks[min(p.i+1, len(p.toks)-1)]
			var is Expr
			switch {
			case p.accept("void"):
				is = &Binary{exprBase: exprBase{Pos: t.pos}, Op: "===", L: x(), R: &VoidLit{exprBase{Pos: t.pos}}}
				d.Void = true
			case t.kind == tIdent && (next.kind == tIdent || next.kind == tPunct && (next.text == "=>" || next.text == ",")):
				p.advance()
				is = &Is{exprBase: exprBase{Pos: t.pos}, X: x(), Name: t.text, At: t.pos}
				d.Kinds = append(d.Kinds, Param{Name: t.text, Pos: t.pos})
			default:
				v := p.ternary()
				is = &Binary{exprBase: exprBase{Pos: t.pos}, Op: "===", L: x(), R: v}
				d.Values = append(d.Values, v)
			}
			if s.Cond == nil {
				s.Cond = is
			} else {
				s.Cond = &Logical{exprBase: exprBase{Pos: t.pos}, Op: "||", L: s.Cond, R: is}
			}
			if !p.accept(",") {
				break
			}
		}
		if p.cur().kind == tIdent {
			n := p.advance()
			bound = &n
		}
		p.expect("=>")
		if p.at("{") && p.toks[min(p.i+1, len(p.toks)-1)].text == "}" {
			p.i += 2
			s.Then = &Block{}
		} else {
			s.Then = p.statement()
		}
		if bound != nil {
			s.Then = &Block{[]Stmt{&VarDecl{Const: true, Decls: []*Declarator{{Name: bound.text, Pos: bound.pos, Init: x()}}}, s.Then}}
		}
		if last == nil {
			s.Divine = d
		}
		add(s)
		last = s
	}
	p.expect("}")
	if last == nil {
		fail(pos, "divine needs at least one case, such as: Circle c => { }")
	}
	if last.Else == nil {
		d.last = last
	}
	return out
}

// ---- Checks ----

// declareSpirits checks the declarations of spirits, and gives their archetypes tags.
func (c *checker) declareSpirits() {
	p := c.prog
	c.spirits, p.tags = map[Type]*Spirit{}, map[Type]int{}
	for _, s := range p.Spirits {
		if c.spirits[Type(s.Name)] != nil {
			fail(s.Pos, "spirit '%s' is already declared", s.Name)
		}
		c.notNamed(s.Name, s.Pos)
		c.spirits[Type(s.Name)] = s
		for _, o := range s.Of {
			if c.archetypes[string(o.Type)] == nil || o.Type == artifact {
				fail(o.Pos, "'%s' is not an archetype, and a spirit can only be one of several archetypes", o.Name)
			}
			if p.tags[o.Type] == 0 {
				p.kinds = append(p.kinds, string(o.Type))
				p.tags[o.Type] = len(p.kinds)
			}
		}
	}
	// Find archetypes that can be made at all: all of their fields can be, and of a spirit one is enough.
	can := map[Type]bool{}
	for changed := true; changed; {
		changed = false
		ready := func(t Type) bool { return can[t] || c.archetypes[string(t)] == nil && c.spirits[t] == nil }
		for _, r := range p.Archetypes {
			if !can[Type(r.Name)] && !slices.ContainsFunc(r.Fields, func(f Param) bool { return !ready(f.Type) }) {
				can[Type(r.Name)], changed = true, true
			}
		}
		for _, s := range p.Spirits {
			if !can[Type(s.Name)] && slices.ContainsFunc(s.Of, func(o Param) bool { return ready(o.Type) }) {
				can[Type(s.Name)], changed = true, true
			}
		}
	}
	for _, r := range p.Archetypes {
		if !can[Type(r.Name)] {
			fail(r.Pos, "archetype '%s' can never be made, because each one needs another one first; use an array: %s[], or allow that there is none: %s?", r.Name, r.Name, r.Name)
		}
	}
}

// becomes reports whether a have can be used as a want without changing it.
func (c *checker) becomes(have, want Type) bool {
	if have == want {
		return true
	}
	if want.isMaybe() {
		return have == nothing || c.becomes(have.base(), want.base())
	}
	s := c.spirits[want]
	if s == nil {
		return false
	}
	if part := c.spirits[have]; part != nil { // a spirit with fewer archetypes
		return !slices.ContainsFunc(part.Of, func(o Param) bool { return !c.becomes(o.Type, want) })
	}
	return slices.ContainsFunc(s.Of, func(o Param) bool { return o.Type == have })
}

// solid requires that a value is there.
func (c *checker) solid(pos Pos, t Type) {
	if t.isMaybe() {
		fail(pos, "%s", maybeVoid(t))
	}
}

func maybeVoid(t Type) string {
	return "this may be void: it is " + string(t) + "; first ask (x !== void), or ask (immortal x := ...), or give a fallback: ... ?? other (a mortal that changes has to be asked about as an immortal)"
}

// shared finds a field that all archetypes of a spirit have at the same place.
func (c *checker) shared(s *Spirit, e *Member) Param {
	for _, o := range s.Of {
		if c.archetypes[string(o.Type)] == nil { // it has a mistake itself; see study.go
			panic(quiet{})
		}
	}
	first := c.archetypes[string(s.Of[0].Type)]
	at := first.field(e.Name)
	for _, o := range s.Of {
		r := c.archetypes[string(o.Type)]
		i := r.field(e.Name)
		if i < 0 {
			fail(e.Pos, "%s has no field '%s', so this only works after asking what it is: divine (x) { %s y => ... }", o.Name, e.Name, s.Of[0].Name)
		}
		if r.Fields[i].Type != first.Fields[at].Type {
			fail(e.Pos, "the field '%s' is %s in %s, but %s in %s", e.Name, first.Fields[at].Type, s.Of[0].Name, r.Fields[i].Type, o.Name)
		}
		if i != at {
			fail(e.Pos, "the field '%s' has to be at the same place in all of them, but it is number %d in %s and number %d in %s", e.Name, at+1, s.Of[0].Name, i+1, o.Name)
		}
	}
	for _, o := range s.Of {
		if r := c.archetypes[string(o.Type)]; fieldSlot(r.Fields, at) != fieldSlot(first.Fields, at) {
			fail(e.Pos, "the field '%s' has to be at the same place in all of them, but what comes before it takes more room in one of %s and %s; put it first", e.Name, s.Of[0].Name, o.Name)
		}
	}
	e.Field = at
	return first.Fields[at]
}

// kind returns the archetype that a name means where s is expected. A file does not have
// to summon the archetypes of a spirit to ask for them.
func (c *checker) kind(s *Spirit, name string, pos Pos) Type {
	t := Type(c.prog.typeName(name, pos))
	if s == nil || c.becomes(t, Type(s.Name)) {
		return t
	}
	for _, o := range s.Of {
		if o.Name == name {
			return o.Type
		}
	}
	return t
}

func (c *checker) is(e *Is) Type {
	t := c.expr(e.X, "")
	s := c.spirits[t.base()]
	c.prog.study.kind(s, e)
	name := c.kind(s, e.Name, e.Pos)
	if s == nil {
		switch {
		case t.isMaybe():
			fail(e.Pos, "this is %s, so ask whether it is void: x !== void", t)
		case c.archetypes[string(name)] == nil:
			fail(e.Pos, "'%s' is not defined; for a value, use ===", e.Name)
		}
		fail(e.Pos, "this is always %s, and never something else", t)
	}
	if !c.becomes(name, Type(s.Name)) {
		var names []string
		for _, o := range s.Of {
			names = append(names, o.Name)
		}
		fail(e.Pos, "%s is one of %s, but never %s", s.Name, strings.Join(names, ", "), e.Name)
	}
	e.Kind, e.Tag = name, c.prog.tags[name]
	return Boolean
}

// compare checks === and !== where a side may be void or is a spirit.
func (c *checker) compare(op string, l, r Type, pos Pos) (Type, bool) {
	if l == nothing || r == nothing {
		t := l
		if l == nothing {
			t = r
		}
		if !t.isMaybe() {
			fail(pos, "this is always there: it is %s, not %s?", t, t)
		}
		return Boolean, true
	}
	if !l.isMaybe() && !r.isMaybe() && c.spirits[l] == nil && c.spirits[r] == nil {
		return "", false
	}
	if l.base() == String || r.base() == String {
		fail(pos, "cannot compare %s with %s; %s", l, r, maybeVoid("words?"))
	}
	if c.becomes(l, r) || c.becomes(r, l) || c.becomes(l.base(), r.base()) || c.becomes(r.base(), l.base()) {
		return Boolean, true
	}
	fail(pos, "cannot compare %s with %s", l, r)
	return "", false
}

// divined checks that a divine covers everything.
func (c *checker) divined(d *Divine) {
	t := c.expr(d.X, "")
	seen := map[string]bool{}
	var missing []string
	need := func(name string) {
		if !seen[name] {
			missing = append(missing, name)
		}
	}
	twice := func(name string, pos Pos) {
		if seen[name] {
			fail(pos, "'%s' is there twice", name)
		}
		seen[name] = true
	}
	r := c.glyphs[string(t)]
	s := c.spirits[t.base()]
	for _, k := range d.Kinds {
		if name := string(c.kind(s, k.Name, k.Pos)); name != "" { // otherwise, "is" complains
			twice(name, k.Pos)
		}
	}
	for _, v := range d.Values {
		if m, ok := v.(*Member); ok && c.glyphNamed(m.X) != nil {
			twice(m.Name, m.Pos)
		}
	}
	if s == nil && r == nil && (t != Number && t != String && !t.isMaybe()) {
		fail(d.Pos, "divine is for spirits, glyphs, numbers and words, not for %s", t)
	}
	if d.last == nil {
		return
	}
	switch {
	case s != nil:
		for _, o := range s.Of {
			need(string(o.Type))
		}
	case r != nil:
		for _, n := range r.Names {
			need(n)
		}
	default:
		if t.isMaybe() {
			fail(d.Pos, "for %s, use ask: ask (immortal x := ...) { } else { }", t)
		}
		return // nobody can list all numbers
	}
	if t.isMaybe() && !d.Void {
		missing = append(missing, "void")
	}
	if len(missing) > 0 {
		fail(d.Pos, "this divine forgets %s; add it, or: else => { }", strings.Join(missing, ", "))
	}
	reason := &StrLit{exprBase: exprBase{Pos: d.Pos}, Val: utf16.Encode([]rune("this cannot happen"))}
	d.last.Else, d.last = &Doom{reason}, nil
}

// ---- What is known ----

type facts map[*Var]Type

func (f facts) and(g facts) facts {
	if len(g) == 0 {
		return f
	}
	out := facts{}
	for v, t := range f {
		out[v] = t
	}
	for v, t := range g {
		out[v] = t
	}
	return out
}

// knowing runs fn while more is known.
func (c *checker) knowing(more facts, fn func()) {
	before := c.known
	c.known = before.and(more)
	fn()
	c.known = before
}

// steady returns the variable that e is, if it always has the same value.
func (c *checker) steady(e Expr) *Var {
	id, ok := e.(*Ident)
	if !ok || id.Var == nil {
		return nil
	}
	v := c.lookup(id.Name, id.Pos)
	if v == nil || !v.Const && (v.Global || c.changes[v.Name]) {
		return nil
	}
	return v
}

// learn returns what a condition, which has been checked, says about variables if it
// is yes, and if it is no.
func (c *checker) learn(e Expr) (yes, no facts) {
	switch e := e.(type) {
	case *Unary:
		if e.Op == "!" {
			no, yes = c.learn(e.X)
		}
	case *Logical:
		ly, ln := c.learn(e.L)
		ry, rn := c.learn(e.R)
		if e.Op == "&&" {
			yes = ly.and(ry)
		} else if e.Op == "||" {
			no = ln.and(rn)
		}
	case *Is:
		if v := c.steady(e.X); v != nil {
			yes = facts{v: e.Kind}
		}
	case *Binary:
		x := e.L
		if e.L.typ() == nothing || isVoid(e.L) {
			x = e.R
		} else if !isVoid(e.R) {
			return nil, nil
		}
		v := c.steady(x)
		if v == nil || e.Op != "===" && e.Op != "!==" {
			return nil, nil
		}
		there := facts{v: x.typ().base()}
		if e.Op == "===" {
			return nil, there
		}
		return there, nil
	}
	return yes, no
}

func isVoid(e Expr) bool { _, ok := e.(*VoidLit); return ok }

// changed lists the names that code assigns to.
func changed(body []Stmt) map[string]bool {
	out := map[string]bool{}
	var look func(n any)
	look = func(n any) {
		var target Expr
		switch n := n.(type) {
		case *Assign:
			target = n.Target
		case *Update:
			target = n.Target
		case *Call:
			for _, a := range n.Args { // functions are only parsed when they are used
				if l, ok := a.(*Lambda); ok {
					for i, t := range l.toks {
						before, after := i > 0 && l.toks[i-1].kind == tPunct && l.toks[i-1].text[0] != '.', i+1 < len(l.toks) && l.toks[i+1].kind == tPunct
						if _, assigns := assignOps[l.toks[min(i+1, len(l.toks)-1)].text]; t.kind == tIdent && (after && (assigns || l.toks[i+1].text == "++" || l.toks[i+1].text == "--") || before && (l.toks[i-1].text == "++" || l.toks[i-1].text == "--")) {
							out[t.text] = true
						}
					}
				}
			}
		}
		if id, ok := target.(*Ident); ok {
			out[id.Name] = true
		}
	}
	for _, s := range body {
		walk(s, look)
	}
	return out
}

// ---- Code ----

// makeArchetype allocates an archetype with the given number of fields.
func (g *generator) makeArchetype(t Type, fields int) {
	tag := g.tags[t]
	if tag == 0 {
		g.op("i32.const", g.fieldAt(t, fields))
		g.call("alloc")
		return
	}
	at := g.temp(Boolean)
	g.op("i32.const", g.fieldAt(t, fields)+8)
	g.call("alloc")
	g.op("local.tee", at)
	g.op("i32.const", tag)
	g.op("i32.store")
	g.op("local.get", at)
	g.op("i32.const", 8)
	g.op("i32.add")
	g.release(Boolean, at)
}

func (g *generator) is(e *Is) {
	check := func() {
		g.op("i32.const", 8)
		g.op("i32.sub")
		g.op("i32.load")
		g.op("i32.const", e.Tag)
		g.op("i32.eq")
	}
	g.expr(e.X)
	if !e.X.typ().isMaybe() {
		check()
		return
	}
	at := g.temp(Boolean)
	g.op("local.tee", at)
	g.op("if", valI32)
	g.op("local.get", at)
	check()
	g.op("else")
	g.op("i32.const", 0)
	g.op("end")
	g.release(Boolean, at)
}
