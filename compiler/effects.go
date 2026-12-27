package compiler

import "strings"

// Failures (falter, salvage), cleanup (bury) and concurrency (coven, clash):
// syntax and types. See waiting.go for how rituals wait.

// ---- Syntax ----

// ready holds enchantments that every program can use, by name and number of
// values. "clash $first ms" also ends when an arm falters, and its last arm has to
// finish within that time, even if it never waits.
var ready = map[string]map[int]string{
	"retry": {
		1: `enchantment retry(times) {
			chant (mortal i = 1; i < times; i++) { give unleash() salvage { continue; }; }
			give unleash();
		}`,
		2: `enchantment retry(times, pause) {
			chant (mortal i = 1; i < times; i++) {
				give unleash() salvage { slumber(pause); pause *= 2; continue; };
			}
			give unleash();
		}`,
	},
	"repeat": {
		1: `enchantment repeat(times) {
			chant (mortal i = 1; i < times; i++) unleash();
			give unleash();
		}`,
		2: `enchantment repeat(times, pause) {
			chant (mortal i = 1; i < times; i++) { unleash(); slumber(pause); }
			give unleash();
		}`,
	},
	"timeout": {
		1: "enchantment timeout(ms) { give clash $first ms { { slumber(ms); falter `took longer than ${ms} ms`; } unleash(); }; }",
		2: `enchantment timeout(ms, why: falters) { give clash $first ms { { slumber(ms); falter why; } unleash(); }; }`,
	},
}

// readyMade returns a ready-made enchantment, or nil if there is none by that name.
func readyMade(c charm) *Enchantment {
	versions := ready[c.name]
	if versions == nil {
		return nil
	}
	src, ok := versions[len(c.args)]
	if !ok {
		fail(c.pos, "enchantment '%s' needs 1 or 2 values, got %d", c.name, len(c.args))
	}
	p := &parser{toks: tokenize(src, 0), prog: &Program{Enchantments: map[string]*Enchantment{}}}
	p.enchantmentDecl()
	e := p.prog.Enchantments[c.name]
	e.ready = true
	return e
}

// falters parses the optional "falters Type" of a declaration.
func (p *parser) falters() Type {
	if p.accept("falters") {
		return p.valueType().num()
	}
	return ""
}

// salvage parses what follows "salvage": a value, a block, or (why) and a block.
func (p *parser) salvage(pos Pos, x Expr) Expr {
	s := &Salvage{exprBase: exprBase{Pos: pos}, X: x}
	if p.at("(") && p.toks[p.i+1].kind == tIdent {
		rest := p.toks[p.i+2:]
		if len(rest) > 1 && rest[0].kind == tPunct && rest[0].text == ")" && rest[1].kind == tPunct && rest[1].text == "{" {
			p.advance()
			s.Why = &Declarator{Name: p.cur().text, Pos: p.cur().pos}
			p.advance()
			p.advance()
		}
	}
	if p.at("{") {
		s.Body = &Block{p.block()}
	} else {
		s.Else = p.ternary()
	}
	return s
}

