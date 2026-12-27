package compiler

import (
	"slices"
	"sort"
	"strings"
)

// Math functions with a native wasm instruction.
var mathNative = map[string]string{
	"sqrt": "f64.sqrt", "floor": "f64.floor", "ceil": "f64.ceil", "trunc": "f64.trunc", "abs": "f64.abs",
	"min": "f64.min", "max": "f64.max",
}

// Math functions imported from the host's Math object, with their arity.
var mathHost = map[string]int{
	"sin": 1, "cos": 1, "tan": 1, "asin": 1, "acos": 1, "atan": 1, "atan2": 2,
	"exp": 1, "log": 1, "log2": 1, "log10": 1, "pow": 2, "random": 0, "round": 1,
	"sign": 1, "hypot": 2, "cbrt": 1,
}

var mathConst = map[string]float64{
	"PI": 3.141592653589793, "E": 2.718281828459045, "SQRT2": 1.4142135623730951,
	"LN2": 0.6931471805599453, "LN10": 2.302585092994046,
}

type scope struct {
	vars   map[string]*Var
	parent *scope
}

type checker struct {
	prog       *Program
	funcs      map[string]*Func
	sigils     map[string]*Func // by operator and types
	glyphs     map[string]*Glyph
	archetypes map[string]*Archetype
	globals    []*Var
	mathUsed   map[string]bool
	formats    map[string]bool // TOML, CSV, HEX and FLOAT, if used
	tensors    bool            // whether there are vectors or matrices
	matmul     bool            // whether matrices are multiplied
	fields     map[Type][]Param
	gradients  []gradientCall
	learned    learned
	gpu        []Stmt // chants with @gpu
	shaded     bool   // whether one of them can go to the graphics card
	scripts    []*script
	beholds    bool // whether it shows pictures
	fn         *Func
	scope      *scope
	loops      int
	top        *scope // of the whole program
	catch      *catch // the closest salvage around, in the same function
	burying    bool   // inside "bury"
	buries     []*Bury
	arms       []*Func
	instances  int // of rituals for any type

	spirits map[Type]*Spirit
	known   facts           // about variables, at this place; see spirits.go
	changes map[string]bool // names of variables that the current ritual changes
}

// check resolves names and types in place.
func check(p *Program) *checker {
	c := &checker{prog: p, fields: fieldsOf(p), funcs: map[string]*Func{}, sigils: map[string]*Func{}, glyphs: map[string]*Glyph{}, archetypes: map[string]*Archetype{}, mathUsed: map[string]bool{}, formats: map[string]bool{}}
	for _, r := range p.Glyphs {
		c.glyphs[r.Name] = r
	}
	if p.study != nil {
		p.study.c = c
	}
	p.study.stage(declaring)
	archetype := func(r *Archetype) {
		if c.archetypes[r.Name] != nil {
			fail(r.Pos, "archetype '%s' is already declared", r.Name)
		}
		c.notNamed(r.Name, r.Pos)
		c.archetypes[r.Name] = r
	}
	for _, r := range p.Archetypes {
		p.try(func() { archetype(r) })
	}
	p.try(c.declareSpirits)
	p.try(func() { c.uniteSummoned(p) })
	ritual := func(f *Func) {
		if f.hidden {
			return
		}
		if f.op != "" {
			c.declareSigil(f)
			return
		}
		key := p.key(f.Name, f.Pos)
		if c.funcs[key] != nil {
			fail(f.Pos, "ritual '%s' is already declared", f.Name)
		}
		c.notNamed(f.Name, f.Pos)
		if f.Exported && (f.Name[0] == '$' || f.Name == "memory") {
			fail(f.Pos, "the name '%s' is reserved and cannot be revealed", f.Name)
		}
		if p.templates[key] != nil {
			fail(f.Pos, "ritual '%s' is already declared", f.Name)
		}
		c.funcs[key] = f
	}
	for _, f := range p.Funcs {
		p.try(func() { ritual(f) })
	}
	p.study.stage(checking)
	// Top-level code goes first, so that function bodies see every global.
	painted := false
	c.fn, c.changes = p.Main, changed(p.Main.Body)
	c.push()
	c.top = c.scope
	c.stmts(p.Main.Body)
	for i := 0; i < len(p.Funcs); i++ { // rituals for any type come up on the way
		if f := p.Funcs[i]; !f.Declared {
			c.tried(func() { c.function(f) })
		}
		if i == len(p.Funcs)-1 && !painted {
			painted = true
			c.findPaints()
		}
	}
	if !painted {
		c.findPaints()
	}
	p.study.inside(nil)
	p.study.stage(alone)
	outside := func(f *Func) {
		if f.Exported || f.Declared {
			for _, prm := range f.Params {
				c.noTomes(prm.Type, prm.Pos, "go to JavaScript or come from there")
			}
			c.noTomes(f.Result, f.Pos, "go to JavaScript or come from there")
		}
		c.noTomes(f.Falters, f.Pos, "be the reason of a falter")
		if f.Falters.isVec() {
			fail(f.Pos, "a %s cannot be the reason of a falter; put it in an archetype", f.Falters)
		}
	}
	for _, f := range p.Funcs {
		p.try(func() { outside(f) })
	}
	if p.study != nil && p.study.trouble > 0 {
		c.checkGPU()
		return c // the rest needs a whole program
	}
	c.findWaiting(p)
	c.findStopping(p)
	c.checkGradients()
	for _, cu := range p.Curses {
		cu.sources = c.sources(cu.Cond)
	}
	c.checkGPU()
	return c
}

func (c *checker) function(f *Func) {
	if f.charm != "" {
		defer func() { // the same body may be fine on another ritual, so say which one it is
			if r := recover(); r != nil {
				if e, ok := r.(*Error); ok {
					f.blame(e)
				}
				c.prog.study.inside(nil) // it is said now
				panic(r)
			}
		}()
	}
	c.prog.study.inside(f)
	c.fn, c.known, c.changes = f, nil, changed(f.Body)
	c.push()
	trouble := c.prog.study.count()
	for _, prm := range f.Params {
		name := prm.Name
		if f.inner != nil {
			name = "#" + name // an enchantment does not see the parameters of the ritual
		}
		v := c.declare(name, prm.Pos, prm.Type, false)
		v.param = true
		f.vars = append(f.vars, v)
	}
	c.stmts(f.Body)
	c.pop()
	if f.Result != Void && f.kind != "runes" && trouble == c.prog.study.count() && !terminates(&Block{f.Body}) {
		fail(f.Pos, "%s must give %s on every path", f.title(), f.Result)
	}
}

// blame says in an error where the code comes from.
func (f *Func) blame(e *Error) {
	e.Msg += " (" + f.charm + ")"
	if f.charmPos != nil {
		e.Pos = *f.charmPos
	}
}

