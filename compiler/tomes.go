package compiler

import (
	"slices"
	"strings"
	"unicode/utf16"
)

// Tomes: dictionaries from words or numbers to anything.
//
//	mortal ages: tome<words, number> = { "Ada": 36 };
//	ages["Alan"] = 41;
//
// A tome is an archetype with the fields below, and the rituals for it are in ready.rit.

func (t Type) isTome() bool { return strings.HasPrefix(string(t), "tome<") && t[len(t)-1] == '>' }

// entry returns the types of the keys and values of a tome.
func (t Type) entry() (key, value Type) {
	k, v, _ := strings.Cut(string(t[len("tome<"):len(t)-1]), ", ") // a key has no comma
	return Type(k), Type(v)
}

func (p *Program) tome(key, value Type) Type {
	t := Type("tome<" + string(key) + ", " + string(value) + ">")
	if !isMarked(t) && !slices.ContainsFunc(p.Archetypes, func(r *Archetype) bool { return r.Name == string(t) }) {
		p.Archetypes = append(p.Archetypes, &Archetype{Name: string(t), Fields: []Param{{Name: "keys", Type: key + "[]"}, {Name: "values", Type: value + "[]"}, {Name: "slots", Type: "number[]"}}})
	}
	return t
}

// tomeType parses what follows "tome".
func (p *parser) tomeType() Type {
	p.expect("<")
	at := p.cur()
	key := p.valueType()
	if key != Number && key != String && !isMarked(key) {
		fail(at.pos, "the keys of a tome are words or numbers, not %s", key)
	}
	p.expect(",")
	value := p.valueType()
	if t := p.cur(); t.kind != tPunct || strings.Trim(t.text, ">") != "" {
		p.expect(">")
	}
	if p.angles++; p.angles == len(p.cur().text) { // >> closes two
		p.angles = 0
		p.advance()
	}
	return p.prog.tome(key, value)
}

