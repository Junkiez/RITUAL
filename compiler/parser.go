package compiler

import (
	"slices"
	"strings"
	"unicode/utf16"
)

type parser struct {
	toks []token
	i    int
	prog *Program
	fn   *Func // function being parsed

	inEnchantment bool // parsing its parameters, where "falters" is a type
	revealing     bool // the declaration after "reveal"

	types  map[string]Type // what the names in <T> stand for
	angles int             // how much of a >> has been used
}

func newProgram() *Program {
	return &Program{Main: &Func{Name: "$main", Pos: Pos{Line: 1, Col: 1}, Result: Void}, Enchantments: map[string]*Enchantment{}, Wards: map[string]*Func{}, templates: map[string][]*template{}}
}

// file parses the declarations and statements of one file.
func (p *parser) file() {
	main := p.fn
	var charms []charm
	declaration := func() {
		charms = nil
		if !p.atGPU() {
			charms = p.charms()
		}
		if len(charms) > 0 && (!p.at("ritual") && !p.at("archetype") && !p.at("reveal") && !p.at("summon") && !p.at("sigil") || p.revealCall()) {
			fail(charms[0].pos, onlyThose)
		}
		first := len(p.prog.Funcs)
		p.revealing = false
		if p.at("reveal") && !p.revealCall() {
			reveal := p.advance()
			p.revealing = true
			if len(charms) > 0 && !p.at("ritual") && !p.at("archetype") {
				fail(charms[0].pos, onlyThose)
			}
			if p.at("relic") {
				fail(p.cur().pos, "'relic' is spelled 'archetype' in ritual")
			}
			if p.at("sigil") {
				fail(reveal.pos, "a sigil needs no 'reveal': it comes along with its archetype")
			}
			if !slices.ContainsFunc([]string{"ritual", "archetype", "spirit", "glyph", "runes", "enchantment", "ward", "mortal", "immortal"}, p.at) {
				fail(reveal.pos, "'reveal' goes in front of a declaration, such as: reveal ritual f() { }")
			}
		}
		switch {
		case p.at("glyph"):
			p.glyphDecl()
		case p.at("runes"):
			p.runes(p.revealing)
		case p.at("archetype"):
			p.archetypeDecl()
			p.prog.Archetypes[len(p.prog.Archetypes)-1].charms = charms
			return
		case p.at("spirit"):
			p.spiritDecl()
		case p.at("enchantment"):
			p.enchantmentDecl()
		case p.at("ward"):
			p.wardDecl()
		case p.at("curse"):
			main.Body = append(main.Body, p.curse())
		case p.at("ritual"):
			p.function(p.revealing, false, false)
		case p.at("sigil"):
			p.sigilDecl()
		case p.accept("summon"):
			if s, ok := p.prog.files[p.cur().pos.File].summons[p.i]; ok { // is known already
				if len(charms) > 0 {
					fail(charms[0].pos, onlyThose)
				}
				p.i = s.end
				return
			}
			if p.prog.study != nil && p.at("{") { // its mistake is known
				panic(quiet{})
			}
			p.function(false, true, p.accept("distant"))
		default:
			s := p.statement()
			if v, ok := s.(*VarDecl); ok {
				for _, d := range v.Decls {
					p.declare(token{text: d.Name, pos: d.Pos})
				}
			}
			main.Body = append(main.Body, s)
		}
		if len(charms) > 0 {
			if first == len(p.prog.Funcs) {
				fail(charms[0].pos, "a ritual for any type cannot be enchanted or warded yet")
			}
			p.prog.Funcs[first].enchant(charms)
		}
	}
	for p.cur().kind != tEOF {
		start := p.i
		p.prog.study.next()
		p.attempt(false, declaration)
		p.outline(start)
	}
}

func (p *parser) cur() token { return p.toks[p.i] }

func (p *parser) advance() token {
	t := p.toks[p.i]
	if t.kind != tEOF {
		p.i++
	}
	return t
}

// at reports whether the current token is the given keyword or punctuator.
func (p *parser) at(text string) bool {
	t := p.cur()
	return (t.kind == tPunct || t.kind == tKeyword) && t.text == text
}

// revealCall reports whether reveal(json, text) comes next, rather than a declaration.
func (p *parser) revealCall() bool {
	if !p.at("reveal") {
		return false
	}
	next := p.toks[p.i+1]
	return next.kind == tPunct && next.text == "("
}