// coven parses what follows "coven" or "clash":
//
//	{ arm; immortal name = arm; { block } }
//	(immortal x of array) arm
//
// with an optional limit in front.
func (p *parser) coven(pos Pos, clash bool) Expr {
	c := &Coven{exprBase: exprBase{Pos: pos}, Clash: clash}
	if t := p.cur(); t.kind == tIdent && t.text == "$first" {
		c.First = true
		p.advance()
	}
	if !p.at("{") && !p.at("(") {
		c.Limit = p.primary()
	}
	arm := func() *Arm {
		f := &Func{Name: "$arm", Pos: p.cur().pos, Result: Void, explicitResult: true, outer: p.fn, waits: true}
		p.fn = f
		if p.at("{") {
			f.Body = p.block()
		} else {
			x := p.expr()
			f.Body = []Stmt{&Return{x.position(), x}}
		}
		p.fn = f.outer
		return &Arm{Fn: f}
	}
	if p.accept("(") {
		c.LoopConst = p.at("immortal")
		if !p.accept("mortal") {
			p.expect("immortal")
		}
		n := p.ident()
		c.Loop = &Declarator{Name: n.text, Pos: n.pos}
		if p.accept(":") {
			c.Loop.Type = p.valueType()
		}
		if !p.accept(":=") {
			p.expect("of")
		}
		c.Over = p.expr()
		p.expect(")")
		c.Arms = []*Arm{arm()}
		return c
	}
	p.expect("{")
	for !p.at("}") {
		if p.accept(";") {
			continue
		}
		if !p.at("mortal") && !p.at("immortal") {
			block := p.at("{")
			c.Arms = append(c.Arms, arm())
			if !block {
				p.semicolon()
			}
			continue
		}
		if clash {
			fail(p.cur().pos, "a clash has only one winner; name it outside: immortal winner = clash { ... }")
		}
		isConst := p.advance().text == "immortal"
		n := p.ident()
		d := &Declarator{Name: n.text, Pos: n.pos}
		if p.accept(":") {
			d.Type = p.valueType()
		}
		p.expect("=")
		a := arm()
		a.Decl, a.Const = d, isConst
		c.Arms = append(c.Arms, a)
		p.semicolon()
	}
	p.expect("}")
	if len(c.Arms) == 0 {
		fail(pos, "a %s needs at least one arm", c.word())
	}
	return c
}

func (e *Coven) word() string {
	if e.Clash {
		return "clash"
	}
	return "coven"
}

// ---- Types ----

// catch collects what can falter inside the left side of a salvage.
type catch struct {
	falters Type
	mixed   bool
}

// mayFalter records that something called name can falter with t at this point.
func (c *checker) mayFalter(pos Pos, t Type, name string) {
	f := c.fn
	switch {
	case c.catch != nil:
		if c.catch.falters == "" {
			c.catch.falters = t
		} else if c.catch.falters != t {
			c.catch.mixed = true
		}
		return
	case c.burying:
		fail(pos, "%s may falter inside 'bury', where nobody can handle it: add salvage", name)
	case f.outer != nil:
		if f.Falters == "" {
			f.Falters = t
		} else if f.Falters != t {
			fail(pos, "one arm can only falter with one type, got %s and %s", f.Falters, t)
		}
		return
	case f.Falters == t:
		return
	case f.Falters != "":
		fail(pos, "%s may falter with %s, but %s falters with %s: add salvage", name, t, f.title(), f.Falters)
	case f.kind != "" || f.Name == "$main":
		fail(pos, "%s may falter with %s: add salvage", name, t)
	}
	fail(pos, "%s may falter with %s: add salvage, or let the ritual falter too: ritual %s(...) falters %s", name, t, f.Name, t)
}

func (c *checker) falter(s *Falter) {
	t := c.expr(s.X, c.fn.Falters)
	f := c.fn
	if c.catch == nil && f.outer == nil && !c.burying && f.Falters != t {
		switch {
		case f.Name == "$main" || f.kind == "curse":
			fail(s.Pos, "only a ritual can falter; use doom here")
		case f.kind == "archetype" && f.Falters == "":
			fail(s.Pos, "'evoke' only falters if a ward of the archetype does; use doom here")
		case f.Falters != "":
			fail(s.X.position(), "%s falters with %s, not %s", f.title(), f.Falters, t)
		}
		what := "ritual"
		if f.kind != "" {
			what = f.kind
		}
		fail(s.Pos, "%s '%s' has to say that it falters: %s %s(...) falters %s", what, f.Name, what, f.Name, t)
	}
	c.mayFalter(s.Pos, t, "this")
}

