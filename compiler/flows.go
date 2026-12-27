package compiler

import (
	"slices"
)

// Flows: range(10).filter(n => n % 2).map(n => n * n), and chants over them.
//
// Functions such as n => n * n are not values. Everything from the source to the end
// becomes one loop with the bodies of the functions in it, like one written by hand:
// no calls, and no arrays for the steps in between. Each element goes all the way
// before the next one starts.

type (
	// Lambda is a function given to a step of a flow: (x, i) => x * i
	Lambda struct {
		exprBase
		Params []*Declarator
		Body   Expr

		toks  []token // of the body, for expand.go
		types map[string]Type
	}
	// Flow is what the checker makes of a flow: statements, and then its value.
	Flow struct {
		Body []Stmt
		Out  Expr
	}
)

// flowEnds are the methods that end a flow, and what they need.
var flowEnds = map[string]string{
	"reduce":    "reduce((sum, x) => sum + x, 0)",
	"some":      "some(x => x > 0)",
	"every":     "every(x => x > 0)",
	"findIndex": "findIndex(x => x > 0)",
}

// flowOther are methods that JavaScript has, with what to write instead.
var flowOther = map[string]string{
	"forEach": "write: chant (immortal x := list) { }",
	"find":    "use findIndex(), which gives -1 if there is none",
	"flatMap": "use two chants",
}

// lambda parses a function in front of the parser, if there is one.
func (p *parser) lambda() *Lambda {
	arrow := func(i int) bool { return i < len(p.toks) && p.toks[i].kind == tPunct && p.toks[i].text == "=>" }
	l := &Lambda{exprBase: exprBase{Pos: p.cur().pos}}
	param := func() {
		n := p.ident()
		d := &Declarator{Name: n.text, Pos: n.pos}
		if p.accept(":") {
			d.Type = p.valueType()
		}
		l.Params = append(l.Params, d)
	}
	switch {
	case p.cur().kind != tPunct && arrow(p.i+1):
		n := p.ident()
		l.Params = []*Declarator{{Name: n.text, Pos: n.pos}}
	case p.at("("):
		depth, i := 0, p.i
		for ; i < len(p.toks); i++ {
			if t := p.toks[i]; t.kind != tPunct {
				continue
			} else if t.text == "(" {
				depth++
			} else if t.text == ")" {
				if depth--; depth == 0 {
					break
				}
			}
		}
		if !arrow(i + 1) {
			return nil
		}
		p.advance()
		for !p.at(")") {
			param()
			if !p.accept(",") {
				break
			}
		}
		p.expect(")")
	default:
		return nil
	}
	p.expect("=>")
	if p.at("{") {
		fail(p.cur().pos, "after => comes one expression; for more, write a ritual and give its name instead")
	}
	start := p.i
	l.Body = p.expr()
	l.toks, l.types = p.toks[start:p.i], p.types
	return l
}

// ---- Parts that are checked already ----

// hidden makes a local variable without a name.
func (c *checker) hidden(t Type) *Var {
	c.fn.locals = append(c.fn.locals, t)
	return &Var{Name: " ", Type: t, fn: c.fn, Index: len(c.fn.locals) - 1}
}

func useVar(v *Var) Expr {
	e := &Ident{Name: v.Name, Var: v}
	e.T = e.readFrom(v.Type)
	return e
}

func numLit(n float64) Expr { return &NumLit{exprBase{T: Number}, n} }

func setTo(v *Var, value Expr) Stmt {
	return &VarDecl{Decls: []*Declarator{{Name: v.Name, Type: v.Type, Init: value, Var: v}}}
}

func binaryOf(op string, l, r Expr) Expr {
	t := Number
	if op == "<" || op == ">" {
		t = Boolean
	}
	return &Binary{exprBase: exprBase{T: t}, Op: op, L: l, R: r}
}

func addTo(v *Var, value Expr) Expr {
	if n, ok := value.(*NumLit); ok && n.Val == 1 {
		return &Update{exprBase{T: Number}, "+", true, useVar(v)}
	}
	return &Assign{exprBase: exprBase{T: Number}, Op: "+", Target: useVar(v), Value: value}
}

func flowCall(pos Pos, f *Flow) *Call {
	e := &Call{exprBase: exprBase{Pos: pos}, Flow: f}
	e.T = e.readFrom(f.Out.typ())
	return e
}