// notNamed requires that no type has the given name.
func (c *checker) notNamed(name string, pos Pos) {
	name = c.prog.typeName(name, pos)
	if c.glyphs[name] != nil {
		fail(pos, "'%s' is already declared as a glyph", name)
	}
	if c.archetypes[name] != nil {
		fail(pos, "'%s' is already declared as an archetype", name)
	}
	if c.spirits[Type(name)] != nil {
		fail(pos, "'%s' is already declared as a spirit", name)
	}
}

func (c *checker) mathImports() []string {
	var names []string
	for n := range c.mathUsed {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (c *checker) push() { c.scope = &scope{map[string]*Var{}, c.scope} }
func (c *checker) pop()  { c.scope = c.scope.parent }

func (c *checker) lookup(name string, pos Pos) *Var {
	if c.prog.study.here(name) {
		c.prog.study.offerNames(c, pos)
	}
	for s := c.scope; s != nil; s = s.parent {
		if s.parent == nil {
			name = c.prog.key(name, pos)
		}
		if v := s.vars[name]; v != nil {
			return v
		}
	}
	return nil
}

func (c *checker) declare(name string, pos Pos, t Type, isConst bool) *Var {
	key := name
	if c.scope.parent == nil {
		key = c.prog.key(name, pos)
	}
	if c.scope.vars[key] != nil {
		fail(pos, "'%s' is already declared in this scope", name)
	}
	v := &Var{Name: name, Type: t, Const: isConst, fn: c.fn, pos: pos}
	c.prog.study.variable(pos, v, "")
	if c.scope.parent == nil {
		if c.funcs[key] != nil || c.prog.templates[key] != nil {
			fail(pos, "'%s' is already declared as a ritual", name)
		}
		c.notNamed(name, pos)
		v.Global = true
		v.Index = len(c.globals)
		c.globals = append(c.globals, v)
	} else {
		v.Index = len(c.fn.locals)
		c.fn.locals = append(c.fn.locals, t)
	}
	c.scope.vars[key] = v
	return v
}

// ---- Statements ----

func (c *checker) stmts(list []Stmt) {
	before := c.known
	defer func() { c.known = before }()
	for _, s := range list {
		b, ok := s.(*Bury)
		if !ok {
			c.checked(s)
			continue
		}
		loops, caught, burying := c.loops, c.catch, c.burying
		c.loops, c.catch, c.burying = 0, nil, true
		c.push()
		c.checked(b.Body)
		c.pop()
		c.loops, c.catch, c.burying = loops, caught, burying
		c.buries = append(c.buries, b)
	}
}

func (c *checker) loopBody(s Stmt) (outer int) {
	outer = len(c.fn.locals)
	c.loops++
	c.push()
	c.checked(s)
	c.pop()
	c.loops--
	return outer
}

func (c *checker) stmt(s Stmt) {
	switch s := s.(type) {
	case *VarDecl:
		for _, d := range s.Decls {
			t := d.Type
			switch {
			case d.Init != nil:
				it := c.expr(d.Init, t)
				if t == "" {
					t = it
					if from := d.Init.from(); s.Const && t == Number && (from == Int || from == Float) {
						t = from
					}
				}
				if t == nothing {
					fail(d.Pos, "say what '%s' is if it is not void, like this: mortal %s: words? = void", d.Name, d.Name)
				}
				c.want(d.Init, t)
			case s.Const:
				fail(d.Pos, "immortal '%s' needs a value", d.Name)
			case t.isMaybe():
			case t == "" || t.isArray() || t.isGrid() || t.isFixed() || t.isNamed():
				fail(d.Pos, "mortal '%s' needs a value (only number, thuth and words have a default)", d.Name)
			}
			d.Var = c.declare(d.Name, d.Pos, t, s.Const)
			if s.Const {
				d.Var.start = d.Init
			}
			if v, ok := 0.0, false; s.Const && d.Type == "" && t == Number {
				if v, ok = constant(d.Init); ok {
					d.Var.value = &v
				}
			}
		}
	case *ExprStmt:
		c.any(s.X, "")
		if call, ok := s.X.(*Call); ok {
			if m, ok := call.Callee.(*Member); ok && m.Name == "sort" && call.Flow != nil {
				fail(call.Pos, "sort() gives a new list and leaves the old one as it is; write: list = list.sort()")
			}
		}
	case *Block:
		c.push()
		c.stmts(s.Body)
		c.pop()
	case *If:
		if s.Divine != nil {
			c.tried(func() { c.divined(s.Divine) })
		}
		c.tried(func() { c.cond(s.Cond) })
		yes, no := c.learn(s.Cond)
		part := func(s Stmt) func() {
			return func() {
				c.push()
				c.checked(s)
				c.pop()
			}
		}
		c.knowing(yes, part(s.Then))
		if s.Else != nil {
			c.knowing(no, part(s.Else))
			if diverts(s.Else) {
				c.known = c.known.and(yes)
			}
		}
		if diverts(s.Then) { // for the rest of the block
			c.known = c.known.and(no)
		}
	case *While:
		c.tried(func() { c.cond(s.Cond) })
		yes, _ := c.learn(s.Cond)
		c.knowing(yes, func() { s.outer = c.loopBody(s.Body) })
	case *DoWhile:
		s.outer = c.loopBody(s.Body)
		c.cond(s.Cond)
	case *For:
		if s.gpu != nil {
			c.gpu = append(c.gpu, s)
		}
		c.push()
		if s.Init != nil {
			c.checked(s.Init)
		}
		var yes facts
		if s.Cond != nil {
			c.tried(func() { c.cond(s.Cond) })
			yes, _ = c.learn(s.Cond)
		}
		c.knowing(yes, func() {
			if s.Post != nil {
				c.tried(func() { c.any(s.Post, "") })
			}
			s.outer = c.loopBody(s.Body)
		})
		c.pop()
	case *ForOf:
		if s.gpu != nil {
			c.gpu = append(c.gpu, s)
		}
		if c.isFlow(s.X) {
			c.chantFlow(s)
			return
		}
		t := c.expr(s.X, s.Decl.Type+"[]")
		c.solid(s.X.position(), t)
		if t.isTome() {
			c.chantTome(s)
			return
		}
		if !t.isArray() {
			if t.isGrid() {
				fail(s.X.position(), "chant over the rows: chant (immortal i := range(m.rows)) { immortal row = m.row(i); }")
			}
			fail(s.X.position(), "can only chant over an array, got %s", t)
		}
		if s.Decl.Type != "" && s.Decl.Type != t.elem() && s.Decl.Type != t.elem().num() {
			fail(s.Decl.Pos, "the array holds %s, not %s", t.elem(), s.Decl.Type)
		}
		c.push()
		if s.Index != nil {
			of := s.Index.Type
			if of != "" && of != Number && of != Int {
				fail(s.Index.Pos, "the index is a number, not %s", of)
			}
			if of == "" {
				of = Number
			}
			if s.Index.Name == "_" {
				s.Index = nil
			} else {
				s.Index.Var = c.declare(s.Index.Name, s.Index.Pos, of, s.Cons)
			}
		}
		s.Decl.Var = c.declare(s.Decl.Name, s.Decl.Pos, t.elem(), s.Cons)
		s.outer = c.loopBody(s.Body)
		c.pop()
	case *Falter:
		c.falter(s)
	case *Bury:
		fail(s.Pos, "bury belongs in a block: { bury ...; }")
	case *Return:
		if c.burying {
			fail(s.Pos, "bury cannot give")
		}
		if c.fn.outer != nil {
			c.giveFromArm(s)
			return
		}
		if s.X == nil {
			if c.fn.Result != Void {
				fail(s.Pos, "%s must give %s", c.fn.title(), c.fn.Result)
			}
			return
		}
		t := c.any(s.X, c.fn.Result)
		if t == Void && (c.fn.Result != Void || c.fn.inner == nil) { // enchantments fit any ritual
			fail(s.X.position(), "this ritual gives nothing back")
		}
		switch c.fn.kind {
		case "ward":
			fail(s.X.position(), "a ward gives nothing back; use doom to stop the ritual")
		case "curse":
			fail(s.X.position(), "a curse gives nothing back")
		}
		if !c.accept(s.X, c.fn.Result) {
			if t.isMaybe() && c.fn.explicitResult && c.becomes(t.base(), c.fn.Result) {
				c.want(s.X, c.fn.Result)
			}
			hint := ""
			if !c.fn.explicitResult {
				hint = "; annotate the result: ritual " + c.fn.Name + "(...): " + string(t)
			}
			fail(s.X.position(), "%s should give %s, got %s%s", c.fn.title(), c.fn.Result, t, hint)
		}
	case *Curse:
		c.cond(s.Cond)
		s.locals = slices.Clone(c.fn.locals)
	case *Doom:
		c.expr(s.X, "")
	case *Branch:
		if c.loops == 0 && c.fn.kind == "curse" && !s.Continue && !c.burying {
			s.Lift = true
		} else if c.loops == 0 {
			fail(s.Pos, "banish or continue outside of a chant")
		}
	}
}

// terminates reports whether control can never run off the end of s.
func terminates(s Stmt) bool {
	switch s := s.(type) {
	case *Return, *Doom, *Falter:
		return true
	case *Block:
		for _, x := range s.Body {
			if terminates(x) {
				return true
			}
		}
	case *If:
		return s.Else != nil && terminates(s.Then) && terminates(s.Else)
	case *While:
		b, ok := s.Cond.(*BoolLit)
		return ok && b.Val && !hasBreak(s.Body)
	case *DoWhile:
		b, ok := s.Cond.(*BoolLit)
		return ok && b.Val && !hasBreak(s.Body)
	case *For:
		return s.Cond == nil && !hasBreak(s.Body)
	}
	return false
}

// ---- Expressions ----

// want requires an already checked expression to have type t.
func (c *checker) want(e Expr, t Type) {
	if !c.accept(e, t) {
		if have := e.typ(); have.isMaybe() && !t.isMaybe() && (have == nothing || c.becomes(have.base(), t)) {
			if have == nothing {
				fail(e.position(), "%s cannot be void; if it should, make it %s?", t, t)
			}
			c.solid(e.position(), have)
		}
		fail(e.position(), "expected %s, got %s", t, e.typ())
	}
}

func (c *checker) need(e Expr, t Type) {
	c.expr(e, t)
	c.want(e, t)
}

// cond checks an expression that is only used for its truthiness.
func (c *checker) cond(e Expr) {
	if l, ok := e.(*Logical); ok && l.Op != "??" {
		c.cond(l.L)
		yes, no := c.learn(l.L)
		if l.Op == "||" {
			yes = no
		}
		c.knowing(yes, func() { c.cond(l.R) })
		l.Cond = true
		l.T = Boolean
		return
	}
	c.truthy(e, c.expr(e, ""))
}

// truthy rejects glyphs as conditions, since the first one would count as "no",
// and archetypes, which always exist.
func (c *checker) truthy(e Expr, t Type) {
	c.solid(e.position(), t)
	if c.spirits[t] != nil {
		fail(e.position(), "%s is neither yes nor no; ask what it is: x is %s", t, c.spirits[t].Of[0].Name)
	}
	if c.archetypes[string(t)] != nil {
		fail(e.position(), "%s is neither yes nor no; ask about one of its fields", t)
	}
	if t.isNamed() || t.isFixed() {
		fail(e.position(), "%s is neither yes nor no; compare it with ===", t)
	}
}

// expr checks an expression that must produce a value. The hint is the type
// the context would like ("" if unknown); it only matters for empty arrays.
func (c *checker) expr(e Expr, hint Type) Type {
	t := c.any(e, hint)
	if t == Void {
		fail(e.position(), "this ritual gives nothing back")
	}
	return t
}

func (c *checker) any(e Expr, hint Type) Type {
	if e.isDone() {
		return e.typ()
	}
	t := c.infer(e, hint)
	e.setType(t)
	c.tensors = c.tensors || t.isTensor() || t == Mat4
	if e.from() == Float {
		c.formats["FLOAT"] = true
	}
	if e.from() == Half {
		c.formats["HALF"] = true
	}
	return t
}

func (c *checker) infer(e Expr, hint Type) Type {
	switch e := e.(type) {
	case *NumLit:
		return Number
	case *StrLit:
		return String
	case *BoolLit:
		return Boolean
	case *VoidLit:
		if hint.isMaybe() {
			return hint
		}
		return nothing
	case *Is:
		return c.is(e)
	case *TemplateLit:
		for _, x := range e.Parts {
			c.expr(x, "")
		}
		return String
	case *ArrayLit:
		if hint.isGrid() {
			return c.gridLit(e, hint)
		}
		if hint.isVec() {
			return c.pack(e.Pos, hint, e.Elems, true)
		}
		if hint == Mat4 {
			if c.gridLit(e, "float[,]"); e.Dims[0] != 4 || e.Dims[1] != 4 {
				fail(e.Pos, "a float4x4 has 4 rows with 4 numbers each, not %d with %d", e.Dims[0], e.Dims[1])
			}
			return Mat4
		}
		var et Type
		if hint.isArray() {
			et = hint.elem()
		}
		for _, x := range e.Elems {
			t := c.expr(x, et)
			if et == "" {
				et = t
			}
			c.want(x, et)
		}
		if et == "" {
			et = Number
		}
		return et + "[]"
	case *Ident:
		if e.Var = c.lookup(e.Name, e.Pos); e.Var != nil {
			known := c.known[e.Var]
			c.prog.study.variable(e.Pos, e.Var, known)
			if e.Var.broken {
				panic(quiet{})
			}
			e.Var = e.Var.in(c.fn)
			if known != "" {
				return known
			}
			return e.readFrom(e.Var.Type)
		}
		if e.Name == "NaN" || e.Name == "Infinity" {
			return Number
		}
		if c.has(e.Name, e.Pos) {
			fail(e.Pos, "rituals are not values; '%s' can only be called", e.Name)
		}
		if r := c.glyphs[c.prog.typeName(e.Name, e.Pos)]; r != nil {
			fail(e.Pos, "pick one of its values, such as %s.%s", r.Name, r.Names[0])
		}
		if c.archetypes[c.prog.typeName(e.Name, e.Pos)] != nil {
			fail(e.Pos, "'%s' is a kind of archetype; make one with: evoke %s { ... }", e.Name, e.Name)
		}
		fail(e.Pos, "'%s' is not defined", e.Name)
	case *ArchetypeLit:
		return c.archetypeLit(e)
	case *Lambda:
		fail(e.Pos, "a function can only be given to map, filter, reduce, some, every, findIndex, sort, transmute or condense; otherwise, write a ritual")
	case *Pass:
		f := c.fn
		for f.outer != nil {
			f = f.outer
		}
		for _, i := range e.Args {
			e.Vars = append(e.Vars, f.vars[i].in(c.fn))
		}
		if e.Fn.Falters != "" {
			c.mayFalter(e.Pos, e.Fn.Falters, "this")
		}
		return e.readFrom(e.Fn.Result)
	case *Salvage:
		return c.salvage(e, hint)
	case *Coven:
		return c.coven(e)
	case *CharmArg:
		return c.charmArg(e, hint)
	case *Unary:
		if e.Op == "!" {
			c.cond(e.X)
			return Boolean
		}
		t := c.expr(e.X, "")
		if c.overloads(e.Op, t) && unarySigil(e.Op) {
			e.Call = c.invoke(e.Op, e.Pos, e.X)
			return e.readFrom(e.Call.Fn.Result)
		}

		if e.Op == "-" && (t.isFloats() || t.isFixed()) {
			return t
		}
		c.want(e.X, Number)
		if from := e.X.from(); from == Int || from == Float && e.Op != "~" {
			e.From = from
		}
		return Number
	case *Binary:
		var l, r Type
		if literal(e.L) != "" && isGridOp(e.Op) {
			r = c.expr(e.R, literal(e.R))
			l = c.expr(e.L, c.listHint(e.Op, e.L, r, true))
		} else {
			l = c.expr(e.L, "")
			r = c.expr(e.R, c.listHint(e.Op, e.R, l, false))
		}
		if e.Op == "@" && r == packed && l.isNumbers() {
			if l = c.widen(&e.L); l.isFloats() {
				name := "$times"
				if l.rank() == 1 {
					name = "$timesOne"
				}
				e.Call = c.ask(name, e.Pos, e.L, e.R)
				return e.readFrom(e.Call.T)
			}
		}
		if c.overloads(e.Op, l, r) {
			e.Call = c.invoke(e.Op, e.Pos, e.L, e.R)
			return e.readFrom(e.Call.Fn.Result)
		}
		if isGridOp(e.Op) && l != String && r != String {
			l, r = c.widen(&e.L), c.widen(&e.R)
		}
		if e.Op == "@" && l.isVec() && l == r {
			e.From = Float
		}
		t := c.binary(e.Op, l, r, e.Pos)
		if of := result32(e.Op, e.L, e.R); t == Number && of != "" {
			e.From = of
		}
		return t
	case *Logical:
		if e.Op == "??" {
			l := c.expr(e.L, "")
			if !l.isMaybe() {
				fail(e.Pos, "'??' is not needed: %s is always there", l)
			}
			r := c.expr(e.R, l.base())
			if t := c.joined(l.base(), r, hint); t != "" {
				return t
			}
			fail(e.Pos, "both sides of '??' must have the same type, got %s and %s", l.base(), r)
		}
		l := c.expr(e.L, hint)
		c.truthy(e.L, l)
		known, not := c.learn(e.L)
		if e.Op == "||" {
			known = not
		}
		var r Type
		c.knowing(known, func() { r = c.expr(e.R, l) })
		if l != r {
			fail(e.Pos, "both sides of '%s' must have the same type here, got %s and %s", e.Op, l, r)
		}
		return l
	case *Ternary:
		c.cond(e.Cond)
		yes, no := c.learn(e.Cond)
		var t, u Type
		c.knowing(yes, func() { t = c.expr(e.Then, hint) })
		if hint == "" {
			hint = t
		}
		c.knowing(no, func() { u = c.expr(e.Else, hint) })
		if t != u {
			if j := c.joined(t, u, hint); j != "" {
				return j
			}
			fail(e.Pos, "both branches of '?:' must have the same type, got %s and %s", t, u)
		}
		if of := round32(e.Then, e.Else); of != "" {
			e.From = of
		}
		return t
	case *Assign:
		if x := c.tomeTarget(e.Target); x != nil {
			if e.Op == "" {
				_, value := x.X.typ().entry()
				c.tomeKey(x.X, x.I, x.More)
				c.need(e.Value, value)
				call := c.ask("$put", e.Pos, x.X, x.I, e.Value)
				e.Swap, e.From = &Flow{Out: call}, call.From
				return call.T
			}
			before, place := c.tomeChange(x)
			inner := &Assign{exprBase: exprBase{Pos: e.Pos}, Op: e.Op, Target: place, Value: e.Value}
			t := c.expr(inner, hint)
			e.Swap, e.From = &Flow{before, inner}, inner.From
			return t
		}
		if flow := c.guarded(e.Target, e.Pos, false, func(to Expr) Expr {
			return &Assign{exprBase: exprBase{Pos: e.Pos}, Op: e.Op, Target: to, Value: e.Value}
		}); flow != nil {
			e.Swap, e.From = flow, flow.Out.from()
			return flow.Out.typ()
		}
		known := false // whether the value was checked
		if e.Op != "" {
			if t := c.expr(e.Target, ""); t.isTensor() { // changes the numbers in it, not the variable
				hint := Type("")
				if t.isFloats() {
					hint = literal(e.Value)
				}
				if known = c.overloads(e.Op, c.expr(e.Value, hint)); !known {
					if v := c.binary(e.Op, t, c.widen(&e.Value), e.Pos); v != t {
						fail(e.Value.position(), "cannot assign %s to %s", v, t)
					}
					return t
				}
			}
		}
		t := c.target(e.Target)
		if !known {
			hint := t
			if e.Op != "" && c.archetypes[string(t)] != nil {
				hint = c.listHint(e.Op, e.Value, t, false)
			}
			c.expr(e.Value, hint)
		}
		v := e.Value.typ()
		if c.overloads(e.Op, t, v) {
			e.Call = c.invoke(e.Op, e.Pos, &Held{exprBase: exprBase{Pos: e.Target.position(), T: t}}, e.Value)
			v = e.Call.T
		} else if e.Op != "" {
			v = c.binary(e.Op, t, v, e.Pos)
			result32(e.Op, e.Target, e.Value)
		}
		if v != t && (e.Op != "" || !c.becomes(v, t)) {
			if v.isMaybe() && !t.isMaybe() {
				c.want(e.Value, t)
			}
			fail(e.Value.position(), "cannot assign %s to %s", v, t)
		}
		e.Target.setAs(e.Target.from())
		if e.Target.from() != "" {
			return e.readFrom(e.Target.from())
		}
		return t
	case *Update:
		if x := c.tomeTarget(e.Target); x != nil {
			before, place := c.tomeChange(x)
			inner := &Update{exprBase: exprBase{Pos: e.Pos}, Op: e.Op, Prefix: e.Prefix, Target: place}
			c.expr(inner, "")
			e.Swap = &Flow{before, inner}
			return Number
		}
		if flow := c.guarded(e.Target, e.Pos, !e.Prefix, func(to Expr) Expr {
			return &Update{exprBase: exprBase{Pos: e.Pos}, Op: e.Op, Prefix: e.Prefix, Target: to}
		}); flow != nil {
			e.Swap, e.From = flow, flow.Out.from()
			return Number
		}
		if t := c.target(e.Target); t != Number || e.Target.swap() != nil {
			fail(e.Pos, "expected number, got %s", t)
		}
		e.Target.setAs(e.Target.from())
		return Number
	case *Index:
		return c.gridIndex(e)
	case *Member:
		if c.prog.study.here(e.Name) {
			c.prog.study.offerMembers(c, e.X)
		}
		if r := c.glyphNamed(e.X); r != nil {
			c.prog.study.rune(e, r)
			if e.Glyph = slices.Index(r.Names, e.Name); e.Glyph < 0 {
				fail(e.Pos, "'%s' has no value named '%s'", r.Name, e.Name)
			}
			return Type(r.Name)
		}
		if c.isNamespace(e.X, "Math") {
			if _, ok := mathConst[e.Name]; ok {
				return Number
			}
			fail(e.Pos, "Math.%s is not a supported constant", e.Name)
		}
		if e.Name == "length" && c.isFlow(e.X) {
			return c.counted(e)
		}
		t := c.expr(e.X, "")
		c.solid(e.Pos, t)
		c.prog.study.methodOf(e, t)
		if s := c.spirits[t]; s != nil {
			f := c.shared(s, e)
			c.prog.study.field(e.At, f)
			return e.readFrom(f.Type)
		}
		if t.isTome() && (c.prog.ready == 0 || e.Pos.File != c.prog.ready) {
			if e.Name != "length" {
				fail(e.Pos, "a tome has no property '%s', only length; for an entry, write: tome[\"%s\"]", e.Name, e.Name)
			}
			keys := c.fields[t][0]
			e.X = done(&Member{exprBase: exprBase{Pos: e.Pos, T: keys.Type}, X: e.X, Name: keys.Name, Glyph: -1, Field: 0})
			return Number
		}
		if r := c.archetypes[string(t)]; r != nil {
			if e.Field = r.field(e.Name); e.Field < 0 {
				fail(e.Pos, "archetype '%s' has no field '%s'", t, e.Name)
			}
			c.prog.study.field(e.At, r.Fields[e.Field])
			return e.readFrom(r.Fields[e.Field].Type)
		}
		if t.isVec() {
			return c.lane(e, t)
		}
		if t.isGrid() {
			switch {
			case e.Name == "shape":
				return "number[]"
			case e.Name == "length", t.rank() == 2 && (e.Name == "rows" || e.Name == "columns"):
				return Number
			}
		}
		if e.Name == "length" && (t == String || t.isArray()) {
			return Number
		}
		fail(e.Pos, "%s has no property '%s'", t, e.Name)
	case *Call:
		return c.call(e, hint)
	}
	panic("unreachable")
}

// charmArg allows only values that stay the same, because the wrapper reads
// them on every call.
func (c *checker) charmArg(e *CharmArg, hint Type) Type {
	inner := c.scope
	for c.scope.parent != nil {
		c.scope = c.scope.parent
	}
	t := c.expr(e.X, hint)
	c.scope = inner
	fixed := false
	switch x := e.X.(type) {
	case *NumLit, *StrLit, *BoolLit:
		fixed = true
	case *Ident:
		fixed = x.Var == nil || x.Var.Const
	case *Member:
		fixed = x.Glyph >= 0
	}
	if !fixed {
		fail(e.Pos, "an enchantment only takes fixed values: a number, words, yes, no, a value of a glyph or an immortal")
	}
	return t
}

// glyphNamed returns the glyph that an expression names, if so.
func (c *checker) glyphNamed(e Expr) *Glyph {
	if id, ok := e.(*Ident); ok && c.lookup(id.Name, id.Pos) == nil {
		return c.glyphs[c.prog.typeName(id.Name, id.Pos)]
	}
	return nil
}

func (c *checker) archetypeLit(e *ArchetypeLit) Type {
	r := c.archetypes[c.prog.typeName(e.Name, e.Pos)]
	if e.Bare {
		r = c.archetypes[e.Name]
	}
	if r == nil {
		fail(e.Pos, "no archetype is named '%s'", e.Name)
	}
	c.prog.study.top(e.At, e.Name)
	given := make([]bool, len(r.Fields))
	for _, f := range e.Fields {
		if c.prog.study.here(f.Name) {
			c.prog.study.offerFields(r, e)
		}
		if f.Index = r.field(f.Name); f.Index < 0 {
			fail(f.Pos, "archetype '%s' has no field '%s'", r.Name, f.Name)
		}
		if given[f.Index] {
			fail(f.Pos, "'%s' is given twice", f.Name)
		}
		given[f.Index] = true
		c.need(f.Value, r.Fields[f.Index].Type)
		c.prog.study.field(f.Pos, r.Fields[f.Index])
	}
	if r.Name == artifact && !given[1] { // the type may be unknown
		none := &StrLit{exprBase: exprBase{Pos: e.Pos, T: String}}
		e.Fields = append(e.Fields, &FieldInit{Name: "type", Pos: e.Pos, Value: none, Index: 1})
		given[1] = true
	}
	if i := slices.Index(given, false); i >= 0 {
		fail(e.Pos, "this %s is missing '%s'", r.Name, r.Fields[i].Name)
	}
	if r.maker != nil && !e.Bare {
		c.make(e, r)
	}
	return Type(r.Name)
}

func (c *checker) target(e Expr) Type {
	t := c.expr(e, "")
	switch e := e.(type) {
	case *Ident:
		if e.Var != nil && e.Var.captured && !e.Var.Const {
			fail(e.Pos, "an arm works with its own copy of '%s' and cannot change it; use a top-level mortal, or give the new value", e.Name)
		}
		if e.Var == nil || e.Var.Const {
			fail(e.Pos, "cannot change '%s': it is immortal", e.Name)
		}
	case *Index:
		if e.X.typ() == String {
			fail(e.Pos, "words cannot be changed in place")
		}
		if e.Make != "" {
			fail(e.Pos, "this makes a new %s, so it cannot be changed", e.Make)
		}
		if e.X.typ() == Mat4 {
			fail(e.Pos, "a float4x4 is a value, like a number, and cannot be changed in place; copy() makes a matrix that can")
		}
	case *Member:
		if len(e.Lanes) > 1 {
			fail(e.Pos, "'%s' cannot be changed, only one of them at a time", e.Name)
		}
		if e.Lanes != nil {
			if e.X.swap() != nil {
				fail(e.Pos, "this is a copy of what the tome has; take it out, change it and put it back")
			}
			switch e.X.(type) {
			case *Ident, *Index, *Member:
				c.target(e.X)
				return t
			}
			fail(e.Pos, "this %s has no place where a change would stay; put it in a variable first", e.X.typ())
		}
		if e.Field < 0 {
			fail(e.Pos, "'%s' cannot be changed", e.Name)
		}
	}
	return t
}

// joined returns the type of something that is either a t or a u, or "".
func (c *checker) joined(t, u, hint Type) Type {
	switch {
	case t == u:
		return t
	case hint != "" && c.becomes(t, hint) && c.becomes(u, hint):
		return hint
	case t == nothing || u == nothing:
		if t == nothing {
			t = u
		}
		if t.num() == Number || t == Boolean || t.isFixed() || c.glyphs[string(t)] != nil {
			return ""
		}
		return t.base() + "?"
	case c.becomes(t, u):
		return u
	case c.becomes(u, t):
		return t
	}
	return ""
}

func (c *checker) binary(op string, l, r Type, pos Pos) Type {
	if op == "===" || op == "!==" {
		if t, ok := c.compare(op, l, r, pos); ok {
			return t
		}
	} else if op != "+" || l != String && r != String {
		c.solid(pos, l)
		c.solid(pos, r)
	}

	switch op {
	case "+":
		if l == String || r == String {
			return String
		}
	case "===", "!==":
		if l == Mat4 && r == Mat4 {
			fail(pos, "cannot compare float4x4; compare its rows: a.row(0) === b.row(0)")
		}
		if l == r {
			return Boolean
		}
		fail(pos, "cannot compare %s with %s", l, r)
	case "<", ">", "<=", ">=":
		if l.isNumbers() || r.isNumbers() {
			return c.gridBinary(op, l, r, pos)
		}
		if l == r && (l == Number || l == String) {
			return Boolean
		}
		fail(pos, "cannot compare %s with %s", l, r)
	}
	if l.isFixed() || r.isFixed() {
		return c.smallBinary(op, l, r, pos)
	}
	if op == "@" || l.isNumbers() || r.isNumbers() {
		return c.gridBinary(op, l, r, pos)
	}
	if l != Number || r != Number {
		fail(pos, "operator '%s' cannot be applied to %s and %s", op, l, r)
	}
	if op == "**" {
		c.mathUsed["pow"] = true
	}
	return Number
}

// warnRelic notes that a ritual marked with @relic is used, unless by another one.
func (c *checker) warnRelic(f *Func, pos Pos) {
	user := c.fn
	for user.outer != nil {
		user = user.outer
	}
	if f.relic == nil || user.relic != nil {
		return
	}
	text := "'" + f.Name + "' is a relic"
	if *f.relic != "" {
		text += ": " + *f.relic
	}
	c.prog.warn(pos, text).Relic = true
}

// isNamespace recognizes objects such as Math, JSON and console, unless shadowed.
func (c *checker) isNamespace(e Expr, name string) bool {
	id, ok := e.(*Ident)
	return ok && id.Name == name && c.lookup(name, id.Pos) == nil
}

func (c *checker) args(e *Call, types ...Type) {
	c.argRange(e, len(types), types...)
}

func (c *checker) argRange(e *Call, min int, types ...Type) {
	if len(e.Args) < min || len(e.Args) > len(types) {
		fail(e.Pos, "wrong number of arguments: expected %d, got %d", len(types), len(e.Args))
	}
	for i, a := range e.Args {
		c.need(a, types[i])
	}
}

// formats are what imprint and reveal write and read. They are only names there.
var formats = map[string]string{"json": "JSON", "toml": "TOML", "csv": "CSV", "safetensors": "SAFETENSORS"}

// Rituals of JavaScript and of older versions, with what to write instead.
var formatOther = map[string]string{"parse": "reveal", "unpack": "reveal", "stringify": "imprint", "imprint": "imprint", "pack": "imprint"}

// oldFormat explains what to write instead of JSON.parse and so on.
func oldFormat(pos Pos, object, name string) {
	format := strings.ToLower(object)
	if now := formatOther[name]; now != "" {
		fail(pos, "'%s.%s' is spelled '%s(%s, ...)' in ritual", object, name, now, format)
	}
	fail(pos, "%s.%s is not supported; there are imprint(%s, value) and reveal(%s, text)", object, name, format, format)
}

// written checks imprint(json, value) and reveal(json, text). In value |> imprint(json),
// the value comes first.
func (c *checker) written(e *Call, name string, hint Type) Type {
	if e.Piped && len(e.Args) > 1 {
		e.Args[0], e.Args[1] = e.Args[1], e.Args[0]
	}
	what := "value"
	if name == "reveal" {
		what = "text"
	}
	var id *Ident
	if len(e.Args) > 0 {
		id, _ = e.Args[0].(*Ident)
	}
	if id == nil || formats[id.Name] == "" {
		fail(e.Pos, "%s needs a format: %s(json, %s), or toml, csv or safetensors", name, name, what)
	}
	e.Args = e.Args[1:]
	if len(e.Args) != 1 && (id.Name != "csv" || len(e.Args) != 2) {
		fail(e.Pos, "%s takes one %s after the format: %s(%s, %s)", name, what, name, id.Name, what)
	}
	if name == "reveal" {
		return c.format(e, formats[id.Name], "parse", hint)
	}
	return c.format(e, formats[id.Name], "imprint", hint)
}

// mirror checks mirror(x), which copies x and everything in it. What cannot be changed
// in place needs no copy, and arrays of numbers have one already.
func (c *checker) mirror(e *Call, hint Type) Type {
	if len(e.Args) != 1 {
		fail(e.Pos, "mirror() takes exactly one argument")
	}
	x := e.Args[0]
	t := c.expr(x, hint)
	switch {
	case t.num() == Number || t == Boolean || t.isFixed() || t.base() == String || t == nothing || c.glyphs[string(t)] != nil:
		e.Flow = &Flow{Out: x}
		e.From = x.from()
		return t
	case t.isNumbers():
		e.Callee, e.Args = &Member{exprBase: exprBase{Pos: e.Pos}, X: x, Name: "copy", Glyph: -1, Field: -1}, nil
		return c.gridMethod(e, t, "copy")
	}
	e.Builtin = "mirror"
	c.formats["MIRROR"] = true
	return t
}

// format checks the rest of these: the value, and what a text becomes.
func (c *checker) format(e *Call, format, name string, hint Type) Type {
	e.Builtin = format + "." + name
	defer func() {
		t := hint
		if name == "imprint" {
			t = e.Args[0].typ()
		}
		c.noTomes(t, e.Pos, "become "+format)
	}()
	text := String
	if format == "SAFETENSORS" {
		text = "byte[]"
	}
	if format != "JSON" {
		c.formats[format] = true
	}
	if len(e.Args) == 2 {
		by, ok := e.Args[1].(*StrLit)
		if !ok || len(by.Val) != 1 || !strings.ContainsRune(",;|:\t", rune(by.Val[0])) {
			fail(e.Args[1].position(), "the separator must be one of \",\", \";\", \"|\", \":\" and \"\\t\"")
		}
		c.need(by, String)
	}
	if name == "imprint" {
		c.formatType(e.Args[0].position(), format, c.expr(e.Args[0], ""))
		return text
	}
	if hint == "" || hint == Void {
		fail(e.Pos, "say what this should become: immortal x: SomeType = reveal(%s, ...)", strings.ToLower(format))
	}
	c.formatType(e.Pos, format, hint)
	c.need(e.Args[0], text)
	c.mayFalter(e.Pos, String, "reveal("+strings.ToLower(format)+")")
	return hint
}

// formatType rejects types that a format cannot express.
func (c *checker) formatType(pos Pos, format string, t Type) {
	plain := func(t Type) bool {
		return t.num() == Number || t == String || t == Boolean || c.glyphs[string(t)] != nil
	}
	switch format {
	case "SAFETENSORS":
		if inner := strings.TrimSuffix(string(t), "[]"); c.archetypes[inner] == nil {
			fail(pos, "safetensors hold an archetype with names for the matrices, not %s", t)
		}

		c.tensors, c.formats["FLOAT"] = true, true // for byte[] and for numbers in general
	case "TOML":
		if c.archetypes[string(t)] == nil {
			fail(pos, "TOML always holds an archetype, not %s", t)
		}
	case "CSV":
		if t.isGrid() && t.rank() == 2 {
			return
		}
		row := t.elem()
		r := c.archetypes[string(row)]
		if !t.isArray() || r == nil && !(row.isArray() && plain(row.elem())) {
			fail(pos, "CSV holds an array of archetypes, or rows such as words[][], not %s", t)
		}
		if r != nil {
			for _, f := range r.Fields {
				if !plain(f.Type) {
					fail(pos, "'%s' does not fit in a cell of CSV: it is %s", f.Name, f.Type)
				}
			}
		}
	}
}

// call checks a call. The hint is the type that is wanted, or ""; only
// reveal(json, text) and the like depend on it.
func (c *checker) call(e *Call, hint Type) Type {
	c.unpipe(e)
	if id, ok := e.Callee.(*Ident); ok && id.Name == " tome" {
		return c.tomeLit(e, hint)
	}
	switch callee := e.Callee.(type) {
	case *Lambda:
		return c.pipeInto(e, callee, hint)
	case *Ident:
		if v := c.lookup(callee.Name, callee.Pos); v != nil {
			c.prog.study.variable(callee.Pos, v, "")
			fail(e.Pos, "'%s' is not a ritual", callee.Name)
		}
		if f := c.funcs[c.prog.key(callee.Name, callee.Pos)]; f != nil {
			e.Fn = f
			c.prog.study.ritual(callee.Pos, callee.Name, f)
			c.warnRelic(f, callee.Pos)
			var types []Type
			for _, p := range f.Params {
				types = append(types, p.Type)
			}
			c.args(e, types...)
			if f.Falters != "" {
				c.mayFalter(e.Pos, f.Falters, "'"+f.Name+"'")
			}
			return e.readFrom(f.Result)
		}
		if list := c.templates(callee.Name, callee.Pos); list != nil {
			c.prog.study.generic(callee.Pos, callee.Name, list[0])
			return c.templated(e, list, 0)
		}
		c.prog.study.builtin(callee.Pos, callee.Name, callee.Name)
		if callee.Name == "imprint" || callee.Name == "reveal" {
			return c.written(e, callee.Name, hint)
		}
		if callee.Name == "mirror" {
			return c.mirror(e, hint)
		}
		if t, ok := c.flow(e, hint); ok {
			return t
		}
		if callee.Name == "transmute" || callee.Name == "condense" {
			return c.formula(e, callee.Name)
		}
		switch callee.Name {
		case "einsum":
			c.tensors = true
			return c.einsum(e)
		case "recall":
			return c.recall(e)
		}
		if callee.Pos.File == c.prog.ready && c.prog.ready > 0 {
			switch callee.Name {
			case "$flip", "$stack", "$like", "$keep", "$shrunk":
				return c.shaped(e, callee.Name)
			case "$patches": // its arguments are fine
				e.Builtin = "grid.patches"
				c.args(e, "float[,,,]", Number, Number, Number, Number)
				return "float[,]"
			case "$packed", "$unpacked":
				e.Builtin = "grid." + callee.Name[1:]
				if callee.Name == "$packed" {
					c.args(e, "float[,]", "int[]", "float[]", Number, Number, Number)
				} else {
					c.args(e, "int[]", "float[]", Number, Number, Number)
				}
				return "float[,]"
			case "$onCard": // no here, but shaders have the other half of an ask
				e.Builtin = "$onCard"
				c.args(e)
				return Boolean
			case "$swap": // puts a number into a list where other rounds do the same, and gives what was there
				e.Builtin = "$swap"
				c.args(e, "int[]", Number, Number)
				return Number
			case "$hit": // what triangles left in a pixel; see shaders.go
				e.Builtin = "$hit"
				c.args(e, "float4[]", Number, Number, Number, Number)
				return "float4"
			case "$behold":
				e.Builtin = "$behold"
				c.args(e, "float4[]", Number)
				c.beholds = true
				for _, f := range c.prog.Funcs {
					if f.Exported && f.Name == "showOn" {
						fail(f.Pos, "a program with behold() gives JavaScript a showOn(canvas) already; this ritual needs another name")
					}
				}
				return Void
			}
		}
		if callee.Name == "slumber" {
			e.Builtin = "slumber"
			c.args(e, Number)
			return Void
		}
		if callee.Name == "String" {
			if len(e.Args) != 1 {
				fail(e.Pos, "String() takes exactly one argument")
			}
			e.Builtin = "String"
			c.expr(e.Args[0], "")
			return String
		}
		if callee.Name == "tell" {
			e.Builtin = "tell"
			for i, a := range e.Args {
				if t := c.expr(a, ""); t != artifact && c.archetypes[string(t)] != nil && !holdsTome(t, c.fields, map[Type]bool{}) {
					c.formats["TOML"] = true
					e.Args[i] = &Call{exprBase: exprBase{Pos: a.position(), T: String}, Args: []Expr{a}, Builtin: "$toml"}
				}
			}
			return Void
		}
		if callee.Name == "Number" {
			e.Builtin = "Number"
			c.args(e, String)
			return Number
		}
		if callee.Name == "isNaN" {
			e.Builtin = "isNaN"
			c.args(e, Number)
			return Boolean
		}
		if t := Type(callee.Name); t.isVec() {
			e.Builtin = "pack"
			return c.pack(e.Pos, t, e.Args, false)
		} else if t == Mat4 {
			e.Builtin = "pack"
			c.tensors = true
			return c.packMatrix(e)
		}
		if t := c.learningCall(e, callee.Name); t != "" {
			c.tensors = true // for memory in loops
			return t
		}
		if t := c.gridCall(e, callee.Name); t != "" {
			return t
		}
		if list := c.readyMade(callee.Name); list != nil && (callee.Name[0] != '$' || callee.Pos.File == c.prog.ready) {
			c.prog.study.generic(callee.Pos, callee.Name, list[0])
			c.prog.useReady(map[string]string{"vision": vision, "pack": packed, "neighbours": nearby, "scene": scene}[callee.Name], callee.Pos)
			return c.templated(e, list, 0)
		}
		fail(e.Pos, "no ritual is named '%s'", callee.Name)
	case *Member:
		name := callee.Name
		if c.prog.study.here(name) {
			c.prog.study.offerMembers(c, callee.X)
		}
		c.prog.study.method(callee) // for map and the like, which are gone after this
		if c.isNamespace(callee.X, "console") {
			if name != "log" {
				fail(e.Pos, "console.%s is not supported", name)
			}
			e.Builtin = "console.log"
			for _, a := range e.Args {
				c.expr(a, "")
			}
			return Void
		}
		if c.isNamespace(callee.X, "String") {
			if name != "fromCharCode" {
				fail(e.Pos, "String.%s is not supported", name)
			}
			e.Builtin = "String.fromCharCode"
			if len(e.Args) == 1 && c.expr(e.Args[0], "") == "number[]" {
				return String
			}
			for _, a := range e.Args {
				c.need(a, Number)
			}
			e.Args = []Expr{&ArrayLit{exprBase: exprBase{Pos: e.Pos, T: "number[]"}, Elems: e.Args}}
			return String
		}
		for _, format := range []string{"JSON", "TOML", "CSV", "Safetensors"} {
			if c.isNamespace(callee.X, format) {
				oldFormat(e.Pos, format, name)
			}
		}
		if c.isNamespace(callee.X, "Math") {
			e.Builtin = "Math." + name
			if name == "min" || name == "max" {
				if len(e.Args) == 0 {
					fail(e.Pos, "Math.%s needs at least one argument", name)
				}
				for _, a := range e.Args {
					c.need(a, Number)
				}
				e.From = round32(e.Args...)
				return Number
			}
			arity, host := mathHost[name]
			if !host {
				if mathNative[name] == "" {
					fail(e.Pos, "Math.%s is not supported", name)
				}
				arity = 1
			} else {
				c.mathUsed[name] = true
			}
			types := make([]Type, arity)
			for i := range types {
				types[i] = Number
			}
			c.args(e, types...)
			if t := round32(e.Args...); t == Float && (!host || floatMath[name]) || t != "" && name == "abs" {
				e.From = t
			}
			return Number
		}
		if t, ok := c.flow(e, hint); ok {
			return t
		}
		t := c.expr(callee.X, "")
		c.solid(e.Pos, t)
		c.prog.study.methodOf(callee, t)
		switch {
		case t.isTome():
			return c.tomeCall(e, callee)
		case t == vision && name == "clear":
			c.args(e, "float4")
			return c.onVision(e, callee, "$clear")
		case t == vision && name == "witness":
			c.args(e, "float4[]")
			return c.onVision(e, callee, "$witness")
		case t == nearby && name == "renew":
			if len(e.Args) != 1 {
				fail(e.Pos, "renew() is used like this: near.renew(places)")
			}
			if of := c.expr(e.Args[0], "float3[]"); of != "float2[]" {
				c.want(e.Args[0], "float3[]")
			}
			return c.onVision(e, callee, "$renew")
		case t == scene && name == "move":
			c.args(e, "float3[]")
			return c.onVision(e, callee, "$move")
		case t == scene && name == "trace":
			c.args(e, "float3", "float3")
			return c.onVision(e, callee, "$trace")
		case t == scene && name == "blocked":
			c.args(e, "float3", "float3", Number)
			return c.onVision(e, callee, "$blocked")
		case t == vision && visionMethods[name] != nil:
			return c.drawing(e, callee)
		case t.isArray() && name == "slice" && !t.isNumbers():
			if len(e.Args) != 2 {
				fail(e.Pos, "slice() is used like this: list.slice(from, to)")
			}
			c.need(e.Args[0], Number)
			c.need(e.Args[1], Number)
			e.Flow = &Flow{Out: c.ask("$slice", e.Pos, callee.X, e.Args[0], e.Args[1])}
			return t
		case t.isArray() && name == "sort":
			return c.sorted(e, callee.X)
		case t == String && name == "charCodeAt":
			e.Builtin = "string.charCodeAt"
			c.args(e, Number)
			return Number
		case t == String && name == "substring":
			e.Builtin = "string.substring"
			c.argRange(e, 1, Number, Number)
			return String
		case t == String && slices.Contains([]string{"indexOf", "includes", "startsWith", "endsWith"}, name):
			c.args(e, String)
			call := c.ask("$words_"+name, e.Pos, callee.X, e.Args[0])
			e.Flow = &Flow{Out: call}
			return call.T
		case t.isArray() && (name == "indexOf" || name == "includes"):
			c.args(e, t.elem())
			call := c.ask("$list_"+name, e.Pos, callee.X, e.Args[0])
			e.Flow = &Flow{Out: call}
			return call.T
		case t == String+"[]" && name == "join":
			e.Builtin = "array.join"
			c.argRange(e, 0, String)
			return String
		case t.isArray() && name == "join":
			fail(e.Pos, "join() works with words[]; make them first: list.map(x => `${x}`).join(\", \")")
		case t == String && name == "split":
			e.Builtin = "string.split"
			c.args(e, String)
			return String + "[]"
		case t.isArray() && name == "push":
			e.Builtin = "array.push"
			c.args(e, t.elem())
			return Number
		case t.isArray() && name == "pop":
			e.Builtin = "array.pop"
			c.args(e)
			return t.elem().num()
		case t.isNumbers() || t.isArray() && t.elem().isVec() && name == "fill":
			return c.gridMethod(e, t, name)
		case t == Mat4 && name == "copy":
			e.Builtin = "grid.copy"
			c.args(e)
			return "float[,]"
		case t == Mat4 && name == "row":
			e.Builtin = "grid.row"
			c.args(e, Number)
			return "float4"
		}
		fail(e.Pos, "%s has no method '%s'", t, name)
	}
	fail(e.Pos, "this is not a ritual")
	return ""
}