func (c *checker) salvage(e *Salvage, hint Type) Type {
	outer := c.catch
	c.catch = &catch{}
	t := c.any(e.X, hint)
	got := c.catch
	c.catch = outer
	if got.falters == "" {
		fail(e.Pos, "nothing here can falter, so there is nothing to salvage")
	}
	if e.Body == nil {
		u := c.any(e.Else, t)
		if e.Stmt {
			return Void
		}
		if u != t {
			if j := c.joined(t, u, hint); j != "" {
				return j
			}
			fail(e.Pos, "both sides of 'salvage' must have the same type, got %s and %s", t, u)
		}
		return t
	}
	c.push()
	if e.Why != nil {
		if got.mixed {
			fail(e.Why.Pos, "these falter with different types; salvage them one by one to know why")
		}
		e.Why.Var = c.declare(e.Why.Name, e.Why.Pos, got.falters, true)
	}
	c.stmt(e.Body)
	c.pop()
	if e.Stmt {
		return Void
	}
	if t != Void && !diverts(e.Body) {
		fail(e.Pos, "a value is needed here: end this salvage with give, falter, continue, banish or doom, or salvage with a value")
	}
	return t
}

// in returns the variable that code in f sees as v. An arm of a coven gets its
// own copy of the variables around it.
func (v *Var) in(f *Func) *Var {
	if v.Global || v.fn == f {
		return v
	}
	from := v.in(f.outer)
	for _, cp := range f.captures {
		if cp.from == from {
			return cp.to
		}
	}
	to := &Var{Name: v.Name, Type: v.Type, Const: v.Const, Index: len(f.locals), fn: f, captured: true, value: v.value, pos: v.pos, broken: v.broken}
	f.locals = append(f.locals, v.Type)
	f.captures = append(f.captures, capture{from, to})
	return to
}

func (c *checker) arm(a *Arm) {
	fn, loops, caught, burying := c.fn, c.loops, c.catch, c.burying
	f := a.Fn
	if a.Decl != nil {
		f.hint = a.Decl.Type
	}
	c.fn, c.loops, c.catch, c.burying = f, 0, nil, false
	c.push()
	c.stmts(f.Body)
	c.pop()
	c.fn, c.loops, c.catch, c.burying = fn, loops, caught, burying
	ends := terminates(&Block{f.Body})
	if f.Result != Void && !ends {
		fail(f.Pos, "this arm must give %s on every path", f.Result)
	}
	f.never = !f.given && ends
	c.arms = append(c.arms, f)
}

func (c *checker) coven(e *Coven) Type {
	if e.Limit != nil {
		c.need(e.Limit, Number)
	}
	if e.Loop != nil {
		t := c.expr(e.Over, e.Loop.Type+"[]")
		if !t.isArray() {
			fail(e.Over.position(), "a %s needs an array to go over, got %s", e.word(), t)
		}
		if e.Loop.Type != "" && e.Loop.Type != t.elem() && e.Loop.Type != t.elem().num() {
			fail(e.Loop.Pos, "the array holds %s, not %s", t.elem(), e.Loop.Type)
		}
		c.push()
		e.Loop.Var = c.declare(e.Loop.Name, e.Loop.Pos, t.elem(), e.LoopConst)
		c.arm(e.Arms[0])
		c.pop()
	} else {
		for _, a := range e.Arms {
			c.arm(a)
		}
	}

	var falters Type
	some, all := false, true
	for _, a := range e.Arms {
		t := a.Fn.Falters
		if t == "" {
			all = false
			continue
		}
		some = true
		if falters != "" && falters != t {
			fail(a.Fn.Pos, "the arms of a %s must falter with the same type, got %s and %s", e.word(), falters, t)
		}
		falters = t
	}
	if some && (all || !e.Clash || e.First) {
		e.falters = falters
		c.mayFalter(e.Pos, falters, "this "+e.word())
	}

	// The common type of the arms; an arm that never gives anything fits all.
	var common Type
	same, named := true, false
	for _, a := range e.Arms {
		named = named || a.Decl != nil
		if a.Fn.never {
			continue
		}
		if common == "" {
			common = a.Fn.Result
		} else if common != a.Fn.Result {
			same = false
			if e.Clash {
				fail(a.Fn.Pos, "the arms of a clash must give the same type, got %s and %s", common, a.Fn.Result)
			}
		}
	}
	if common == "" {
		common = Void
	}
	if e.Clash {
		return common
	}
	if named {
		if !e.Stmt {
			fail(e.Pos, "a coven that names its results is a statement, not a value")
		}
		for _, a := range e.Arms {
			if d := a.Decl; d != nil {
				t := a.Fn.Result
				if t == Void {
					fail(a.Fn.Pos, "this ritual gives nothing back")
				}
				if d.Type != "" && d.Type.num() != t {
					fail(a.Fn.Pos, "expected %s, got %s", d.Type, t)
				}
				if d.Type != "" {
					t = d.Type
				}
				d.Var = c.declare(d.Name, d.Pos, t, a.Const)
			}
		}
		return Void
	}
	if !same || common == Void {
		return Void
	}
	return common + "[]"
}

