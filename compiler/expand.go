package compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Expansion: some built-in functions stand for a piece of code, which may contain the
// body of a function that they get. That piece is written here as text. In it, $x is a
// variable that the program cannot see, or a list of tokens that was given.

func itoa(n int) string { return strconv.Itoa(n) }

// piece makes tokens of the text.
func piece(text string, pos Pos, given map[string][]token) []token {
	var out []token
	for _, t := range tokenize(text, pos.File) {
		t.pos, t.nl = pos, false
		if t.kind == tIdent && t.text[0] == '$' {
			if with, ok := given[t.text[1:]]; ok {
				out = append(out, with...)
				continue
			}
			t.text = " " + t.text[1:]
		}
		out = append(out, t)
	}
	return out
}

func (c *checker) expandStmt(text string, pos Pos, types map[string]Type, given map[string][]token) Stmt {
	p := &parser{toks: piece(text, pos, given), prog: c.prog, fn: c.fn, types: types}
	return p.statement()
}

// keepIn declares a variable that the program cannot see, for a piece of code. With
// checked, the value has been checked.
func (c *checker) keepIn(name string, value Expr, hint Type, checked bool) Stmt {
	t := value.typ()
	if !checked {
		t = c.expr(value, hint)
	}
	if value.from() != "" && t == Number {
		value.setAs("")
	}
	return setTo(c.declare(" "+name, value.position(), t, false), value)
}

// body returns the names of the parameters of a function given to a built-in one, and
// the tokens of its body, or of a call if it is the name of a ritual.
func (c *checker) body(e Expr, builtin, usage string, count int) (names []string, body []token, types map[string]Type) {
	pos := e.position()
	if l, ok := e.(*Lambda); ok {
		if len(l.Params) != count {
			fail(pos, "%s() needs a function with %d parameter(s) here: %s", builtin, count, usage)
		}
		for _, d := range l.Params {
			if d.Type != "" && d.Type.num() != Number {
				fail(d.Pos, "'%s' is number, not %s", d.Name, d.Type)
			}
			names = append(names, d.Name)
		}
		body = append([]token{{kind: tPunct, text: "(", pos: pos}}, l.toks...)
		return names, append(body, token{kind: tPunct, text: ")", pos: pos}), l.types
	}
	id, ok := e.(*Ident)
	if m, isMember := e.(*Member); isMember && c.isNamespace(m.X, "Math") {
		body = append(body, token{kind: tIdent, text: "Math", pos: pos}, token{kind: tPunct, text: ".", pos: pos}, token{kind: tIdent, text: m.Name, pos: pos})
	} else if !ok || c.lookup(id.Name, id.Pos) != nil {
		fail(pos, "%s() needs a function, like this: %s", builtin, usage)
	} else {
		body = append(body, token{kind: tIdent, text: id.Name, pos: pos})
	}
	body = append(body, token{kind: tPunct, text: "(", pos: pos})
	for i := range count {
		if i > 0 {
			body = append(body, token{kind: tPunct, text: ",", pos: pos})
		}
		names = append(names, " p"+itoa(i))
		body = append(body, token{kind: tIdent, text: " p" + itoa(i), pos: pos})
	}
	return names, append(body, token{kind: tPunct, text: ")", pos: pos}), nil
}