// ---- Checking ----

// pipe is a flow whose source has been checked, but not its steps.
type pipe struct {
	pos    Pos
	before []Stmt // to run first
	from   *Var   // the array, or nil for a range
	array  Type
	limits [3]func() Expr // for a range: from, to and step
	near   *Var           // for near.around(place): both of them
	place  *Var
	steps  []*Call // map and filter
}

// isFlow reports whether e is a range, or ends with map or filter.
func (c *checker) isFlow(e Expr) bool {
	call, ok := e.(*Call)
	if !ok || call.Flow != nil {
		return false
	}
	c.unpipe(call)
	switch callee := call.Callee.(type) {
	case *Ident:
		return callee.Name == "range" && !c.has("range", callee.Pos)
	case *Member:
		c.prog.study.method(callee)
		return callee.Name == "map" || callee.Name == "filter" || callee.Name == "around"
	}
	return false
}

// pipe checks the source of a flow. The hint is the type wanted for the source if
// it has no steps.
func (c *checker) pipe(e Expr, hint Type) *pipe {
	p := &pipe{pos: e.position()}
	for {
		call, ok := e.(*Call)
		if !ok || !c.isFlow(e) {
			break
		}
		m, ok := call.Callee.(*Member)
		if !ok {
			slices.Reverse(p.steps)
			c.rangeOf(p, call)
			return p
		}
		if m.Name == "around" {
			slices.Reverse(p.steps)
			c.around(p, call, m)
			return p
		}
		p.steps = append(p.steps, call)
		e = m.X
	}
	slices.Reverse(p.steps)
	if len(p.steps) > 0 {
		hint = ""
	}
	p.array = c.expr(e, hint)
	made := false
	if x, ok := e.(*Index); ok {
		made = x.Make != ""
	}
	for len(p.steps) > 0 && (p.array.isGrid() || made) && p.steps[0].Callee.(*Member).Name == "map" {
		e = c.gridMap(e, p.array, p.steps[0], made)
		p.array, p.steps, made = e.typ(), p.steps[1:], false
	}
	if p.array.isGrid() && len(p.steps) > 0 {
		fail(p.steps[0].Pos, "a %s only has map(); for its rows, start with range(m.rows)", p.array)
	}
	if !p.array.isArray() && !p.array.isGrid() {
		name := "this"
		if len(p.steps) > 0 {
			name = p.steps[0].Callee.(*Member).Name + "()"
		}
		fail(e.position(), "%s needs an array or a range, got %s", name, p.array)
	}
	p.from = c.hidden(p.array)
	p.before = append(p.before, setTo(p.from, e))
	return p
}

// around is for near.around(place), the numbers of what is near.
func (c *checker) around(p *pipe, e *Call, m *Member) {
	if t := c.expr(m.X, ""); t != nearby {
		fail(e.Pos, "around() finds what is near a place, and needs neighbours, not %s; make them with neighbours(places, reach)", t)
	}
	if len(e.Args) != 1 {
		fail(e.Pos, "around() is used like this: near.around(place)")
	}
	if t := c.expr(e.Args[0], "float3"); t != "float2" {
		c.want(e.Args[0], "float3")
	}
	p.near, p.place = c.hidden(nearby), c.hidden("float3")
	p.before = append(p.before, setTo(p.near, m.X), setTo(p.place, c.ask("$space", e.Pos, e.Args[0])))
}

func (c *checker) rangeOf(p *pipe, e *Call) {
	if len(e.Args) < 1 || len(e.Args) > 3 {
		fail(e.Pos, "range() is used like this: range(10), range(from, to) or range(from, to, step)")
	}
	keep := func(x Expr) func() Expr {
		c.need(x, Number)
		if n, ok := x.(*NumLit); ok {
			return func() Expr { return numLit(n.Val) }
		}
		v := c.hidden(Number)
		p.before = append(p.before, setTo(v, x))
		return func() Expr { return useVar(v) }
	}
	one := func(n float64) func() Expr { return func() Expr { return numLit(n) } }
	switch len(e.Args) {
	case 1:
		p.limits = [3]func() Expr{one(0), keep(e.Args[0]), one(1)}
	case 2:
		p.limits = [3]func() Expr{keep(e.Args[0]), keep(e.Args[1]), one(1)}
	case 3:
		p.limits = [3]func() Expr{keep(e.Args[0]), keep(e.Args[1]), keep(e.Args[2])}
		if n, ok := e.Args[2].(*NumLit); ok && n.Val == 0 {
			fail(n.Pos, "the step of a range cannot be 0")
		}
	}
}