// giveFromArm handles "give" in an arm, whose result is not declared.
func (c *checker) giveFromArm(s *Return) {
	f, t := c.fn, Void
	if s.X != nil {
		hint := f.hint
		if f.given {
			hint = f.Result
		}
		t = c.any(s.X, hint)
	}
	if want := f.hint; !f.given && want != "" && c.becomes(t, want) || f.given && c.becomes(t, f.Result) {
		if f.given {
			want = f.Result
		}
		t = want
	}
	if f.given && t != f.Result {
		fail(s.Pos, "this arm gives both %s and %s", f.Result, t)
	}
	f.given, f.Result = true, t
}

// ---- Analysis ----

// diverts reports whether control never continues after s, not even in a loop.
func diverts(s Stmt) bool {
	switch s := s.(type) {
	case *Branch:
		return true
	case *Block:
		for _, x := range s.Body {
			if diverts(x) {
				return true
			}
		}
		return false
	case *If:
		return s.Else != nil && diverts(s.Then) && diverts(s.Else)
	}
	return terminates(s)
}

// hasBreak looks for a "banish" that belongs to the enclosing loop. It may
// also be in a salvage, in the middle of an expression.
func hasBreak(n any) bool {
	parts := children(n)
	switch n := n.(type) {
	case *Branch:
		return !n.Continue
	case *Bury:
		return false
	case *While:
		parts = []any{n.Cond}
	case *DoWhile:
		parts = []any{n.Cond}
	case *For:
		parts = []any{n.Init, n.Cond, n.Post}
	case *ForOf:
		if n.As == nil {
			parts = []any{n.X}
		}
	case *Coven:
		parts = []any{n.Limit, n.Over}
	}
	for _, x := range parts {
		if x != nil && hasBreak(x) {
			return true
		}
	}
	return false
}

// mayWait reports whether running n can suspend the ritual.
func mayWait(n any) bool {
	switch n := n.(type) {
	case nil:
		return false
	case *Coven:
		return true
	case *Pass:
		return n.Fn.waits
	case *Call:
		if n.Fn != nil && n.Fn.waits || n.Builtin == "slumber" {
			return true
		}
	}
	for _, x := range children(n) {
		if mayWait(x) {
			return true
		}
	}
	return false
}

// findWaiting marks every function that may wait, directly or through others.
func (c *checker) findWaiting(p *Program) {
	funcs := append([]*Func{p.Main}, p.Funcs...)
	for changed := true; changed; {
		changed = false
		for _, f := range funcs {
			if !f.waits && mayWait(&Block{f.Body}) {
				f.waits, changed = true, true
			}
		}
	}
	for _, cu := range p.Curses {
		if cu.Fn.waits || mayWait(cu.Cond) {
			fail(cu.Fn.Pos, "a curse cannot wait: it strikes in the middle of other rituals")
		}
	}
	for _, b := range c.buries {
		if mayWait(b.Body) {
			fail(b.Pos, "bury cannot wait")
		}
	}
}

