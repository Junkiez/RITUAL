package compiler

// Pipelines: x |> f |> g(2) means g(f(x), 2).
//
// The parser turns them into ordinary calls, so they cost nothing.

// pipeMethods can follow |> without their list or text in front:
// list |> map(x => x + 1) means list.map(x => x + 1).
var pipeMethods = map[string]bool{"map": true, "filter": true, "split": true, "substring": true, "sort": true}

func init() {
	for name := range flowEnds {
		pipeMethods[name] = true
	}
	for name := range flowOther { // these explain what to use instead
		pipeMethods[name] = true
	}
}

// pipeStep parses what follows |> and gives it the value x.
func (p *parser) pipeStep(x Expr) Expr {
	const usage = "after |> comes a ritual: x |> double, x |> add(2) or x |> (n => n * 2)"
	start, named := p.cur(), p.cur().kind == tIdent || p.revealCall()
	var step Expr
	if l := p.lambda(); l != nil {
		step = l
	} else if !named && !p.at("(") {
		fail(start.pos, usage)
	} else {
		step = p.postfix()
	}
	var call *Call
	switch s := step.(type) {
	case *Lambda:
		if len(s.Params) != 1 {
			fail(s.Pos, "a function after |> gets one value, like this: x |> (n => n * 2)")
		}
		call = &Call{exprBase: exprBase{Pos: s.Pos}, Callee: s, Args: []Expr{x}}
	case *Call:
		call = s
		call.Args = append([]Expr{x}, call.Args...)
	default:
		call = &Call{exprBase: exprBase{Pos: start.pos}, Callee: step, Args: []Expr{x}}
	}
	if _, ok := step.(*Lambda); !ok {
		if !named {
			fail(start.pos, usage)
		}
		if !isPath(call.Callee) {
			fail(start.pos, "it is not clear what gets the value; put the pipeline in parentheses first, like this: (x |> f).length")
		}
	}
	call.Piped = true
	if t := p.cur(); t.kind == tPunct && (precedence[t.text] > 0 || t.text == "**") && !((t.text == "@" || t.text == "#") && t.nl) {
		fail(t.pos, "put the pipeline in parentheses to go on with '%s', like this: (x |> f) %s y", t.text, t.text)
	}
	return call
}

// isPath reports whether e is a name such as f or Math.sqrt.
func isPath(e Expr) bool {
	for {
		switch x := e.(type) {
		case *Ident:
			return true
		case *Member:
			e = x.X
		default:
			return false
		}
	}
}

// unpipe turns map(list, f), which was list |> map(f), into list.map(f),
// unless there is a ritual or a variable with that name.
func (c *checker) unpipe(e *Call) {
	id, ok := e.Callee.(*Ident)
	if !ok || !e.Piped || !pipeMethods[id.Name] || c.has(id.Name, id.Pos) {
		return
	}
	e.Callee = &Member{exprBase: exprBase{Pos: id.Pos}, X: e.Args[0], Name: id.Name, Glyph: -1, Field: -1, At: id.Pos}
	e.Args = e.Args[1:]
}

// pipeInto checks x |> (n => n * 2). The body goes where the pipeline is, with
// a variable for its parameter.
func (c *checker) pipeInto(e *Call, l *Lambda, hint Type) Type {
	if !e.Piped {
		fail(e.Pos, "this is not a ritual; to use a function at once, write: x |> (n => n * 2)")
	}
	d := l.Params[0]
	t := c.expr(e.Args[0], d.Type)
	if d.Type != "" {
		t = d.Type
	}
	c.push()
	bind, _ := c.param(d, t, e.Args[0])
	result := c.any(l.Body, hint)
	c.pop()
	e.Flow = &Flow{[]Stmt{bind}, l.Body}
	if result == Void {
		return Void
	}
	return e.readFrom(result)
}