// size is how many elements the source has, about.
func (p *pipe) size() Expr {
	if p.from != nil {
		return &Member{exprBase: exprBase{T: Number}, X: useVar(p.from), Name: "length", Glyph: -1, Field: -1}
	}
	if p.near != nil {
		return numLit(16)
	}
	size := p.limits[1]()
	if n, ok := p.limits[0]().(*NumLit); !ok || n.Val != 0 {
		size = binaryOf("-", size, p.limits[0]())
	}
	if n, ok := p.limits[2]().(*NumLit); !ok || n.Val != 1 {
		size = binaryOf("/", size, p.limits[2]())
	}
	return size
}

func (p *pipe) elem() Type {
	if p.from != nil {
		return p.array.elem()
	}
	return Number
}

// given returns the function that is given to a step. A name stands for a
// function that calls it, with at most "most" values, or "usual" for a built-in one.
func (c *checker) given(e *Call, i, usual, most int) *Lambda {
	name := e.Callee.(*Member).Name
	usage := flowEnds[name]
	if usage == "" {
		usage = map[string]string{"map": "map(x => x * 2)", "filter": "filter(x => x > 0)"}[name]
	}
	want := i + 1
	if name == "reduce" {
		want = 2
	}
	if len(e.Args) != want {
		fail(e.Pos, "%s() is used like this: %s", name, usage)
	}
	if l, ok := e.Args[i].(*Lambda); ok {
		if len(l.Params) > most {
			fail(l.Params[most].Pos, "the function for %s() gets at most %d values", name, most)
		}
		return l
	}
	callee, n := e.Args[i], usual
	switch x := callee.(type) {
	case *Ident:
		if f := c.funcs[c.prog.key(x.Name, x.Pos)]; f != nil && c.lookup(x.Name, x.Pos) == nil {
			n = min(len(f.Params), most)
		} else if list := c.templates(x.Name, x.Pos); list != nil && c.lookup(x.Name, x.Pos) == nil {
			n = min(len(list[0].sketch.Params), most)
		} else if c.lookup(x.Name, x.Pos) != nil {
			fail(x.Pos, "%s() needs a function, like this: %s", name, usage)
		}
	case *Member:
		if !c.isNamespace(x.X, "Math") {
			fail(x.Pos, "%s() needs a function, like this: %s", name, usage)
		}
	default:
		fail(callee.position(), "%s() needs a function, like this: %s", name, usage)
	}
	pos := callee.position()
	call := &Call{exprBase: exprBase{Pos: pos}, Callee: callee}
	l := &Lambda{exprBase: exprBase{Pos: pos}, Body: call}
	for i := range n {
		name := " " + string(rune('a'+i))
		l.Params = append(l.Params, &Declarator{Name: name, Pos: pos})
		call.Args = append(call.Args, &Ident{exprBase: exprBase{Pos: pos}, Name: name})
	}
	return l
}

// param declares a parameter with a value, and returns the statement for that.
func (c *checker) param(d *Declarator, t Type, value Expr) (Stmt, *Var) {
	if d.Type == Int && t == Number { // to count with whole numbers
		t = Int
	}
	if d.Type != "" && d.Type != t && d.Type != t.num() {
		fail(d.Pos, "'%s' is %s, not %s", d.Name, t, d.Type)
	}
	var v *Var
	if d.Name == "_" {
		v = c.hidden(t)
	} else {
		v = c.declare(d.Name, d.Pos, t, true)
	}
	c.want(value, t)
	return setTo(v, value), v
}

// name gives another variable a name that cannot be used to change it.
func (c *checker) name(d *Declarator, v *Var) {
	if d.Name == "_" {
		return
	}
	if c.scope.vars[d.Name] != nil {
		fail(d.Pos, "'%s' is already declared in this scope", d.Name)
	}
	named := &Var{Name: d.Name, Type: v.Type, Const: true, fn: v.fn, Index: v.Index, pos: d.Pos}
	c.scope.vars[d.Name] = named
	c.prog.study.variable(d.Pos, named, "")
}