// elseArm reports whether "else =>" comes next: that belongs to the divine around an ask, not to the ask.
func (p *parser) elseArm() bool {
	return p.at("else") && p.toks[p.i+1].kind == tPunct && p.toks[p.i+1].text == "=>"
}

func (p *parser) accept(text string) bool {
	if p.at(text) {
		p.i++
		return true
	}
	return false
}

func (p *parser) expect(text string) token {
	if !p.at(text) {
		fail(p.cur().pos, "expected '%s', found %s", text, p.cur().describe())
	}
	return p.advance()
}

func (p *parser) ident() token {
	if p.cur().kind != tIdent {
		fail(p.cur().pos, "expected a name, found %s", p.cur().describe())
	}
	return p.advance()
}

// semicolon implements automatic semicolon insertion.
func (p *parser) semicolon() {
	if p.at(":=") {
		fail(p.cur().pos, "':=' only works in chant (immortal x := list); write: immortal x = 1")
	}
	if p.accept(";") || p.at("}") || p.cur().kind == tEOF || p.cur().nl {
		return
	}
	fail(p.cur().pos, "expected ';', found %s", p.cur().describe())
}

func (p *parser) typeName() Type {
	t := p.advance()
	typ := Type(t.text)
	p.prog.study.typeName(p, t)
	if t.kind == tKeyword && t.text == "void" {
		return Void
	}
	if t.kind == tKeyword && t.text == "falters" && p.inEnchantment {
		return "falters"
	}
	if t.text == artifact {
		p.prog.useArtifact()
	}
	p.prog.useReady(t.text, t.pos)
	alias, named := typeAliases[t.text], Type(p.prog.typeName(t.text, t.pos))
	if u := p.types[t.text]; u != "" && t.kind == tIdent {
		named = u
	} else if t.text == "tome" && t.kind == tIdent && named == "" {
		if !p.at("<") {
			fail(t.pos, "a tome needs the types of its keys and values: tome<words, number>")
		}
		named = p.tomeType()
	}
	if t.kind != tIdent || typ != Number && typ != Boolean && typ != String && !typ.isSmall() && !typ.isFixed() && alias == "" && named == "" {
		if now := renamed[t.text]; now != "" {
			fail(t.pos, "'%s' is spelled '%s' in ritual", t.text, now)
		}
		fail(t.pos, "expected a type (number, thuth, words, int, float, half, byte, tiny, vector, matrix, float3, float4x4, artifact, vision, packed, the name of an archetype or a glyph, or an array of those), found %s", t.describe())
	}
	if named != "" {
		typ = named
	} else if alias != "" {
		typ = alias
	}
	for p.at("[") || p.at("?") {
		if p.at("?") {
			if typ.num() == Number || typ.isFixed() || typ == Boolean || p.prog.glyphNames[typ] || typ.isMaybe() {
				fail(p.cur().pos, "%s? does not work: only words, arrays, archetypes, spirits and tomes can be void", typ)
			}
			p.advance()
			typ += "?"
			continue
		}
		pos, commas := p.advance().pos, 0
		for p.accept(",") {
			commas++
		}
		p.expect("]")
		if commas > 0 && !typ.isSmall() && !isMarked(typ) {
			fail(pos, "only float, half, byte and tiny come in more directions, such as float[,]")
		}
		if commas >= maxRank {
			fail(pos, "there are at most %d directions", maxRank)
		}
		typ = gridOf(typ, 1+commas)
	}
	return typ
}

func (p *parser) valueType() Type {
	pos := p.cur().pos
	t := p.typeName()
	if t == Void {
		fail(pos, "'void' is only allowed as the result of a ritual")
	}
	return t
}

// ---- Enchantments and wards ----

const onlyThose = "only a ritual or an archetype can be enchanted or warded"

// enchant keeps the charms of a ritual, except for @relic, which only marks it.
func (f *Func) enchant(charms []charm) {
	for _, c := range charms {
		if c.name != "relic" {
			f.charms = append(f.charms, c)
			continue
		}
		if f.relic != nil {
			fail(c.pos, "%s is a relic already", f.title())
		}
		advice := ""
		if len(c.args) > 0 {
			text, ok := c.args[0].(*StrLit)
			if !ok || len(c.args) > 1 {
				fail(c.pos, "@relic is used like this: @relic, or @relic(\"use another ritual\")")
			}
			advice = string(utf16.Decode(text.Val))
		}
		f.relic = &advice
	}
}