// eachFloat writes code that does something for each float in the values with the
// given names, which all have type t. inner gets where the floats are.
func (c *checker) eachFloat(name string, pos Pos, t Type, values []string, around []Type, inner func(at []string) string) string {
	next := func(place func(v string) string, t Type) string {
		code, parts := "{ ", make([]string, len(values))
		for i, v := range values {
			parts[i] = "$v" + itoa(len(around)) + "_" + itoa(i)
			code += "immortal " + parts[i] + " = " + place(v) + "; "
		}
		return code + c.eachFloat(name, pos, t, parts, append(around[:len(around):len(around)], t), inner) + " }"
	}
	same := ""
	for _, v := range values[1:] {
		same += fmt.Sprintf(`ask (%s.length !== %s.length) doom "%s() needs values with the same shape"; `, values[0], v, name)
	}
	i, n := "$i"+itoa(len(around)), "$n"+itoa(len(around))
	loop := fmt.Sprintf("immortal %s = %s.length; chant (mortal %s = 0; %s < %s; %s++) ", n, values[0], i, i, n, i)
	at := func(v string) string { return v + "[" + i + "]" }
	lanes := func(place func(v string) string, t Type) string { // each number of a small vector
		out := ""
		for _, lane := range "xyzw"[:t.lanes()] {
			var places []string
			for _, v := range values {
				places = append(places, place(v)+"."+string(lane))
			}
			out += inner(places) + " "
		}
		return out
	}
	// A float4x4 cannot change, so transmute makes a new one.
	fixed := func(place func(v string) string) string {
		code, parts := "{ ", make([]string, len(values))
		for i, v := range values {
			parts[i] = "$m" + itoa(len(around)) + "_" + itoa(i)
			code += "immortal " + parts[i] + " = " + place(v) + ".copy(); "
		}
		code += c.eachFloat(name, pos, "float[,]", parts, append(around[:len(around):len(around)], "float[,]"), inner)
		if name == "transmute" {
			code += " " + place(values[0]) + " = float4x4(" + parts[0] + ");"
		}
		return code + " }"
	}
	switch {
	case t.isArray() && t.elem() == Mat4:
		return "{ " + same + loop + fixed(at) + " }"
	case t.isFloats():
		var places []string
		for _, v := range values {
			places = append(places, at(v))
		}
		return "{ " + same + loop + inner(places) + " }"
	case t.isArray() && t.elem().isVec():
		return "{ " + same + loop + "{ " + lanes(at, t.elem()) + "} }"
	case t.isArray():
		return "{ " + same + loop + next(at, t.elem()) + " }"
	}
	for _, u := range around[:len(around)-1] {
		if u == t {
			fail(pos, "%s() does not work with %s, which contains others of its kind", name, t)
		}
	}
	out := "{ "
	for _, f := range c.fields[t] {
		field := func(v string) string { return v + "." + f.Name }
		if f.Type == Float {
			var places []string
			for _, v := range values {
				places = append(places, field(v))
			}
			out += inner(places) + " "
		} else if f.Type.isVec() {
			out += lanes(field, f.Type)
		} else if f.Type == Mat4 {
			out += fixed(field) + " "
		} else if learns(f.Type, c.fields) {
			out += next(field, f.Type) + " "
		}
	}
	return out + "}"
}

// formula checks transmute(net, g, (w, g) => w - g) and condense(net, (sum, w) => sum + w, 0).
func (c *checker) formula(e *Call, name string) Type {
	usage, last := "transmute(net, g, (w, g) => w - 0.1 * g)", len(e.Args)-1
	if name == "condense" {
		usage = "condense(net, (sum, w) => sum + w * w, 0)"
		last--
	}
	if last < 1 {
		fail(e.Pos, "%s() is used like this: %s", name, usage)
	}
	c.push()
	defer c.pop()
	flow := &Flow{}
	var t Type
	var values []string
	for i, a := range e.Args[:last] {
		hint := t
		if i == 0 {
			hint = literal(a)
		}
		flow.Body = append(flow.Body, c.keepIn("o"+itoa(i), a, hint, false))
		if i == 0 {
			t = a.typ()
			c.learning(e, t)
		} else {
			c.want(a, t)
		}
		values = append(values, "$o"+itoa(i))
	}
	count := last
	if name == "condense" {
		count++
		flow.Body = append(flow.Body, c.keepIn("total", e.Args[last+1], "", false))
	}
	names, body, types := c.body(e.Args[last], name, usage, count)
	bind := func(name, value string) string {
		if name == "_" {
			return ""
		}
		return "immortal " + strings.Replace(name, " ", "$", 1) + " = " + value + "; "
	}
	code := c.eachFloat(name, e.Pos, t, values, []Type{t}, func(at []string) string {
		out := "{ "
		target := at[0]
		if name == "condense" {
			out += bind(names[0], "$total")
			at, target = append([]string{""}, at...), "$total"
		}
		for i, v := range at {
			if v != "" {
				out += bind(names[i], v)
			}
		}
		return out + target + " = $body; }"
	})
	s := c.expandStmt(code, e.Pos, types, map[string][]token{"body": body})
	c.inside(func() { c.stmt(s) })
	out := c.scope.vars[" o0"]
	if name == "condense" {
		out = c.scope.vars[" total"]
	}
	flow.Body, flow.Out = append(flow.Body, s), useVar(out)
	e.Flow = flow
	return out.Type
}

// done marks an expression that has been checked, so that it is not checked again.
func done(e Expr) Expr {
	e.finish()
	return e
}