// inside checks the body of a function, which cannot leave the chant around it.
func (c *checker) inside(check func()) {
	loops := c.loops
	c.loops = 0
	check()
	c.loops = loops
}

// run makes the loop. end checks what happens to each element, and may ask for its
// index if it said so.
func (c *checker) run(p *pipe, wanted Type, indexed bool, end func(value Expr, t Type, index func() Expr) []Stmt) []Stmt {
	uses := func(e *Call) bool {
		l, ok := e.Args[0].(*Lambda)
		if id, isName := e.Args[0].(*Ident); isName {
			if list := c.templates(id.Name, id.Pos); list != nil {
				return len(list[0].sketch.Params) > 1
			}
			f := c.funcs[c.prog.key(id.Name, id.Pos)]
			return f != nil && len(f.Params) > 1
		}
		return ok && len(l.Params) > 1
	}
	before := p.before
	// counter returns what counts elements from step i on, until the next filter.
	counter := func(i int) (index func() Expr, count []Stmt) {
		needed := false
		for ; i < len(p.steps); i++ {
			if len(p.steps[i].Args) > 0 && uses(p.steps[i]) {
				needed = true
			}
			if p.steps[i].Callee.(*Member).Name == "filter" {
				break
			}
		}
		if !needed && !(indexed && i == len(p.steps)) {
			return nil, nil
		}
		v := c.hidden(Number)
		before = append(before, setTo(v, numLit(-1)))
		return func() Expr { return useVar(v) }, []Stmt{&ExprStmt{addTo(v, numLit(1))}}
	}
	var build func(i int, value Expr, t Type, index func() Expr) []Stmt
	build = func(i int, value Expr, t Type, index func() Expr) []Stmt {
		if i == len(p.steps) {
			return end(value, t, index)
		}
		e := p.steps[i]
		l := c.given(e, 0, 1, 2)
		c.push()
		if len(l.Params) == 0 {
			l.Params = []*Declarator{{Name: "_", Pos: l.Pos}}
		}
		s, v := c.param(l.Params[0], t, value)
		out := []Stmt{s}
		if len(l.Params) > 1 {
			s, _ := c.param(l.Params[1], Number, index())
			out = append(out, s)
		}
		if e.Callee.(*Member).Name == "filter" {
			c.inside(func() { c.cond(l.Body) })
			c.pop()
			index, count := counter(i + 1)
			return append(out, &If{Cond: l.Body, Then: &Block{append(count, build(i+1, useVar(v), t, index)...)}})
		}
		hint := Type("")
		if i == len(p.steps)-1 && wanted.isArray() {
			hint = wanted.elem()
		}
		c.inside(func() {
			result := c.expr(l.Body, hint)
			switch {
			case result != Number:
				t = result
			case hint.num() == Number:
				t = hint
			case t == Int && l.Body.from() == Int:
			case t != Float && t != Half: // map(b => b / 255) should not make bytes
				t = Number
			}
			c.want(l.Body, t)
		})
		c.pop()
		return append(out, build(i+1, l.Body, t, index)...)
	}

	if p.from != nil {
		x := &Declarator{Name: " ", Var: c.hidden(p.elem())}
		loop := &ForOf{Decl: x, X: useVar(p.from)}
		index, count := counter(0)
		if index != nil {
			loop.Index = &Declarator{Name: " ", Var: index().(*Ident).Var}
			count = nil
		}
		loop.outer = len(c.fn.locals)
		loop.Body = &Block{append(count, build(0, useVar(x.Var), p.elem(), index)...)}
		return append(before, loop)
	}
	if p.near != nil {
		found, one := c.hidden(Number), c.hidden(Number)
		next := &Assign{exprBase: exprBase{T: Number}, Target: useVar(found), Value: c.ask("$nextNear", p.pos, useVar(p.near), useVar(p.place), useVar(found))}
		loop := &For{Init: setTo(found, c.ask("$firstNear", p.pos, useVar(p.near), useVar(p.place))), Cond: binaryOf(">", useVar(found), numLit(-1)), Post: next}
		index, count := counter(0)
		loop.outer = len(c.fn.locals)
		out := append([]Stmt{setTo(one, c.ask("$oneNear", p.pos, useVar(found)))}, count...)
		loop.Body = &Block{append(out, build(0, useVar(one), Number, index)...)}
		return append(before, loop)
	}
	i := c.hidden(Number)
	first, to, step := p.limits[0], p.limits[1], p.limits[2]
	cond := binaryOf("<", useVar(i), to())
	if n, ok := step().(*NumLit); !ok {
		both := func(a, b Expr) Expr { return &Logical{exprBase{T: Boolean}, "&&", a, b, true} }
		cond = &Logical{exprBase{T: Boolean}, "||", both(binaryOf(">", step(), numLit(0)), cond),
			both(binaryOf("<", step(), numLit(0)), binaryOf(">", useVar(i), to())), true}
	} else if n.Val < 0 {
		cond = binaryOf(">", useVar(i), to())
	}
	loop := &For{Init: setTo(i, first()), Cond: cond, Post: addTo(i, step())}
	index, count := counter(0)
	if from, ok := first().(*NumLit); ok && from.Val == 0 && index != nil {
		if by, ok := step().(*NumLit); ok && by.Val == 1 { // the number is the index
			index, count = func() Expr { return useVar(i) }, nil
		}
	}
	loop.outer = len(c.fn.locals)
	loop.Body = &Block{append(count, build(0, useVar(i), Number, index)...)}
	return append(before, loop)
}