// charms parses any number of: @name or @name(args)
func (p *parser) charms() []charm {
	var out []charm
	for p.at("@") {
		c := charm{pos: p.advance().pos}
		if p.accept("relic") {
			c.name = "relic"
			p.prog.study.charm(p.prog, p.toks[p.i-1])
		} else {
			name := p.ident()
			c.name = name.text
			p.prog.study.charm(p.prog, name)
		}
		if p.accept("(") {
			c.args = p.list(")")
		}
		out = append(out, c)
	}
	return out
}

// charmHead parses what enchantments and wards share: the name and the
// parameters, which may be left out.
func (p *parser) charmHead() (token, []Param) {
	p.advance()
	name := p.ident()
	p.declare(name)
	if key := p.prog.key(name.text, name.pos); p.prog.Enchantments[key] != nil || p.prog.Wards[key] != nil {
		fail(name.pos, "enchantment or ward '%s' is already declared", name.text)
	}
	if p.at("(") {
		return name, p.params()
	}
	return name, nil
}

func (p *parser) enchantmentDecl() {
	p.inEnchantment = true
	name, params := p.charmHead()
	p.inEnchantment = false
	p.prog.Enchantments[p.prog.key(name.text, name.pos)] = &Enchantment{Name: name.text, Params: params, toks: p.toks, body: p.i}
	// The body has no types until it is used. For now, only check its syntax.
	p.body(&Func{Name: name.text, inner: &Func{}, explicitResult: true})
}

func (p *parser) wardDecl() {
	name, params := p.charmHead()
	f := &Func{Name: name.text, Pos: name.pos, Params: params, Result: Void, explicitResult: true, hidden: true, kind: "ward"}
	f.Falters = p.falters()
	p.prog.Wards[p.prog.key(name.text, name.pos)] = f
	p.body(f)
	p.prog.Funcs = append(p.prog.Funcs, f)
}

// curse parses: curse (condition) { }
func (p *parser) curse() *Curse {
	pos := p.advance().pos
	if p.cur().kind == tIdent {
		fail(pos, "a curse needs a condition: curse (souls > 13) { }; to guard a ritual, use ward")
	}
	cu := &Curse{Cond: p.parenExpr()}
	cu.Fn = &Func{Name: "$curse", Pos: pos, Result: Void, explicitResult: true, hidden: true, kind: "curse"}
	outer := p.fn
	p.fn = cu.Fn
	cu.Fn.Body = []Stmt{p.statement()}
	p.fn = outer
	p.prog.Funcs = append(p.prog.Funcs, cu.Fn)
	p.prog.Curses = append(p.prog.Curses, cu)
	return cu
}

// body parses a block as the body of f.
func (p *parser) body(f *Func) {
	outer := p.fn
	p.fn = f
	f.Body = p.block()
	p.fn = outer
}

// weave wraps every ritual that has charms: each charm becomes a function with
// the same signature, and the outermost one takes over the name.
func (prog *Program) weave() {
	p := &parser{prog: prog, fn: prog.Main}
	for _, r := range p.prog.Archetypes {
		p.enchantArchetype(r)
	}
	for i, f := range p.prog.Funcs { // the wrapped ones, appended on the way, have no charms left
		inner := f
		for j := len(f.charms) - 1; j >= 0; j-- {
			w := inner
			if !p.prog.try(func() { w = p.wrap(f, inner, f.charms[j]) }) {
				continue
			}
			p.prog.Funcs = append(p.prog.Funcs, inner)
			inner.hidden = true
			inner = w
		}
		if inner != f {
			inner.Exported, f.Exported = f.Exported, false
			p.prog.Funcs[i] = inner
			for _, r := range p.prog.Archetypes {
				if r.maker == f {
					r.maker = inner
				}
			}
		}
	}
}

