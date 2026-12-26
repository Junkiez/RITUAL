package compiler

import (
	_ "embed"
	"slices"
	"strings"
)

// Rituals for any type: ritual momentum<T>(net: T, g: T) { }
//
// They are compiled again for each type that they are called with, so they are as
// fast as others, and what they do is checked for that type.
//
// The ready-made rituals in ready.rit work the same way, also those without a <T>.
// So a program only has those that it uses, and its own come first.

type template struct {
	name   token
	toks   []token
	start  int // index of the token after the name and <T>
	names  []string
	sketch *Func // its signature, with marks for the types
	ready  bool
	made   map[string]*Func
}

//go:embed ready.rit
var readySource string

// mark stands for an unknown type in a sketch.
func mark(name string) Type { return Type("$" + name + "$") }

func isMarked(t Type) bool {
	return strings.Contains(string(t), "$") && strings.Count(string(t), "$") > 1
}

// typeNames parses the optional <T, U> of a declaration.
func (p *parser) typeNames() []string {
	var names []string
	if !p.accept("<") {
		return nil
	}
	for {
		n := p.ident()
		if slices.Contains(names, n.text) {
			fail(n.pos, "'%s' is there twice", n.text)
		}
		if Type(n.text).isSmall() || Type(n.text).isFixed() || typeAliases[n.text] != "" || n.text == "number" || n.text == "words" || n.text == "thuth" || p.prog.typeName(n.text, n.pos) != "" {
			fail(n.pos, "'%s' is a type already; for any type, use a new name such as T", n.text)
		}
		names = append(names, n.text)
		if !p.accept(",") {
			break
		}
	}
	p.expect(">")
	return names
}

// template keeps a ritual for any type until it is called. For now, only its syntax is checked.
func (p *parser) template(name token, names []string, ready bool) {
	tm := &template{name: name, toks: p.toks, start: p.i, names: names, ready: ready, made: map[string]*Func{}}
	types := map[string]Type{}
	for _, n := range names {
		types[n] = mark(n)
	}
	tm.sketch = p.instance(tm, types)
	for _, n := range names {
		if !slices.ContainsFunc(tm.sketch.Params, func(prm Param) bool { return strings.Contains(string(prm.Type), string(mark(n))) }) {
			fail(name.pos, "'%s' has to be in the type of a parameter, because that decides what it is", n)
		}
	}
	key := p.prog.key(name.text, name.pos)
	if len(p.prog.templates[key]) > 0 && !ready {
		fail(name.pos, "ritual '%s' is already declared", name.text)
	}
	p.prog.templates[key] = append(p.prog.templates[key], tm)
}

// instance parses a ritual for any type, with the given ones.
func (p *parser) instance(tm *template, types map[string]Type) *Func {
	outer := p.types
	p.types = types
	f := &Func{Name: tm.name.text, Pos: tm.name.pos, Result: Void}
	f.Params = p.params()
	if p.accept(":") {
		f.Result = p.typeName()
		f.explicitResult = true
	}
	f.Falters = p.falters()
	p.body(f)
	p.types = outer
	return f
}

// fits finds the types for which a parameter of type want gets a have.
func (c *checker) fits(want, have Type, types map[string]Type) bool {
	if want.isMaybe() && !have.isMaybe() {
		return c.fits(want.base(), have, types)
	}
	if want.isMaybe() && have == nothing {
		return true
	}
	w, h := string(want), string(have)
	if strings.HasPrefix(w, "tome<") && strings.HasPrefix(h, "tome<") && w[len(w)-1] == '>' && h[len(h)-1] == '>' {
		wk, wv := want.entry()
		hk, hv := have.entry()
		return c.fits(wk, hk, types) && c.fits(wv, hv, types)
	}
	before, rest, marked := strings.Cut(w, "$")
	if !marked {
		return c.becomes(have, want) || want.num() == have.num()
	}
	name, after, _ := strings.Cut(rest, "$")
	if len(h) <= len(before)+len(after) || !strings.HasPrefix(h, before) || !strings.HasSuffix(h, after) {
		return false
	}
	t := Type(h[len(before) : len(h)-len(after)])
	if known := types[name]; known != "" {
		return c.becomes(t, known) || known.num() == t
	}
	types[name] = t
	return true
}

// fill replaces the marks that are known.
func fill(t Type, types map[string]Type) Type {
	for n, u := range types {
		t = Type(strings.ReplaceAll(string(t), string(mark(n)), string(u)))
	}
	return t
}