// collect makes an array of what comes out of a flow.
func (c *checker) collect(e *Call, hint Type) Type {
	p := c.pipe(e, "")
	if len(p.steps) == 0 && p.from != nil { // map() of a grid made it
		e.Flow = &Flow{p.before, useVar(p.from)}
		return p.array
	}
	out := c.hidden("")
	exact := !slices.ContainsFunc(p.steps, func(e *Call) bool { return e.Callee.(*Member).Name == "filter" })
	var t Type
	body := c.run(p, hint, false, func(value Expr, elem Type, _ func() Expr) []Stmt {
		if hint.isArray() && elem.num() == Number && hint.elem().num() == Number {
			elem = hint.elem()
		}
		t = elem + "[]"
		c.want(value, elem)
		push := &Call{exprBase: exprBase{T: Number}, Builtin: "array.push", Args: []Expr{value},
			Callee: &Member{X: &Ident{exprBase: exprBase{T: t}, Name: " ", Var: out}, Name: "push", Glyph: -1, Field: -1}}
		return []Stmt{&ExprStmt{push}}
	})
	out.Type, c.fn.locals[out.Index] = t, t
	var empty Expr = &ArrayLit{exprBase: exprBase{T: t}}
	if exact { // so that it does not have to grow
		empty = &Call{exprBase: exprBase{T: t}, Callee: &Ident{Name: " "}, Builtin: "$room", Args: []Expr{p.size()}}
	}
	// It comes last, because the size needs the source.
	at := len(body) - 1
	body = slices.Insert(body, at, setTo(out, empty))
	e.Flow = &Flow{body, useVar(out)}
	return t
}

// counted checks flow.length, which does not need the array.
func (c *checker) counted(e *Member) Type {
	p := c.pipe(e.X, "")
	if len(p.steps) == 0 && p.from != nil {
		e.X = flowCall(e.Pos, &Flow{p.before, useVar(p.from)})
		return Number
	}
	n := c.hidden(Number)
	body := c.run(p, "", false, func(value Expr, t Type, _ func() Expr) []Stmt {
		return append(ignored(c, value, t), &ExprStmt{addTo(n, numLit(1))})
	})
	e.Flow = &Flow{append([]Stmt{setTo(n, numLit(0))}, body...), useVar(n)}
	return Number
}

// ignored evaluates something for its effect only.
func ignored(c *checker, value Expr, t Type) []Stmt {
	switch value.(type) {
	case *Ident, *NumLit, *StrLit, *BoolLit:
		return nil
	}
	return []Stmt{setTo(c.hidden(t), value)}
}

// summed checks sum(flow).
func (c *checker) summed(e *Call) Type {
	p := c.pipe(e.Args[0], "")
	if len(p.steps) == 0 && p.from != nil {
		e.Builtin, e.Args[0] = "grid.sum", flowCall(e.Pos, &Flow{p.before, useVar(p.from)})
		c.widen(&e.Args[0])
		return Number
	}
	total := c.hidden(Number)
	body := c.run(p, "", false, func(value Expr, t Type, _ func() Expr) []Stmt {
		c.want(value, Number)
		return []Stmt{&ExprStmt{addTo(total, value)}}
	})
	e.Flow = &Flow{append([]Stmt{setTo(total, numLit(0))}, body...), useVar(total)}
	return Number
}