// findStopping marks the functions that may run under a deadline, and those that
// may call themselves.
func (c *checker) findStopping(p *Program) {
	calls := func(f *Func, visit func(*Func)) {
		walk(&Block{f.Body}, func(n any) {
			switch n := n.(type) {
			case *Pass:
				visit(n.Fn)
			case *Call:
				if n.Fn != nil {
					visit(n.Fn)
				}
			case *Coven:
				for _, a := range n.Arms {
					visit(a.Fn)
				}
			}
		})
	}
	var mark func(f *Func)
	mark = func(f *Func) {
		if !f.stops && !f.Declared {
			f.stops = true
			calls(f, mark)
		}
	}
	all := append(append([]*Func{p.Main}, p.Funcs...), c.arms...)
	for _, f := range all {
		walk(&Block{f.Body}, func(n any) {
			if e, ok := n.(*Coven); ok && e.First {
				mark(e.Arms[len(e.Arms)-1].Fn)
			}
		})
	}
	for _, f := range all {
		seen := map[*Func]bool{}
		var visit func(*Func)
		visit = func(callee *Func) {
			f.recurs = f.recurs || callee == f
			if !seen[callee] {
				seen[callee] = true
				calls(callee, visit)
			}
		}
		calls(f, visit)
	}
}

// walk calls visit for a checked statement or expression and all its parts.
func walk(n any, visit func(any)) {
	if n == nil {
		return
	}
	visit(n)
	for _, x := range children(n) {
		walk(x, visit)
	}
}

// children returns the direct parts of a statement or expression. Some may be nil.
func children(n any) []any {
	var out []any
	exprs := func(list []Expr) {
		for _, x := range list {
			out = append(out, x)
		}
	}
	if e, ok := n.(Expr); ok && e.swap() != nil {
		return e.swap().children()
	}
	switch n := n.(type) {
	case *VarDecl:
		for _, d := range n.Decls {
			out = append(out, d.Init)
		}
	case *ExprStmt:
		return []any{n.X}
	case *Block:
		for _, s := range n.Body {
			out = append(out, s)
		}
	case *If:
		return []any{n.Cond, n.Then, n.Else}
	case *While:
		return []any{n.Cond, n.Body}
	case *DoWhile:
		return []any{n.Body, n.Cond}
	case *For:
		return n.paint.calls([]any{n.Init, n.Cond, n.Post, n.Body})
	case *ForOf:
		if n.As != nil {
			return []any{n.As}
		}
		return n.paint.calls([]any{n.X, n.Body})
	case *Return:
		return []any{n.X}
	case *Doom:
		return []any{n.X}
	case *Falter:
		return []any{n.X}
	case *Bury:
		return []any{n.Body}
	case *TemplateLit:
		exprs(n.Parts)
	case *ArrayLit:
		exprs(n.Elems)
	case *Unary:
		if n.Call != nil {
			return []any{n.Call}
		}
		return []any{n.X}
	case *Binary:
		if n.Call != nil && n.Op == ">" { // the call has them as Held
			return []any{n.L, n.R, n.Call}
		}
		if n.Call != nil {
			return []any{n.Call}
		}
		return []any{n.L, n.R}
	case *Logical:
		return []any{n.L, n.R}
	case *Is:
		return []any{n.X}
	case *Ternary:
		return []any{n.Cond, n.Then, n.Else}
	case *Assign:
		if n.Call != nil {
			return []any{n.Target, n.Call}
		}
		return []any{n.Target, n.Value}
	case *Update:
		return []any{n.Target}
	case *Index:
		out = append(out, n.X, n.I)
		exprs(n.More)
	case *Member:
		if n.Flow != nil {
			return n.Flow.children()
		}
		return []any{n.X}
	case *CharmArg:
		return []any{n.X}
	case *ArchetypeLit:
		for _, f := range n.Fields {
			out = append(out, f.Value)
		}
	case *Call:
		if n.Flow != nil {
			return n.Flow.children()
		}
		if m, ok := n.Callee.(*Member); ok && !strings.HasPrefix(n.Builtin, "Math.") {
			out = append(out, m.X)
		}
		exprs(n.Args)
	case *Salvage:
		out = append(out, n.X, n.Else)
		if n.Body != nil {
			out = append(out, n.Body)
		}
	case *Coven:
		out = append(out, n.Limit, n.Over)
		for _, a := range n.Arms {
			out = append(out, &Block{a.Fn.Body})
		}
	}
	return out
}