// recall checks recall(layer(net, x)). Outside of a recording version it is nothing special.
func (c *checker) recall(e *Call) Type {
	const usage = "recall() is used like this: recall(layer(net, x))"
	if len(e.Args) != 1 {
		fail(e.Pos, usage)
	}
	call, ok := e.Args[0].(*Call)
	if !ok {
		fail(e.Pos, usage)
	}
	t := c.expr(call, "")
	if call.Fn == nil || call.Fn.Declared {
		fail(call.Pos, "recall() needs a call of one of your rituals: recall(layer(net, x))")
	}
	if !t.isFloats() {
		fail(call.Pos, "recall() needs a ritual that gives a vector or matrix, but '%s' gives %s", call.Fn.Name, t)
	}
	e.Builtin, e.Flow = "recall", &Flow{Out: call}
	return t
}

// einsum checks einsum("bij,bjk->bik", a, b). It becomes a multiplication of matrices, with
// what is needed around it.
func (c *checker) einsum(e *Call) Type {
	const usage = `einsum() is used like this: einsum("ij,jk->ik", a, b), with a letter for every direction`
	if len(e.Args) < 2 || len(e.Args) > 3 {
		fail(e.Pos, usage)
	}
	spec, ok := e.Args[0].(*StrLit)
	if !ok {
		fail(e.Args[0].position(), usage)
	}
	left, to, ok := strings.Cut(strings.ReplaceAll(string(utf16.Decode(spec.Val)), " ", ""), "->")
	from := strings.Split(left, ",")
	if !ok || len(from) != len(e.Args)-1 {
		fail(spec.Pos, usage)
	}
	for i, letters := range append([]string{to}, from...) {
		if i > 0 && letters == "" {
			fail(spec.Pos, usage)
		}
		for j := range len(letters) {
			if l := letters[j] | 32; l < 'a' || l > 'z' {
				fail(spec.Pos, usage)
			}
			if strings.IndexByte(letters, letters[j]) < j {
				fail(spec.Pos, `"%s" has '%c' twice`, letters, letters[j])
			}
			if i == 0 && !strings.Contains(left, letters[j:j+1]) {
				fail(spec.Pos, "no side has a direction '%c'", letters[j])
			}
		}
	}
	c.push()
	defer c.pop()
	flow := &Flow{}
	size := func(i int, l byte) string {
		if len(from[i]) == 1 {
			return "$o" + itoa(i) + ".length"
		}
		return "$o" + itoa(i) + ".shape[" + itoa(strings.IndexByte(from[i], l)) + "]"
	}
	for i, letters := range from {
		a := e.Args[i+1]
		c.expr(a, literal(a))
		t := c.widen(&e.Args[i+1])
		if !t.isFloats() || t.rank() != len(letters) {
			fail(a.position(), `"%s" is for %d direction(s), but this is %s`, letters, len(letters), t)
		}
		flow.Body = append(flow.Body, c.keepIn("o"+itoa(i), e.Args[i+1], "", true))
	}
	// alone adds up the directions that only this side has.
	alone := func(i int) (code, letters string) {
		code, letters = "$o"+itoa(i), from[i]
		for j := len(letters) - 1; j >= 0; j-- {
			l := letters[j : j+1]
			if strings.Contains(to, l) || len(from) == 2 && strings.Contains(from[1-i], l) {
				continue
			}
			if letters = letters[:j] + letters[j+1:]; letters == "" {
				return "sum(" + code + ")", ""
			}
			code = "sum(" + code + ", " + itoa(j) + ")"
		}
		return code, letters
	}
	// ordered puts the directions in another order.
	ordered := func(code, letters, want string) string {
		if letters == want {
			return code
		}
		for j := range len(want) {
			code += ", " + itoa(strings.IndexByte(letters, want[j]))
		}
		return "permute(" + code + ")"
	}
	code, letters := alone(0)
	if len(from) == 1 {
		code = ordered(code, letters, to)
	} else {
		other, others := alone(1)
		both, gone, first, second := "", "", "", ""
		for _, l := range strings.Split(to, "") {
			switch {
			case !strings.Contains(others, l):
				first += l
			case !strings.Contains(letters, l):
				second += l
			default:
				both += l
			}
		}
		for j := range len(from[0]) {
			l := from[0][j]
			if strings.IndexByte(from[1], l) < 0 {
				continue
			}
			if !strings.Contains(to, string(l)) {
				gone += string(l)
			}
			s := c.expandStmt(fmt.Sprintf("ask (%s !== %s) doom \"einsum(): '%c' is \" + %s + \" on the left and \" + %s + \" on the right\";", size(0, l), size(1, l), l, size(0, l), size(1, l)), e.Pos, nil, nil)
			c.inside(func() { c.stmt(s) })
			flow.Body = append(flow.Body, s)
		}
		sizes := func(letters string) []string {
			var out []string
			for j := range len(letters) {
				i := 0
				if strings.IndexByte(from[0], letters[j]) < 0 {
					i = 1
				}
				out = append(out, size(i, letters[j]))
			}
			return out
		}
		shaped := func(code string, sizes ...string) string {
			return code + ".reshape(" + strings.Join(sizes, ", ") + ")"
		}
		all := func(letters string) string {
			if letters == "" {
				return "1"
			}
			return strings.Join(sizes(letters), " * ")
		}
		result := both + first + second
		if letters == "" || others == "" {
			result = letters + others
		}
		switch {
		case letters == "" || others == "": // one of them is a number
			if code = code + " * " + other; len(result) > 1 {
				code = "(" + code + ")"
			}
		case result == "": // one number
			code = "sum(" + code + " * " + ordered(other, others, letters) + ")"
		case gone == "": // number by number
			code, other = ordered(code, letters, both+first), ordered(other, others, both+second)
			if second != "" {
				code = shaped(code, append(sizes(both+first), strings.Split(strings.Repeat("1", len(second)), "")...)...)
			}
			if first != "" && both != "" {
				other = shaped(other, slices.Concat(sizes(both), strings.Split(strings.Repeat("1", len(first)), ""), sizes(second))...)
			}
			code = "(" + code + " * " + other + ")"
		default:
			code, other = ordered(code, letters, both+first+gone), ordered(other, others, both+gone+second)
			plain := len(both) < 2 && len(first) == 1 && len(gone) == 1 && len(second) == 1
			if !plain && both == "" {
				code, other = shaped(code, all(first), all(gone)), shaped(other, all(gone), all(second))
			} else if !plain {
				code, other = shaped(code, all(both), all(first), all(gone)), shaped(other, all(both), all(gone), all(second))
			}
			if code = "(" + code + " @ " + other + ")"; !plain {
				code = shaped(code, sizes(result)...)
			}
		}
		if result != "" {
			code = ordered(code, result, to)
		}
	}
	p := &parser{toks: piece(code, e.Pos, nil), prog: c.prog, fn: c.fn}
	flow.Out = p.expr()
	t := c.expr(flow.Out, "")
	e.Flow = flow
	return e.readFrom(t)
}

