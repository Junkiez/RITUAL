package compiler

import (
	"slices"
	"strings"
)

// Sigils give a meaning to operators on archetypes. The types of both sides tell which
// one it is, so an operator becomes a call when it is checked: Unary, Binary and Assign
// then have a Call, and that is what everything after the checker looks at.

// sigilOps are the operators that can be declared; ">" is "<" with its sides swapped.
var sigilOps = []string{"+", "-", "*", "/", "%", "@", "<", "<=", ">=", "<>", "#"}

// isFree reports whether an operator only means what sigils say, for any types.
func isFree(op string) bool { return op == "<>" || op == "#" }

// unarySigil reports whether an operator can also have a single operand.
func unarySigil(op string) bool { return op == "-" || op == "#" }

// Held is an operand that was computed before; the generator sets get. As an argument
// of a Call, it makes sure that everything happens once, and from left to right.
type Held struct {
	exprBase
	get func()
}

// sigilDecl parses: sigil +(a: Vec, b: Vec): Vec { }
func (p *parser) sigilDecl() {
	p.advance()
	op := p.advance()
	switch {
	case op.kind == tPunct && op.text == ">":
		fail(op.pos, "declare '<' instead; a > b is b < a")
	case op.kind == tPunct && (op.text == "===" || op.text == "!==" || op.text == "==" || op.text == "!="):
		fail(op.pos, "'%s' always asks whether both are the same one, so it cannot be a sigil", op.text)
	case op.kind != tPunct || !slices.Contains(sigilOps, op.text):
		fail(op.pos, "a sigil is one of %s, not %s", strings.Join(sigilOps, " "), op.describe())
	}
	f := &Func{Name: op.text, op: op.text, Pos: op.pos, Result: Void}
	f.Params = p.params()
	if n := len(f.Params); n != 2 && !(n == 1 && unarySigil(op.text)) {
		fail(op.pos, "sigil '%s' takes two values, got %d", op.text, n)
	}
	if p.accept(":") {
		f.Result = p.typeName()
		f.explicitResult = true
	}
	switch op.text {
	case "<", "<=", ">=":
		if f.Result != Boolean {
			fail(op.pos, "sigil '%s' has to give a thuth", op.text)
		}
	}
	if f.Result == Void {
		fail(op.pos, "sigil '%s' has to give something: sigil %s(...): type { }", op.text, op.text)
	}
	f.Falters = p.falters()
	p.prog.Funcs = append(p.prog.Funcs, f)
	p.body(f)
}

// title names a ritual or sigil in messages.
func (f *Func) title() string {
	if f.op != "" {
		return "sigil '" + f.Name + "'"
	}
	if f.kind == "archetype" {
		return "archetype '" + f.Name + "'"
	}
	return "ritual '" + f.Name + "'"
}

func sigilKey(op string, operands ...Type) string {
	for _, t := range operands {
		op += " " + string(t.num())
	}
	return op
}

func (c *checker) declareSigil(f *Func) {
	var types []Type
	own, near := false, false
	for _, p := range f.Params {
		types = append(types, p.Type)
		if r := c.archetypes[string(p.Type)]; r != nil && r.Name != artifact {
			own = true
			near = near || r.Pos.File == f.Pos.File
		}
	}
	switch {
	case !own && !isFree(f.op):
		fail(f.Pos, "sigil '%s' needs an archetype of yours on at least one side, because it has a meaning for others already", f.Name)
	case own && !near:
		fail(f.Pos, "sigil '%s' has to be in the same file as one of its archetypes", f.Name)
	case f.Name == "+" && slices.Contains(types, String):
		fail(f.Pos, "'+' with words always joins them, so it cannot be a sigil")
	}
	key := sigilKey(f.op, types...)
	if c.sigils[key] != nil {
		fail(f.Pos, "sigil '%s' is already declared for %s", f.Name, sides(types))
	}
	c.sigils[key] = f
}

func sides(types []Type) string {
	if len(types) == 1 {
		return string(types[0])
	}
	return string(types[0]) + " and " + string(types[1])
}