func (p *parser) wrap(f, inner *Func, c charm) *Func {
	w := &Func{Name: f.Name, Pos: f.Pos, Params: f.Params, Result: f.Result, Falters: f.Falters, explicitResult: true, inner: inner, relic: f.relic, op: f.op, kind: f.kind, hidden: f.kind == "archetype"}
	base := exprBase{Pos: c.pos}
	if ward := p.prog.Wards[p.prog.key(c.name, c.pos)]; ward != nil {
		if len(c.args) > 0 {
			fail(c.pos, "ward '%s' takes no values; it sees the parameters of the ritual", c.name)
		}
		if ward.Falters != "" && ward.Falters != f.Falters {
			fail(c.pos, "ward '%s' falters with %s, so ritual '%s' has to say that too: ritual %s(...) falters %s", c.name, ward.Falters, f.Name, f.Name, ward.Falters)
		}
		call := &Pass{exprBase: base, Fn: ward}
		for _, want := range ward.Params {
			name := want.Name
			if f.kind == "archetype" { // see charms.go
				name = "#" + name
			}
			i := slices.IndexFunc(f.Params, func(have Param) bool { return have.Name == name })
			if i < 0 {
				fail(c.pos, "ward '%s' needs a parameter named '%s', which ritual '%s' does not have", c.name, want.Name, f.Name)
			}
			if have := f.Params[i].Type; have != want.Type {
				fail(c.pos, "ward '%s' needs '%s' to be %s, but in ritual '%s' it is %s", c.name, want.Name, want.Type, f.Name, have)
			}
			call.Args = append(call.Args, i)
		}
		w.Body = []Stmt{&ExprStmt{call}, &Return{c.pos, w.passAll(c.pos)}}
		return w
	}
	e := p.prog.Enchantments[p.prog.key(c.name, c.pos)]
	if e == nil {
		e = readyMade(c)
	}
	if e == nil {
		fail(c.pos, "no enchantment or ward is named '%s'", c.name)
	}
	if len(c.args) != len(e.Params) {
		fail(c.pos, "enchantment '%s' needs %d value(s), got %d", e.Name, len(e.Params), len(c.args))
	}
	w.charm = "in enchantment '" + e.Name + "' on " + f.title()
	if e.ready {
		w.charmPos = &c.pos
	}
	toks, end := p.toks, p.i
	p.toks, p.i = e.toks, e.body
	p.body(w)
	p.toks, p.i = toks, end
	var given []Stmt
	for i, prm := range e.Params {
		if prm.Type == "falters" {
			if f.Falters == "" {
				fail(c.pos, "enchantment '%s' needs a ritual that falters", e.Name)
			}
			prm.Type = f.Falters
		}
		arg := &CharmArg{exprBase{Pos: c.args[i].position()}, c.args[i]}
		given = append(given, &VarDecl{false, []*Declarator{{Name: prm.Name, Pos: prm.Pos, Type: prm.Type, Init: arg}}})
	}
	w.Body = append(given, w.Body...)
	return w
}

// passAll returns a call of the wrapped function with all arguments.
func (f *Func) passAll(pos Pos) *Pass {
	call := &Pass{exprBase: exprBase{Pos: pos}, Fn: f.inner}
	for i := range f.Params {
		call.Args = append(call.Args, i)
	}
	return call
}

// checkTypeName rejects names that already mean something, here or in the typings.
func checkTypeName(name token, what string) {
	switch name.text {
	case "number", "thuth", "words", "string", "boolean", "String", "Number", "Math", "JSON", "TOML", "CSV", "console",
		"any", "unknown", "never", "object", "symbol", "bigint", "undefined", "float2", "float3", "float4", "float4x4":
		fail(name.pos, "%s cannot be named '%s'", what, name.text)
	}
}

// property parses a name after a dot or in an archetype, where keywords are fine: Math.sign
func (p *parser) property() token {
	name := p.advance()
	if name.kind != tIdent && name.kind != tKeyword {
		fail(name.pos, "expected a name, found %s", name.describe())
	}
	return name
}