// flowEnd checks reduce, some and so on.
func (c *checker) flowEnd(e *Call, hint Type) Type {
	m := e.Callee.(*Member)
	most := 2
	if m.Name == "reduce" {
		most = 3
	}
	l := c.given(e, 0, most-1, most)
	p := c.pipe(m.X, "")
	if p.array.isGrid() {
		fail(e.Pos, "a %s has no %s(); for its rows, start with range(m.rows)", p.array, m.Name)
	}
	var out *Var
	var first Expr
	if m.Name == "reduce" {
		if len(l.Params) > 0 && l.Params[0].Type != "" {
			hint = l.Params[0].Type
		}
		t := c.expr(e.Args[1], hint)
		if hint != "" {
			c.want(e.Args[1], hint)
		}
		if t.num() == Number {
			t = Number
		}
		out, first = c.hidden(t), e.Args[1]
	}
	switch m.Name {
	case "some":
		out, first = c.hidden(Boolean), &BoolLit{exprBase{T: Boolean}, false}
	case "every":
		out, first = c.hidden(Boolean), &BoolLit{exprBase{T: Boolean}, true}
	case "findIndex":
		out, first = c.hidden(Number), numLit(-1)
	}
	indexed := m.Name == "findIndex" || len(l.Params) == most
	body := c.run(p, "", indexed, func(value Expr, t Type, index func() Expr) []Stmt {
		c.push()
		defer c.pop()
		var s []Stmt
		params := l.Params
		if m.Name == "reduce" && len(params) > 0 {
			c.name(params[0], out)
			params = params[1:]
		}
		if len(params) > 0 {
			bind, _ := c.param(params[0], t, value)
			s = append(s, bind)
		} else {
			s = ignored(c, value, t)
		}
		if len(params) > 1 {
			bind, _ := c.param(params[1], Number, index())
			s = append(s, bind)
		}
		if m.Name == "reduce" {
			c.inside(func() {
				if got := c.expr(l.Body, out.Type); got != out.Type {
					fail(l.Body.position(), "reduce() started with %s, but this gives %s", out.Type, got)
				}
			})
			return append(s, &ExprStmt{&Assign{exprBase: exprBase{T: out.Type}, Target: useVar(out), Value: l.Body}})
		}
		c.inside(func() { c.cond(l.Body) })
		var found Expr = &BoolLit{exprBase{T: Boolean}, m.Name == "some"}
		if m.Name == "findIndex" {
			found = index()
		}
		stop := &Block{[]Stmt{&ExprStmt{&Assign{exprBase: exprBase{T: out.Type}, Target: useVar(out), Value: found}}, &Branch{Pos: e.Pos}}}
		if m.Name == "every" {
			return append(s, &If{Cond: l.Body, Then: &Block{}, Else: stop})
		}
		return append(s, &If{Cond: l.Body, Then: stop})
	})
	e.Flow = &Flow{append([]Stmt{setTo(out, first)}, body...), useVar(out)}
	return out.Type
}

// chantFlow checks a chant over a flow.
func (c *checker) chantFlow(s *ForOf) {
	p := c.pipe(s.X, "")
	if p.array.isGrid() {
		fail(s.X.position(), "can only chant over an array or a range, got %s", p.array)
	}
	body := c.run(p, "", s.Index != nil, func(value Expr, t Type, index func() Expr) []Stmt {
		c.push()
		defer c.pop()
		var out []Stmt
		bind := func(d *Declarator, t Type, value Expr) {
			s1, v := c.param(d, t, value)
			v.Const = s.Cons
			out = append(out, s1)
		}
		if s.Index != nil {
			bind(s.Index, Number, index())
		}
		bind(s.Decl, t, value)
		c.loopBody(s.Body)
		return append(out, s.Body)
	})
	s.As = &Block{body}
}