// shaped checks the helpers of ready.rit for matrices with any number of directions.
func (c *checker) shaped(e *Call, name string) Type {
	x := e.Args[len(e.Args)-1]
	if name == "$shrunk" {
		x = e.Args[1]
	}
	t := c.expr(x, "")
	if !t.isFloats() || t.rank() < 2 {
		fail(e.Pos, "this needs a matrix, or one with more directions, not %s", t)
	}
	c.push()
	defer c.pop()
	flow := &Flow{Body: []Stmt{c.keepIn("x", x, "", true)}}
	size := func(i int) string { return "$x.shape[" + itoa(i) + "]" }
	r := t.rank()
	var sizes, order []string
	for i := range r {
		sizes, order = append(sizes, size(i)), append(order, itoa(i))
	}
	code := ""
	switch name {
	case "$shrunk": // $shrunk(all, x, high, wide) gives all numbers the shape of x, but with other sizes at the end
		c.expr(e.Args[0], "")
		flow.Body = []Stmt{c.keepIn("y", e.Args[0], "", true), flow.Body[0], c.keepIn("high", e.Args[2], "", false), c.keepIn("wide", e.Args[3], "", false)}
		sizes[r-2], sizes[r-1] = "$high", "$wide"
		code = "$y.reshape(" + strings.Join(sizes, ", ") + ")"
	case "$flip": // swaps the last two directions
		order[r-1], order[r-2] = order[r-2], order[r-1]
		code = "permute($x, " + strings.Join(order, ", ") + ")"
	case "$stack": // a cube, with all directions but the last two in one
		lead := "1"
		if r > 2 {
			lead = strings.Join(sizes[:r-2], " * ")
		}
		code = "$x.reshape(" + lead + ", " + size(r-2) + ", " + size(r-1) + ")"
	case "$like", "$keep": // gives the first the shape of the second; $keep: but 1 in the last direction
		c.expr(e.Args[0], "")
		flow.Body = append(flow.Body, c.keepIn("y", e.Args[0], "", true))
		if name == "$keep" {
			sizes[r-1] = "1"
		}
		code = "$y.reshape(" + strings.Join(sizes, ", ") + ")"
	}
	p := &parser{toks: piece(code, e.Pos, nil), prog: c.prog, fn: c.fn}
	flow.Out = p.expr()
	t = c.expr(flow.Out, "")
	e.Flow = flow
	return t
}