// archetypeDecl parses: archetype Name { field: type, other: type }
func (p *parser) archetypeDecl() {
	p.advance()
	name := p.ident()
	checkTypeName(name, "an archetype")
	p.declare(name)
	r := &Archetype{Name: p.prog.typeName(name.text, name.pos), Pos: name.pos}
	p.expect("{")
	for !p.at("}") {
		n := p.property()
		if r.field(n.text) >= 0 {
			fail(n.pos, "archetype '%s' already has a field named '%s'", r.Name, n.text)
		}
		if n.text == "__proto__" { // means something else in the JS object
			fail(n.pos, "a field cannot be named '%s'", n.text)
		}
		f := Param{n.text, Number, n.pos}
		if p.accept(":") {
			f.Type = p.valueType()
		}
		r.Fields = append(r.Fields, f)
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	if len(r.Fields) == 0 {
		fail(name.pos, "archetype '%s' needs at least one field", r.Name)
	}
	p.prog.Archetypes = append(p.prog.Archetypes, r)
}

// archetypeLit parses what follows "evoke": Name { field: value, sameName }
func (p *parser) archetypeLit(base exprBase) Expr {
	name := p.ident()
	r := &ArchetypeLit{exprBase: base, Name: name.text, At: name.pos}
	p.prog.study.evoked(p, name)
	if r.Name == artifact {
		p.prog.useArtifact()
	}
	p.prog.useReady(r.Name, name.pos)
	p.expect("{")
	for !p.at("}") {
		n := p.property()
		f := &FieldInit{Name: n.text, Pos: n.pos}
		if p.accept(":") {
			f.Value = p.expr()
		} else if n.kind == tIdent {
			f.Value = &Ident{exprBase: exprBase{Pos: n.pos}, Name: n.text}
		} else {
			p.expect(":")
		}
		r.Fields = append(r.Fields, f)
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	return r
}

// glyphDecl parses: glyph Name { First, Second }
func (p *parser) glyphDecl() {
	p.advance()
	name := p.ident()
	checkTypeName(name, "glyph")
	p.declare(name)
	r := &Glyph{Name: p.prog.typeName(name.text, name.pos)}
	for _, other := range p.prog.Glyphs {
		if other.Name == r.Name {
			fail(name.pos, "glyph '%s' is already declared", r.Name)
		}
	}
	p.expect("{")
	for !p.at("}") {
		n := p.ident()
		if slices.Contains(r.Names, n.text) {
			fail(n.pos, "'%s' already has a value named '%s'", r.Name, n.text)
		}
		r.Names, r.at = append(r.Names, n.text), append(r.at, n.pos)
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	if len(r.Names) == 0 {
		fail(name.pos, "glyph '%s' needs at least one name", r.Name)
	}
	p.prog.Glyphs = append(p.prog.Glyphs, r)
}

func (p *parser) params() []Param {
	var out []Param
	p.expect("(")
	for !p.at(")") {
		n := p.ident()
		prm := Param{n.text, Number, n.pos}
		if p.accept(":") {
			prm.Type = p.valueType()
		}
		out = append(out, prm)
		if !p.accept(",") {
			break
		}
	}
	p.expect(")")
	return out
}

func (p *parser) function(exported, declared, distant bool) {
	p.expect("ritual")
	name := p.ident()
	p.declare(name)
	ready := p.prog.ready > 0 && name.pos.File == p.prog.ready
	if names := p.typeNames(); names != nil || ready {
		if declared {
			fail(name.pos, "a summoned ritual needs fixed types")
		}
		p.template(name, names, ready)
		return
	}
	f := &Func{Name: name.text, Pos: name.pos, Exported: exported && name.pos.File == 0, Declared: declared, Result: Void,
		Distant: distant, waits: distant}
	f.Params = p.params()
	if p.accept(":") {
		f.Result = p.typeName()
		f.explicitResult = true
	}
	f.Falters = p.falters()
	p.prog.Funcs = append(p.prog.Funcs, f)
	if declared {
		if t := p.cur(); t.kind == tIdent && t.text == "from" && !t.nl {
			p.advance()
			mod := p.advance()
			if mod.kind != tString || len(mod.str) == 0 {
				fail(mod.pos, "expected a module path in quotes after 'from'")
			}
			f.From = p.prog.modulePath(string(utf16.Decode(mod.str)), mod.pos)
		}
		p.semicolon()
		return
	}
	p.body(f)
}

func (p *parser) block() []Stmt {
	p.expect("{")
	var body []Stmt
	for !p.at("}") {
		if p.cur().kind == tEOF {
			if p.unfinished() {
				return body
			}
			fail(p.cur().pos, "expected '}', found end of file")
		}
		if !p.attempt(true, func() { body = append(body, p.statement()) }) {
			return body // the next declaration starts here
		}
	}
	p.advance()
	return body
}

func plural(keyword string) string { return strings.TrimSuffix(keyword, "s") + "s" }

func (p *parser) statement() Stmt {
	t := p.cur()
	if t.kind == tKeyword {
		switch t.text {
		case "mortal", "immortal":
			d := p.varDecl()
			p.semicolon()
			return d
		case "glyph", "runes", "archetype", "spirit", "enchantment", "ward", "curse":
			fail(t.pos, "%s can only be declared at the top level", plural(t.text))
		case "doom":
			p.advance()
			if next := p.cur(); p.at(";") || p.at("}") || next.kind == tEOF || next.nl {
				fail(t.pos, "doom needs a reason, such as: doom \"it is too late\"")
			}
			s := &Doom{p.expr()}
			p.semicolon()
			return s
		case "falter":
			p.advance()
			if next := p.cur(); p.at(";") || p.at("}") || next.kind == tEOF || next.nl {
				fail(t.pos, "falter needs a reason, such as: falter \"nobody answered\"")
			}
			s := &Falter{t.pos, p.expr()}
			p.semicolon()
			return s
		case "bury":
			p.advance()
			return &Bury{t.pos, p.statement()}
		case "ritual", "reveal", "summon":
			if p.revealCall() {
				break
			}
			fail(t.pos, "rituals can only be declared at the top level")
		case "ask":
			return p.askStmt()
		case "divine":
			return p.divineStmt()
		case "chant":
			return p.chantStmt()
		case "do":
			p.advance()
			body := p.statement()
			p.expect("chant")
			s := &DoWhile{Body: body, Cond: p.parenExpr()}
			p.accept(";")
			return s
		case "banish", "continue":
			p.advance()
			p.semicolon()
			return &Branch{Pos: t.pos, Continue: t.text == "continue"}
		case "give":
			p.advance()
			if p.fn == p.prog.Main {
				fail(t.pos, "'give' outside of a ritual")
			}
			s := &Return{Pos: t.pos}
			if next := p.cur(); !p.at(";") && !p.at("}") && next.kind != tEOF && !next.nl {
				s.X = p.expr()
				if !p.fn.explicitResult {
					p.fn.Result = Number // unannotated functions that return a value
				}
			}
			p.semicolon()
			return s
		}
	}
	if p.atGPU() {
		return p.markGPU()
	}
	if p.at("@") {
		fail(t.pos, "inside of a block, only a chant can have an @: @gpu chant (immortal i := range(n)) { }")
	}
	if p.at("{") {
		return &Block{p.block()}
	}
	if p.accept(";") {
		return &Block{}
	}
	s := &ExprStmt{p.expr()}
	switch x := s.X.(type) {
	case *Salvage:
		x.Stmt = true
	case *Coven:
		x.Stmt = true
	}
	p.semicolon()
	return s
}

func (p *parser) parenExpr() Expr {
	p.expect("(")
	e := p.expr()
	p.expect(")")
	return e
}

func (p *parser) varDecl() *VarDecl {
	d := &VarDecl{Const: p.advance().text == "immortal"}
	for {
		n := p.ident()
		dc := &Declarator{Name: n.text, Pos: n.pos}
		if p.accept(":") {
			dc.Type = p.valueType()
		}
		if p.accept("=") {
			dc.Init = p.expr()
		}
		d.Decls = append(d.Decls, dc)
		if !p.accept(",") {
			return d
		}
	}
}

// chantStmt parses every kind of loop, like "for" in Go:
//
//	chant { }                     until banish or give
//	chant (cond) { }
//	chant (init; cond; post) { }  each part may be empty
//	chant (mortal x of array) { }
//	chant (mortal i, x := array) { }
func (p *parser) chantStmt() Stmt {
	p.advance()
	if p.at("{") {
		return &For{Body: p.statement()}
	}
	p.expect("(")
	s := &For{}
	if p.at("mortal") || p.at("immortal") {
		d := p.varDecl()
		if p.at("of") || p.at(":=") {
			if len(d.Decls) > 2 || slices.ContainsFunc(d.Decls, func(d *Declarator) bool { return d.Init != nil }) {
				fail(p.cur().pos, "write: chant (immortal x := list), or with the index: chant (immortal i, x := list)")
			}
			p.advance()
			f := &ForOf{Decl: d.Decls[0], Cons: d.Const, X: p.expr()}
			if len(d.Decls) == 2 {
				f.Index, f.Decl = d.Decls[0], d.Decls[1]
			}
			p.expect(")")
			f.Body = p.statement()
			return f
		}
		s.Init = d
	} else if !p.at(";") {
		e := p.expr()
		if p.accept(")") {
			return &While{Cond: e, Body: p.statement()}
		}
		s.Init = &ExprStmt{e}
	}
	p.expect(";")
	if !p.at(";") {
		s.Cond = p.expr()
	}
	p.expect(";")
	if !p.at(")") {
		s.Post = p.expr()
	}
	p.expect(")")
	s.Body = p.statement()
	return s
}

// ---- Expressions ----

var assignOps = map[string]string{
	"=": "", "+=": "+", "-=": "-", "*=": "*", "/=": "/", "%=": "%", "**=": "**",
	"&=": "&", "|=": "|", "^=": "^", "<<=": "<<", ">>=": ">>", ">>>=": ">>>",
}

var precedence = map[string]int{
	"??": 1, "||": 1, "&&": 2, "|": 3, "^": 4, "&": 5,
	"===": 6, "!==": 6, "==": 6, "!=": 6, "<>": 6,
	"<": 7, ">": 7, "<=": 7, ">=": 7,
	"<<": 8, ">>": 8, ">>>": 8,
	"+": 9, "-": 9, "*": 10, "/": 10, "%": 10, "@": 10, "#": 10,
}

func (p *parser) expr() Expr {
	if l := p.lambda(); l != nil {
		return l
	}
	left := p.ternary()
	for {
		if p.at("salvage") {
			left = p.salvage(p.advance().pos, left)
		} else if p.at("|>") {
			p.advance()
			left = p.pipeStep(left)
			if p.at("?") { // x |> isOdd ? a : b
				left = p.choice(left)
			}
		} else {
			break
		}
	}
	t := p.cur()
	if p.at("=>") {
		fail(t.pos, "a function looks like this: x => x + 1, or (a, b) => a + b")
	}
	if op, ok := assignOps[t.text]; ok && t.kind == tPunct {
		p.advance()
		checkTarget(left)
		return &Assign{exprBase: exprBase{Pos: t.pos}, Op: op, Target: left, Value: p.expr()}
	}
	return left
}

func checkTarget(e Expr) {
	switch e.(type) {
	case *Ident, *Index, *Member:
	default:
		fail(e.position(), "cannot assign to this expression")
	}
}

func (p *parser) ternary() Expr {
	cond := p.binary(1)
	if !p.at("?") {
		return cond
	}
	return p.choice(cond)
}

func (p *parser) choice(cond Expr) Expr {
	e := &Ternary{exprBase: exprBase{Pos: p.advance().pos}, Cond: cond}
	e.Then = p.expr()
	p.expect(":")
	e.Else = p.expr()
	return e
}

func (p *parser) binary(min int) Expr {
	left := p.unary()
	for {
		t := p.cur()
		if t.kind == tIdent && t.text == "is" && !t.nl && min <= 6 { // x is Circle
			p.advance()
			name := p.ident()
			left = &Is{exprBase: exprBase{Pos: t.pos}, X: left, Name: name.text, At: name.pos}
			continue
		}
		prec := precedence[t.text]
		if t.kind != tPunct || prec < min || (t.text == "@" || t.text == "#") && t.nl { // prec is 0 for non-operators; on a new line, @ is an enchantment and # belongs to what follows
			return left
		}
		p.advance()
		right := p.binary(prec + 1)
		base := exprBase{Pos: t.pos}
		switch t.text {
		case "&&", "||", "??":
			left = &Logical{exprBase: base, Op: t.text, L: left, R: right}
		case "==":
			left = &Binary{exprBase: base, Op: "===", L: left, R: right}
		case "!=":
			left = &Binary{exprBase: base, Op: "!==", L: left, R: right}
		default:
			left = &Binary{exprBase: base, Op: t.text, L: left, R: right}
		}
	}
}

func (p *parser) unary() Expr {
	t := p.cur()
	if t.kind == tPunct {
		switch t.text {
		case "-", "+", "!", "~", "#":
			p.advance()
			x := p.unary()
			if b, ok := x.(*Binary); ok && b.Op == "**" && p.toks[p.i-1].text != ")" {
				fail(b.Pos, "parenthesize the operand: '%sx ** y' is ambiguous", t.text)
			}
			if n, ok := x.(*NumLit); ok && t.text == "-" {
				return &NumLit{exprBase{Pos: t.pos}, -n.Val}
			}
			return &Unary{exprBase: exprBase{Pos: t.pos}, Op: t.text, X: x}
		case "++", "--":
			p.advance()
			x := p.unary()
			checkTarget(x)
			return &Update{exprBase{Pos: t.pos}, t.text[:1], true, x}
		}
	}
	x := p.postfix()
	if p.at("**") { // right-associative, binds tighter than unary on its left
		pos := p.advance().pos
		return &Binary{exprBase: exprBase{Pos: pos}, Op: "**", L: x, R: p.unary()}
	}
	return x
}

func (p *parser) postfix() Expr {
	x := p.primary()
	for {
		t := p.cur()
		base := exprBase{Pos: t.pos}
		switch {
		case p.accept("."):
			name := p.property()
			x = &Member{exprBase: base, X: x, Name: name.text, Glyph: -1, Field: -1, At: name.pos}
		case p.accept("["):
			i := &Index{exprBase: base, X: x, I: p.expr()}
			for p.accept(",") {
				i.More = append(i.More, p.expr())
			}
			p.expect("]")
			x = i
		case p.accept("("):
			c := &Call{exprBase: exprBase{Pos: x.position()}, Callee: x}
			c.Args = p.list(")")
			x = c
		case (p.at("++") || p.at("--")) && !t.nl:
			p.advance()
			checkTarget(x)
			return &Update{base, t.text[:1], false, x}
		default:
			return x
		}
	}
}

// list parses comma-separated expressions up to and including the closer.
func (p *parser) list(closer string) []Expr {
	var out []Expr
	for !p.at(closer) {
		out = append(out, p.expr())
		if !p.accept(",") {
			break
		}
	}
	p.expect(closer)
	return out
}

func (p *parser) primary() Expr {
	t := p.advance()
	base := exprBase{Pos: t.pos}
	switch t.kind {
	case tNumber:
		return &NumLit{base, t.num}
	case tString:
		return &StrLit{base, t.str}
	case tIdent:
		return &Ident{exprBase: base, Name: t.text}
	case tTemplate:
		tl := &TemplateLit{exprBase: base}
		for i, part := range t.parts {
			if part.toks == nil {
				// Always keep the first piece, so that the result is a string.
				if i == 0 || len(part.str) > 0 {
					tl.Parts = append(tl.Parts, &StrLit{base, part.str})
				}
				continue
			}
			sub := &parser{toks: part.toks, prog: p.prog, fn: p.fn, types: p.types}
			tl.Parts = append(tl.Parts, sub.expr())
			if sub.cur().kind != tEOF {
				fail(sub.cur().pos, "unexpected %s in template", sub.cur().describe())
			}
		}
		return tl
	case tKeyword:
		if t.text == "yes" || t.text == "no" {
			return &BoolLit{base, t.text == "yes"}
		}
		switch t.text {
		case "void":
			return &VoidLit{base}
		case "evoke":
			return p.archetypeLit(base)
		case "reveal":
			if p.at("(") { // reveal(json, text)
				return &Ident{exprBase: base, Name: t.text}
			}
		case "sign":
			fail(t.pos, "'%s' is reserved, but has no power yet", t.text)
		case "glyph", "runes", "archetype", "spirit", "enchantment", "ward", "curse":
			fail(t.pos, "%s can only be declared at the top level", plural(t.text))
		case "unleash":
			f := p.fn
			for f.outer != nil { // an arm of a coven
				f = f.outer
			}
			if f.inner == nil {
				fail(t.pos, "unleash() only works inside an enchantment")
			}
			p.expect("(")
			if !p.at(")") {
				fail(p.cur().pos, "unleash() takes no values; the ritual gets its original ones")
			}
			p.advance()
			return f.passAll(t.pos)
		case "coven", "clash":
			return p.coven(t.pos, t.text == "clash")
		case "async", "await":
			fail(t.pos, "'%s' is not needed: a ritual waits by itself", t.text)
		case "try":
			fail(t.pos, "there is no 'try'; write: risky() salvage fallback")
		}
		if now := renamed[t.text]; now != "" {
			fail(t.pos, "'%s' is spelled '%s' in ritual", t.text, now)
		}
		fail(t.pos, "'%s' is not allowed here", t.text)
	case tPunct:
		switch t.text {
		case "(":
			e := p.expr()
			p.expect(")")
			return e
		case "{":
			return p.tomeLit(base)
		case "[":
			return &ArrayLit{exprBase: base, Elems: p.list("]")}
		}
	}
	fail(t.pos, "unexpected %s", t.describe())
	return nil
}