// gridMap makes a grid with the results of a function that gets every number and
// where it is: matrix[8, 8].map((_, row, column) => row * column)
func (c *checker) gridMap(e Expr, t Type, step *Call, made bool) Expr {
	l := c.given(step, 0, 1, 1+t.rank())
	from := c.hidden(t)
	body := []Stmt{setTo(from, e)}
	out := from
	if !made { // what was just made can be changed
		to, builtin := t, "grid.copy"
		if !t.isFloats() {
			to, builtin = gridOf(Float, t.rank()), "grid.floats"
		}
		x := &Call{exprBase: exprBase{T: to}, Callee: &Member{X: useVar(from), Name: "copy", Glyph: -1, Field: -1}, Builtin: builtin}
		if builtin == "grid.floats" {
			x.Callee, x.Args = &Ident{Name: "floats"}, []Expr{useVar(from)}
		}
		out = c.hidden(to)
		body = append(body, setTo(out, x))
	}
	var at, sizes []*Var
	for range t.rank() {
		at, sizes = append(at, c.hidden(Number)), append(sizes, c.hidden(Number))
	}
	if t.rank() == 1 {
		body = append(body, setTo(sizes[0], &Member{exprBase: exprBase{T: Number}, X: useVar(from), Name: "length", Glyph: -1, Field: -1}))
	} else {
		shape := c.hidden("number[]")
		body = append(body, setTo(shape, &Member{exprBase: exprBase{T: "number[]"}, X: useVar(from), Name: "shape", Glyph: -1, Field: -1}))
		for i, v := range sizes {
			body = append(body, setTo(v, &Index{exprBase: exprBase{T: Number}, X: useVar(shape), I: numLit(float64(i))}))
		}
	}
	place := func(v *Var) *Index {
		x := &Index{X: useVar(v), I: useVar(at[0])}
		for _, i := range at[1:] {
			x.More = append(x.More, useVar(i))
		}
		x.T = x.readFrom(v.Type.elem())
		return x
	}
	outer := len(c.fn.locals)
	c.push()
	var inner []Stmt
	for i, d := range l.Params {
		if i > 0 {
			c.name(d, at[i-1])
			continue
		}
		var value Expr = numLit(0)
		if !made {
			value = place(from)
		}
		if made && d.Name == "_" {
			continue
		}
		s, _ := c.param(d, t.elem(), value)
		inner = append(inner, s)
	}
	c.inside(func() {
		c.expr(l.Body, "")
		c.want(l.Body, Number)
	})
	c.pop()
	elem := out.Type.elem()
	target := place(out)
	target.As = target.From
	put := &Assign{exprBase: exprBase{T: Number, From: elem}, Target: target, Value: l.Body}
	inner = append(inner, &ExprStmt{put})
	for i := t.rank() - 1; i >= 0; i-- {
		inner = []Stmt{&For{Init: setTo(at[i], numLit(0)), Cond: binaryOf("<", useVar(at[i]), useVar(sizes[i])),
			Post: addTo(at[i], numLit(1)), Body: &Block{inner}, outer: outer}}
	}
	return flowCall(step.Pos, &Flow{append(body, inner...), useVar(out)})
}

// flow checks a call if it belongs to a flow.
func (c *checker) flow(e *Call, hint Type) (Type, bool) {
	if c.isFlow(e) {
		return c.collect(e, hint), true
	}
	if m, ok := e.Callee.(*Member); ok {
		if flowEnds[m.Name] != "" {
			return c.flowEnd(e, hint), true
		}
		if other := flowOther[m.Name]; other != "" {
			fail(e.Pos, "there is no %s(); %s", m.Name, other)
		}
		return "", false
	}
	if id, ok := e.Callee.(*Ident); ok && id.Name == "sum" && len(e.Args) == 1 && c.isFlow(e.Args[0]) {
		return c.summed(e), true
	}
	return "", false
}

// ---- Code generation ----

func (g *generator) flow(f *Flow) {
	for _, s := range f.Body {
		g.stmt(s)
	}
	g.expr(f.Out)
}

func (f *Flow) children() []any {
	var out []any
	for _, s := range f.Body {
		out = append(out, s)
	}
	return append(out, f.Out)
}

// room makes an empty array with memory for about so many elements.
func (g *generator) room(e *Call) {
	arr := g.temp(Boolean)
	g.expr(e.Args[0])
	g.op("f64.ceil")
	g.f64(0)
	g.op("f64.max")
	g.f64(1 << 20)
	g.op("f64.min")
	g.op("i32.trunc_sat_f64_u")
	g.arr("new_array", e.T)
	g.op("local.tee", arr)
	g.op("i32.const", 0)
	g.op("i32.store")
	g.op("local.get", arr)
	g.release(Boolean, arr)
}