// overloads reports whether an operator on these types has to be a sigil.
func (c *checker) overloads(op string, operands ...Type) bool {
	if isFree(op) {
		return true
	}
	if !slices.Contains(sigilOps, op) && op != ">" || op == "+" && slices.Contains(operands, String) {
		return false
	}
	return slices.ContainsFunc(operands, func(t Type) bool { return c.archetypes[string(t)] != nil })
}

// listHint is the type for a list such as [1, 2] next to a value of the other type:
// a vector, unless that is an archetype with a sigil for number[].
func (c *checker) listHint(op string, x Expr, other Type, left bool) Type {
	t := literal(x)
	if other.isVec() && t == "float[]" {
		return other
	}
	if own := c.archetypes[string(other)] != nil; other == String || !own && !isGridOp(op) {
		return ""
	} else if own && t != "" {
		a, b := other, t
		if left {
			a, b = b, a
		}
		if c.sigils[sigilKey(op, a, b)] == nil {
			return ""
		}
	}
	return t
}

// invoke makes the call that an operator stands for. The operands are checked.
func (c *checker) invoke(op string, pos Pos, operands ...Expr) *Call {
	args := slices.Clone(operands)
	name := op
	if op == ">" {
		name = "<"
		slices.Reverse(args)
	}
	var types []Type
	for _, a := range args {
		types = append(types, a.typ())
	}
	f := c.sigils[sigilKey(name, types...)]
	if f == nil {
		hint := ""
		if op == ">" {
			hint = ", which '>' needs"
		} else if len(types) == 2 && types[0] != types[1] && c.sigils[sigilKey(name, types[1], types[0])] != nil {
			hint = ", only for " + sides([]Type{types[1], types[0]})
		}
		fail(pos, "there is no sigil '%s' for %s%s", name, sides(types), hint)
	}
	for i, a := range args {
		c.want(a, f.Params[i].Type)
		if op == ">" {
			args[i] = &Held{exprBase: exprBase{Pos: a.position(), T: a.typ()}}
		}
	}
	c.warnRelic(f, pos)
	if f.Falters != "" {
		c.mayFalter(pos, f.Falters, "'"+f.Name+"'")
	}
	call := &Call{exprBase: exprBase{Pos: pos}, Callee: &Ident{Name: f.Name}, Args: args, Fn: f}
	call.T = call.readFrom(f.Result)
	return call
}

// sigilOf returns the call that an operator stands for, or nil.
func sigilOf(e Expr) *Call {
	switch e := e.(type) {
	case *Unary:
		return e.Call
	case *Binary:
		return e.Call
	}
	return nil
}

// sigil emits an operator that is a call.
func (g *generator) sigil(e Expr, call *Call) {
	if b, ok := e.(*Binary); ok && b.Op == ">" {
		defer g.hold(call.Args[1].(*Held), b.L)()
		defer g.hold(call.Args[0].(*Held), b.R)()
	}
	g.value(call)
}

// hold computes x now, for h to give it later. The result frees what that needs.
func (g *generator) hold(h *Held, x Expr) func() {
	val, cell := g.temp(x.typ()), -1
	g.expr(x)
	g.op("local.set", val)
	if g.taping && x.typ().celled() {
		cell = g.temp(Boolean)
		g.loadCell(cell)
	}
	h.get = func() {
		g.op("local.get", val)
		if cell >= 0 {
			g.setCell(cell)
		}
	}
	return func() {
		g.release(x.typ(), val)
		if cell >= 0 {
			g.release(Boolean, cell)
		}
	}
}

// sigilWaiting does the same as sigil in a ritual that waits.
func (g *generator) sigilWaiting(e Expr, call *Call) Expr {
	if b, ok := e.(*Binary); ok && b.Op == ">" {
		l := g.flat(b.L)
		x := *call
		x.Args = []Expr{g.flat(b.R), l}
		return g.flatValue(&x)
	}
	return g.flatValue(call)
}