// templated checks a call of a ritual for any type. The first "checked" arguments
// have been checked already.
func (c *checker) templated(e *Call, list []*template, checked int) Type {
	name := list[0].name.text
	sizes := slices.ContainsFunc(list, func(tm *template) bool { return len(tm.sketch.Params) == len(e.Args) })
	if !sizes {
		fail(e.Pos, "wrong number of arguments for %s(): expected %d, got %d", name, len(list[0].sketch.Params), len(e.Args))
	}
	list = slices.DeleteFunc(slices.Clone(list), func(tm *template) bool { return len(tm.sketch.Params) != len(e.Args) })
	types := map[string]Type{}
	for i, a := range e.Args {
		want := list[0].sketch.Params[i].Type
		if i >= checked {
			hint := fill(want, types)
			if isMarked(hint) {
				hint = ""
				if want == mark(strings.Trim(string(want), "$")) && ofNumbers(a) {
					hint = literal(a) // a vector or matrix, as it is for operators
				}
			}
			c.expr(a, hint)
		}
		list = slices.DeleteFunc(list, func(tm *template) bool {
			found := map[string]Type{}
			for n, t := range types {
				found[n] = t
			}
			return !c.fits(tm.sketch.Params[i].Type, a.typ(), found)
		})
		if len(list) == 0 {
			if known := fill(want, types); !isMarked(known) {
				fail(a.position(), "%s() needs %s here, got %s", name, known, a.typ())
			}
			fail(a.position(), "%s() cannot work with %s here", name, a.typ())
		}
		c.fits(list[0].sketch.Params[i].Type, a.typ(), types)
	}
	tm := list[0]
	f := c.made(tm, types, e.Pos)
	for i, a := range e.Args {
		c.want(a, f.Params[i].Type)
	}
	e.Fn = f
	if f.Falters != "" {
		c.mayFalter(e.Pos, f.Falters, "'"+f.Name+"'")
	}
	return e.readFrom(f.Result)
}

// ofNumbers reports whether a list starts with a number, such as [[1, 2]].
func ofNumbers(e Expr) bool {
	for {
		switch x := e.(type) {
		case *ArrayLit:
			if len(x.Elems) == 0 {
				return false
			}
			e = x.Elems[0]
		case *NumLit:
			return true
		default:
			return false
		}
	}
}

const mostMade = 2000

// made returns the ritual for these types. A new one is checked later, with all others.
func (c *checker) made(tm *template, types map[string]Type, pos Pos) *Func {
	key := ""
	for _, n := range tm.names {
		key += string(types[n]) + "; "
	}
	if f := tm.made[key]; f != nil {
		return f
	}
	if c.instances++; c.instances > mostMade {
		fail(pos, "'%s' needs itself for more and more types", tm.name.text)
	}
	p := &parser{toks: tm.toks, i: tm.start, prog: c.prog, fn: c.prog.Main}
	f := p.instance(tm, types)
	if f.charm = "in " + strings.TrimPrefix(tm.name.text, "$") + "()"; len(tm.names) > 0 {
		f.charm = "in ritual '" + tm.name.text + "' for " + strings.TrimSuffix(key, "; ")
	}
	if tm.ready {
		f.charmPos = &pos
	}
	tm.made[key] = f
	c.prog.Funcs = append(c.prog.Funcs, f)
	c.adopt()
	return f
}

// adopt notes the tomes that came up on the way.
func (c *checker) adopt() {
	for _, r := range c.prog.Archetypes {
		if c.archetypes[r.Name] == nil {
			c.archetypes[r.Name] = r
			c.fields[Type(r.Name)] = r.Fields
		}
	}
}

// templates returns the program's own rituals for any type with a name.
func (c *checker) templates(name string, pos Pos) []*template {
	return c.prog.templates[c.prog.key(name, pos)]
}

// readyMade returns the ready-made rituals with a name.
func (c *checker) readyMade(name string) []*template {
	p := c.prog
	if p.ready == 0 {
		p.ready = len(p.files)
		f := &sourceFile{path: "(ready-made)", types: map[string]Type{}, declared: map[string]bool{}, links: map[string]link{}, summons: map[int]summons{}, parsed: true}
		p.files = append(p.files, f)
		f.toks = tokenize(readySource, p.ready)
		p.study.text(p.ready, readySource)
		(&parser{toks: f.toks, prog: p, fn: p.Main}).file()
	}
	return p.templates[name+"\x00"+itoa(p.ready)]
}

// has reports whether the program itself has something with this name.
func (c *checker) has(name string, pos Pos) bool {
	return c.lookup(name, pos) != nil || c.funcs[c.prog.key(name, pos)] != nil || c.templates(name, pos) != nil
}