// tomeLit parses { "a": 1, [key]: 2 } as a call of $tome with all keys and values.
func (p *parser) tomeLit(base exprBase) Expr {
	e := &Call{exprBase: base, Callee: &Ident{exprBase: base, Name: " tome"}}
	for !p.at("}") {
		t := p.cur()
		var key Expr
		switch {
		case p.accept("["):
			key = p.expr()
			p.expect("]")
		case t.kind == tString || t.kind == tNumber:
			key = p.primary()
		default:
			fail(t.pos, `the keys of a tome look like this: { "gold": 3, 7: 4, [name]: 5 }; for an archetype, use evoke`)
		}
		p.expect(":")
		e.Args = append(e.Args, key, p.expr())
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	return e
}

func (c *checker) tomeLit(e *Call, hint Type) Type {
	if !hint.isTome() {
		if len(e.Args) == 0 {
			fail(e.Pos, "say what this tome holds, like this: mortal ages: tome<words, number> = {}")
		}
		key, value := c.expr(e.Args[0], ""), c.expr(e.Args[1], "")
		if key != Number && key != String {
			fail(e.Args[0].position(), "the keys of a tome are words or numbers, not %s", key)
		}
		hint = c.prog.tome(key, value)
		c.adopt()
	} else if len(e.Args) > 0 {
		key, value := hint.entry()
		c.need(e.Args[0], key)
		c.need(e.Args[1], value)
	}
	key, value := hint.entry()
	lit := &ArchetypeLit{exprBase: exprBase{Pos: e.Pos, T: hint}, Name: string(hint)}
	for i, f := range c.fields[hint] {
		lit.Fields = append(lit.Fields, &FieldInit{Name: f.Name, Pos: e.Pos, Index: i, Value: &ArrayLit{exprBase: exprBase{Pos: e.Pos, T: f.Type}}})
	}
	v := c.hidden(hint)
	e.Flow = &Flow{Body: []Stmt{setTo(v, lit)}, Out: useVar(v)}
	for i := 0; i < len(e.Args); i += 2 {
		if i > 0 {
			c.need(e.Args[i], key)
			c.need(e.Args[i+1], value)
		}
		e.Flow.Body = append(e.Flow.Body, &ExprStmt{c.ask("$put", e.Pos, useVar(v), e.Args[i], e.Args[i+1])})
	}
	return hint
}

// ask makes a call of a ready-made ritual, whose arguments have been checked.
func (c *checker) ask(name string, pos Pos, args ...Expr) *Call {
	e := &Call{exprBase: exprBase{Pos: pos}, Callee: &Ident{exprBase: exprBase{Pos: pos}, Name: name}, Args: args}
	e.T = c.templated(e, c.readyMade(name), len(args))
	return e
}

// onVision makes a method of a vision a call of a ready-made ritual.
func (c *checker) onVision(e *Call, m *Member, name string) Type {
	call := c.ask(name, e.Pos, append([]Expr{m.X}, e.Args...)...)
	call.Callee = &Ident{exprBase: exprBase{Pos: m.Pos}, Name: m.Name}
	e.Callee, e.Args, e.Fn = call.Callee, call.Args, call.Fn
	return call.T
}

// blendings are the ways to put a color on another one, in the order of $blend in ready.rit.
var blendings = []string{"cover", "add", "multiply", "lighten"}

// visionMethods has what the methods of a vision take. Those that draw may also take one of
// the blendings.
var visionMethods = map[string][]Type{
	"dot": {"float2", Number, "float4"}, "line": {"float2", "float2", Number, "float4"},
	"circle": {"float2", Number, "float4", Number}, "rectangle": {"float2", "float2", "float4", Number},
	"stamp": {vision, "float2", "float2"}, "text": {"float2", Number, String, "float4"},
	"at": {Number, Number}, "textWide": {String, Number},
}

// drawing checks a method of a vision that draws something or looks at it.
func (c *checker) drawing(e *Call, m *Member) Type {
	name := m.Name
	want := visionMethods[name]
	if name == "at" || name == "textWide" {
		c.args(e, want...)
		return c.onVision(e, m, "$"+name)
	}
	how := 0
	if name == "dot" {
		how = 1
	}
	if n := len(e.Args); n > 0 {
		if s, ok := e.Args[n-1].(*StrLit); ok {
			text := string(utf16.Decode(s.Val))
			if how = slices.Index(blendings, text); how < 0 {
				fail(s.Pos, `'%s' is not a way to blend; there are "cover", "add", "multiply" and "lighten"`, text)
			}
			e.Args = e.Args[:n-1]
		}
	}
	edged := name == "circle" || name == "rectangle" // with a width, only along the edge
	c.argRange(e, len(want)-b2i(edged), want...)
	if edged && len(e.Args) < len(want) {
		e.Args = append(e.Args, numLit(0))
	}
	if how == 1 && name != "stamp" && name != "text" { // chants on the card can do this
		if name != "dot" {
			name += "Add"
		}
		return c.onVision(e, m, "$"+name)
	}
	if name == "dot" {
		name = "dotBy"
	}
	e.Args = append(e.Args, numLit(float64(how)))
	return c.onVision(e, m, "$"+name)
}

func (c *checker) tomeKey(d, key Expr, more []Expr) {
	k, _ := d.typ().entry()
	if len(more) > 0 {
		fail(more[0].position(), "a tome has only one key")
	}
	if c.expr(key, k) != k {
		fail(key.position(), "the keys of this tome are %s, not %s", k, key.typ())
	}
}

// tomeCall checks a method.
func (c *checker) tomeCall(e *Call, m *Member) Type {
	d, name := m.X, m.Name
	sizes := map[string]int{"has": 1, "get": 2, "drop": 1, "keys": 0, "values": 0}
	n, ok := sizes[name]
	if !ok {
		fail(e.Pos, "a tome has no method '%s', only has(key), get(key, fallback), drop(key), keys() and values()", name)
	}
	if len(e.Args) != n {
		fail(e.Pos, "%s() takes %d argument(s), got %d", name, n, len(e.Args))
	}
	if n > 0 {
		c.tomeKey(d, e.Args[0], nil)
	}
	if n > 1 {
		_, value := d.typ().entry()
		c.need(e.Args[1], value)
	}
	call := c.ask("$tome_"+name, e.Pos, append([]Expr{d}, e.Args...)...)
	e.Flow = &Flow{Out: call}
	e.From = call.From
	return call.T
}

// tomeChange checks what changes an entry in place: d[key] += 1 and d[key]++. It returns
// the place of the entry to use instead.
func (c *checker) tomeChange(x *Index) (before []Stmt, place *Index) {
	d := c.hidden(x.X.typ())
	c.tomeKey(x.X, x.I, x.More)
	return []Stmt{setTo(d, x.X)}, &Index{exprBase: exprBase{Pos: x.Pos},
		X: done(&Member{exprBase: exprBase{Pos: x.Pos, T: c.fields[d.Type][1].Type}, X: useVar(d), Name: "values", Glyph: -1, Field: 1}),
		I: done(c.ask("$place", x.Pos, useVar(d), x.I))}
}

// tomeTarget returns the index expression if e is an entry of a tome. Then its tome
// has been checked.
func (c *checker) tomeTarget(e Expr) *Index {
	x, ok := e.(*Index)
	if !ok {
		return nil
	}
	if id, ok := x.X.(*Ident); ok && c.lookup(id.Name, id.Pos) == nil { // float[3], or an error for later
		return nil
	}
	t := c.expr(x.X, "")
	done(x.X)
	if !t.isTome() {
		return nil
	}
	return x
}

// chantTome checks chant (immortal key, value := tome) { }
func (c *checker) chantTome(s *ForOf) {
	t := s.X.typ()
	if s.Index == nil {
		fail(s.Decl.Pos, "a tome has keys and values: chant (immortal key, value := tome), or chant over keys() or values()")
	}
	d, i := c.hidden(t), c.hidden(Number)
	key, value := t.entry()
	c.push()
	defer c.pop()
	field := func(n int) Expr {
		return &Member{exprBase: exprBase{T: c.fields[t][n].Type}, X: useVar(d), Name: c.fields[t][n].Name, Glyph: -1, Field: n}
	}
	entry := func(n int, t Type) Expr {
		x := &Index{X: field(n), I: useVar(i)}
		x.T = x.readFrom(t)
		return x
	}
	loop := &ForOf{X: field(0), Decl: &Declarator{Name: " ", Var: c.hidden(key)}, Index: &Declarator{Name: " ", Var: i}}
	loop.outer = len(c.fn.locals)
	k, kv := c.param(s.Index, key, useVar(loop.Decl.Var))
	v, vv := c.param(s.Decl, value, entry(1, value))
	kv.Const, vv.Const = s.Cons, s.Cons
	c.loopBody(s.Body)
	loop.Body = &Block{[]Stmt{k, v, s.Body}}
	s.As = &Block{[]Stmt{setTo(d, s.X), loop}}
}

// holdsTome reports whether a t has something in it that only exists in Ritual: a
// tome, a spirit or something that may be void.
func holdsTome(t Type, fields map[Type][]Param, seen map[Type]bool) bool {
	return confined(t, fields, seen) != ""
}

// confined returns the first such type in a t, or "".
func confined(t Type, fields map[Type][]Param, seen map[Type]bool) Type {
	for t.isArray() || t.isGrid() {
		t = t.elem()
	}
	if t.isTome() || t.isMaybe() {
		return t
	}
	if seen[t] {
		return ""
	}
	seen[t] = true
	for _, f := range fields[t] {
		if in := confined(f.Type, fields, seen); in != "" {
			return in
		}
	}
	return ""
}

// noTomes requires that a value that leaves the program has no tomes.
func (c *checker) noTomes(t Type, pos Pos, where string) {
	if in := confined(t, c.fields, map[Type]bool{}); in != "" {
		if in.isTome() {
			fail(pos, "a tome cannot %s yet; use its keys() and values()", where)
		}
		fail(pos, "%s cannot %s yet, because it is or has a spirit or something that may be void", t, where)
	}
}

// sorted checks list.sort() and list.sort(x => key), where the list has been checked.
func (c *checker) sorted(e *Call, list Expr) Type {
	t := list.typ()
	if len(e.Args) > 1 {
		fail(e.Pos, "sort() takes at most a function that gives the number or words to sort by: people.sort(p => p.age)")
	}
	from := c.hidden(t)
	flow := &Flow{Body: []Stmt{setTo(from, list)}}
	keys := useVar(from)
	if len(e.Args) == 1 {
		if l, ok := e.Args[0].(*Lambda); ok && len(l.Params) == 2 {
			fail(l.Pos, "the function for sort() gets one element and gives what to sort by: sort(x => -x)")
		}
		keys = &Call{exprBase: exprBase{Pos: e.Pos}, Callee: &Member{exprBase: exprBase{Pos: e.Pos}, X: done(useVar(from)), Name: "map", Glyph: -1, Field: -1}, Args: e.Args}
		c.expr(keys, "")
	}
	if k := keys.typ().elem().num(); k != Number && k != String {
		fail(e.Pos, "sort() needs a number or words to sort %s by: sort(x => x.name)", t.elem())
	}
	flow.Out = c.ask("$sort", e.Pos, useVar(from), keys)
	e.Flow = flow
	return t
}
