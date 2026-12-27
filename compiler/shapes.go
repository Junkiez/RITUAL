package compiler

import (
	"math"
	"slices"
	"strings"
	"unicode/utf16"
)

// Shapes in chants on the card
//
// Many rounds can add to the same pixel at the same time. But if a shape covers what is there,
// or if other blendings are used, the order matters, and rounds have none. So they do not draw
// such shapes. They only note them in a list that has a place for every shape that any round
// may draw. Then $paint in ready.rit goes over the pixels, and each one puts the shapes on
// itself, in the order of the program. Letters are such shapes too, and so are pixels that a round
// gives a color.
//
// If the number of shapes in a round is not fixed, another shader runs before that one. Its rounds
// do the same, but change nothing outside; they only count.
//
// If the processor does the chant, it draws as always, and there are no notes.

// ordered has the ready-made rituals that draw with any blending, and what they do; others add,
// and are only noted if the same vision has an ordered shape too.
var ordered = map[string]bool{
	"$line": true, "$circle": true, "$rectangle": true, "$dotBy": true,
	"$text": true, "$stamp": true, "$clear": true,
	"$lineAdd": false, "$circleAdd": false, "$rectangleAdd": false, "$dot": false,
}

const (
	mostNotes    = 1 << 21 // elements in a list of notes; more than that is for the processor
	mostStamps   = 3       // pictures that one chant can stamp
	numberLength = 11      // of the longest whole number, with its sign
)

// textLibrary writes the notes for letters; see $text in ready.rit. "L" is the list, and "F" the font.
const textLibrary = `var<private> Lto: vec2f;
var<private> Lpen: vec2f;
var<private> Lby: vec3f;
var<private> Link: vec4f;
fn Ltext(to: vec2f, size: f32, ink: vec4f, how: f32) {
Lto = to;
Lby = vec3f(size * 0.06f, max(size * 0.085f, 1f), how);
Lpen = vec2f(Lby.y / 2f);
Link = ink;
}
fn Lletter(code: i32) {
let at = Lat;
Lat += 3;
if (code == 10) { Lpen = vec2f(Lby.y / 2f, Lpen.y + Lby.x / 0.06f * 1.3f); return; }
if (code < 33) { Lpen.x += 6f * Lby.x; return; }
let which = select(code - 33, 94, code > 126);
L[at] = vec4f(5f, Lby.z, Lby.y, f32(which));
L[at + 1] = vec4f(Lto + Lpen, Lby.x, 0f);
L[at + 2] = Link;
Lpen.x += F[which].z * Lby.x;
}
fn Lnumber(n: i32) {
let end = Lat + 33;
if (n < 0) { Lletter(45); }
var rest = abs(n);
var digits: array<i32, 10>;
var many = 0;
loop {
digits[many] = 48 + rest % 10;
rest /= 10;
many++;
if (rest == 0) { break; }
}
for (var i = many - 1; i >= 0; i--) { Lletter(digits[i]); }
Lat = end;
}
`

// draws reports whether f draws a shape, and whether that needs an order.
func (c *checker) draws(f *Func) (inOrder, shape bool) {
	if f == nil || f.Pos.File != c.prog.ready || c.prog.ready == 0 {
		return false, false
	}
	inOrder, shape = ordered[f.Name]
	return inOrder, shape
}

// painting is what a chant with @gpu needs for shapes in order; its arguments are Held. Some are nil
// if the chant does not need them.
type painting struct {
	notes, paint   *Call
	font           *Call // for letters or stamps
	codes, codesOf *Call // for words
	empty          *Call // a picture
	counts, starts *Call // if the number of shapes is not fixed
}

// drawing is what is in a chant.
type drawing struct {
	inOrder, adds, sets bool // shapes in order and others, and pixels that get a color
	text, stamp, open   bool
}

// needsOrder reports whether rounds have to note shapes.
func (d *drawing) needsOrder() bool { return d.inOrder || d.adds && d.sets }

// findPaints prepares the chants with @gpu that draw shapes in order.
func (c *checker) findPaints() {
	for _, s := range c.gpu {
		s = countedBy(s)
		var d drawing
		c.draw(s, s, &d, map[*Func]bool{})
		if !d.needsOrder() {
			continue
		}
		held := func(t Type) Expr { return &Held{exprBase: exprBase{T: t}} }
		p := &painting{notes: c.ask("$notes", Pos{}, held(Number))}
		if d.text || d.stamp {
			p.paint = c.ask("$paintAll", Pos{}, held(vision), held("float4[]"), held("float4[]"), held(vision), held(vision), held(vision))
			p.empty = c.ask("vision", Pos{}, numLit(1), numLit(1))
			p.font = c.ask("$notes", Pos{}, numLit(1))
		} else {
			p.paint = c.ask("$paint", Pos{}, held(vision), held("float4[]"))
		}
		if d.text {
			p.font = c.ask("$font", Pos{})
			p.codes = c.ask("$codes", Pos{}, held(String))
			p.codesOf = c.ask("$codesOf", Pos{}, held(String+"[]"))
		}
		if d.text || d.open {
			p.counts = c.ask("$counts", Pos{}, held(Number))
			p.starts = c.ask("$starts", Pos{}, held(Int+"[]"), held(Number))
		}
		switch s := s.(type) {
		case *For:
			s.paint = p
		case *ForOf:
			s.paint = p
		}
	}
}

// draw finds out what n draws, which is in the chant.
func (c *checker) draw(n any, chant Stmt, d *drawing, seen map[*Func]bool) {
	set := func(e Expr) {
		if at, _ := pixelOf(e); at != nil {
			d.sets = true
		}
	}
	walk(n, func(n any) {
		switch e := n.(type) {
		case *While, *DoWhile:
			d.open = true
		case *ForOf:
			d.open = d.open || e.As == nil && Stmt(e) != chant
		case *For:
			d.open = d.open || Stmt(e) != chant && turnsOf(e) == 0
		case *Assign:
			set(e.Target)
		case *Update:
			set(e.Target)
		case *Call:
			if e.Fn == nil {
				return
			}
			if inOrder, shape := c.draws(e.Fn); shape {
				d.inOrder, d.adds = d.inOrder || inOrder, d.adds || !inOrder
				d.text, d.stamp = d.text || e.Fn.Name == "$text", d.stamp || e.Fn.Name == "$stamp"
			} else if !seen[e.Fn] {
				seen[e.Fn] = true
				c.draw(&Block{e.Fn.Body}, chant, d, seen)
			}
		}
	})
}

// pixelOf returns e if it is a pixel of a vision, and otherwise nil. With a lane, that is one too.
func pixelOf(e Expr) (at *Index, lane string) {
	if m, ok := e.(*Member); ok && m.Lanes != nil {
		e, lane = m.X, "xyzw"[m.Lanes[0]:m.Lanes[0]+1]
	}
	if i, ok := e.(*Index); ok && len(i.More) == 0 {
		if m, ok := i.X.(*Member); ok && m.Name == "pixels" && m.X.typ() == vision {
			return i, lane
		}
	}
	return nil, ""
}

// paintingOf returns what findPaints made for a chant, or nil.
func paintingOf(s Stmt) *painting {
	switch s := s.(type) {
	case *For:
		return s.paint
	case *ForOf:
		return s.paint
	}
	return nil
}

func (p *painting) calls(out []any) []any {
	if p == nil {
		return out
	}
	for _, c := range []*Call{p.notes, p.paint, p.font, p.codes, p.codesOf, p.empty, p.counts, p.starts} {
		if c != nil {
			out = append(out, c)
		}
	}
	return out
}

const open = "open" // the number of shapes in a round is not fixed

// notes returns the list with the shapes for a vision. Rounds that count have none.
func (s *shading) notes(v term) *listing {
	key := "notes " + v.key
	if s.counting != nil {
		for i, l := range s.counting.lists {
			if l.key == key {
				return &listing{name: "m" + itoa(i)}
			}
		}
	}
	for _, l := range s.out.lists {
		if l.key == key {
			return l
		}
	}
	l := s.list(term{kind: elsewhere, x: &Held{exprBase: exprBase{T: "float4[]"}}, key: key}, "float4[]")
	l.write, l.vision = true, v.x
	return l
}

// own is a list that only the program sees.
func (s *shading) own(key string, t Type, x Expr) *listing {
	if x == nil {
		x = &Held{exprBase: exprBase{T: t}}
	}
	return s.list(term{kind: elsewhere, x: x, key: key}, t)
}

// note adds a shape with the parts of its three elements.
func (s *shading) note(v term, head, place, color string) {
	l := s.notes(v)
	s.more(l, 3)
	if s.counting != nil {
		s.emit(l.name + "at += 3;")
		return
	}
	at := s.name("t")
	s.emit("let " + at + " = " + l.name + "at;")
	s.emit(l.name + "at += 3;")
	s.emit(l.name + "[" + at + "] = vec4f(" + head + ");")
	s.emit(l.name + "[" + at + " + 1] = vec4f(" + place + ");")
	s.emit(l.name + "[" + at + " + 2] = " + color + ";")
}

// more makes room for n elements, or notes that the number is not fixed.
func (s *shading) more(l *listing, n int) {
	if s.times == 0 || n == 0 {
		s.opens()
		return
	}
	s.room[l.name] += n * s.times
}

func (s *shading) opens() {
	if p := s.r.painting; p == nil || p.starts == nil {
		s.cannot("a shape in a chant like this" + toCard)
	} else if s.counting == nil && !s.broken[open] {
		s.broken[open], s.again = true, true
	}
}

// drawn notes a shape, unless f is something else or the shape can be added at once.
func (s *shading) drawn(f *Func, args []term) bool {
	inOrder, shape := s.c.draws(f)
	if !shape || args[0].kind != elsewhere {
		return false
	}
	known := "drawn " + args[0].key
	s.sets["shape "+args[0].key] = true
	if (inOrder || s.sets["set "+args[0].key]) && !s.broken[known] {
		s.broken[known], s.again = true, true
	}
	if !s.broken[known] {
		return false
	}
	if s.back != nil {
		s.cannot(noWay)
		return true
	}
	how := "1f"
	if inOrder {
		how = args[len(args)-1].as("f32")
	}
	kind, wide, color, from, to := 0, "0f", "", args[1].code, ""
	switch f.Name {
	case "$clear":
		s.note(args[0], "7f, 0f, 0f, 0f", "0f, 0f, "+s.sizeOf(args[0], "wide").as("f32")+", "+s.sizeOf(args[0], "high").as("f32"), args[1].code)
		return true
	case "$text":
		s.text(args[0], args[1].code, args[2].as("f32"), args[3].words, args[4].code, how)
		return true
	case "$stamp":
		which := slices.IndexFunc(s.out.stamps, func(p term) bool { return p.key == args[1].key })
		if which < 0 {
			which = len(s.out.stamps)
			s.out.stamps = append(s.out.stamps, args[1])
		}
		if which == mostStamps {
			s.cannot("stamping more than " + itoa(mostStamps) + " pictures in one chant" + toCard)
		}
		s.note(args[0], "6f, "+how+", 0f, "+itoa(which)+"f", args[2].code+", "+args[3].code, "vec4f(1f)")
		return true
	case "$line", "$lineAdd":
		to, wide, color = args[2].code, args[3].as("f32"), args[4].code
	case "$circle", "$circleAdd":
		kind, to, color, wide = 1, "vec2f("+args[2].as("f32")+")", args[3].code, args[4].as("f32")
	case "$rectangle", "$rectangleAdd":
		kind, to, color, wide = 2, args[2].code, args[3].code, args[4].as("f32")
	default:
		kind, to, color = 3, "vec2f(max("+args[2].as("f32")+" / 2f, 1f))", args[3].code
	}
	s.note(args[0], itoa(kind+1)+"f, "+how+", "+wide+", 0f", from+", "+to, color)
	return true
}

// sizeOf returns a field of a vision from outside.
func (s *shading) sizeOf(v term, name string) term {
	i := slices.IndexFunc(s.c.archetypes[vision].Fields, func(f Param) bool { return f.Name == name })
	return s.input(&Member{exprBase: exprBase{T: Number}, X: v.x, Name: name, Glyph: -1, Field: i}, v.key+"."+name, true)
}

// pixel notes that a pixel gets a color, if there are shapes in order on the same vision.
func (s *shading) pixel(target Expr, op string, used bool, value func() term) bool {
	at, lane := pixelOf(target)
	if at == nil || s.r.painting == nil || s.back != nil {
		return false
	}
	v := s.expr(at.X.(*Member).X)
	if v.kind != elsewhere {
		return false
	}
	known := "drawn " + v.key
	if op != "+" && op != "-" {
		s.sets["set "+v.key] = true
	}
	if !s.broken[known] {
		if s.sets["set "+v.key] && s.sets["shape "+v.key] {
			s.broken[known], s.again = true, true
		}
		return false
	}
	how := map[string]string{"": "0f", "+": "1f", "-": "1f", "*": "2f", "/": "2f"}[op]
	if used || how == "" || op == "" && lane != "" {
		s.cannot("changing a pixel like this, where shapes are drawn as well," + toCard)
		return true
	}
	sides := s.several(func() term { return s.expr(at.I) }, value)
	wide := s.sizeOf(v, "wide").code
	i := s.keep(term{code: checked(sides[0], wide+" * "+s.sizeOf(v, "high").code), kind: "i32"}).code
	p := s.keep(sides[1])
	switch op {
	case "-":
		p = arith("-", number(0), p, false)
	case "/":
		p = arith("/", number(1), p, false)
	}
	color := p.as("vec4f")
	if lane != "" {
		rest := "0f"
		if how == "2f" {
			rest = "1f"
		}
		var lanes []string
		for _, l := range "xyzw" {
			if string(l) == lane {
				lanes = append(lanes, p.as("f32"))
			} else {
				lanes = append(lanes, rest)
			}
		}
		color = "vec4f(" + strings.Join(lanes, ", ") + ")"
	}
	s.note(v, "7f, "+how+", 0f, 0f", "f32("+i+" % "+wide+"), f32("+i+" / "+wide+"), 1f, 1f", color)
	return true
}

// ---- Words ----

// letters is a part of the words for a text.
type letters struct {
	text   []uint16
	number string      // the code of a whole number
	codes  *listing    // of letters that the program knows
	index  string      // which of several words these are, or ""
	cond   string      // or one of two
	lines  [2][]string // what these need first
	sides  [2][]letters
}

// wording works out words. There are none on the card, only the codes of their letters.
func (s *shading) wording(e Expr) []letters {
	s.at(e.position())
	bad := func() []letters {
		s.cannot("words" + toCard)
		return nil
	}
	if e.typ() != String {
		p := s.expr(e)
		if p.num != nil && !math.IsNaN(*p.num) && !math.IsInf(*p.num, 0) {
			sign := ""
			if *p.num < 0 {
				sign = "-"
			}
			return []letters{{text: utf16.Encode([]rune(sign + numberText(math.Abs(*p.num))))}}
		}
		if p.kind == "f32" && s.isWhole(e) {
			p = p.to("i32")
		}
		if p.kind != "i32" || e.typ() == Boolean {
			s.cannot("a number in words that may have a fraction" + toCard)
		}
		return []letters{{number: s.keep(p).code}}
	}
	if e.swap() != nil {
		return bad()
	}
	// from is for words that the program has.
	from := func(key string, call *Call, x Expr) *listing {
		one := *call
		one.Args = []Expr{x}
		l := s.own("codes "+key, Int+"[]", &one)
		l.plain = true
		return l
	}
	p := s.r.painting
	switch e := e.(type) {
	case *StrLit:
		return []letters{{text: e.Val}}
	case *TemplateLit:
		var out []letters
		for _, part := range e.Parts {
			out = append(out, s.wording(part)...)
		}
		return out
	case *Binary:
		if e.Op == "+" && e.Call == nil {
			return append(s.wording(e.L), s.wording(e.R)...)
		}
	case *Ternary:
		one := letters{cond: s.keep(term{code: s.expr(e.Cond).truth(), kind: "bool"}).code}
		one.lines[0] = s.aside(func() { one.sides[0] = s.wording(e.Then) })
		one.lines[1] = s.aside(func() { one.sides[1] = s.wording(e.Else) })
		return []letters{one}
	case *Ident:
		if e.Var == nil {
			return bad()
		}
		if got, ok := s.vars[s.key(e.Var)]; ok && !e.Var.Global {
			return got.words
		}
		return []letters{{codes: from(varPath(e.Var), p.codes, useVar(e.Var))}}
	case *Index:
		x := s.expr(e.X)
		if x.kind != elsewhere || len(e.More) > 0 {
			return bad()
		}
		l := from(x.key+"[]", p.codesOf, x.x)
		return []letters{{codes: l, index: s.keep(term{code: checked(s.expr(e.I), l.name+"["+"0] - 1"), kind: "i32"}).code}}
	case *Member:
		if e.Field < 0 || e.Flow != nil {
			return bad()
		}
		x := s.expr(e.X)
		switch x.kind {
		case elsewhere:
			own := *e
			own.X, own.As = x.x, ""
			return []letters{{codes: from(x.key+"."+e.Name, p.codes, &own)}}
		case inList:
			all := &Held{exprBase: exprBase{T: String + "[]"}}
			l := from(x.list.key+"[]."+e.Name, p.codesOf, all)
			l.picks, l.picked = x.list.x, e
			return []letters{{codes: l, index: s.keep(x).code}}
		}
	}
	return bad()
}

// lengthOf returns how many letters there are at most, and whether that is fixed.
func lengthOf(list []letters) (n int, fixed bool) {
	fixed = true
	for _, p := range list {
		switch {
		case p.number != "":
			n += numberLength
		case p.codes != nil:
			fixed = false
		case p.cond != "":
			a, one := lengthOf(p.sides[0])
			b, other := lengthOf(p.sides[1])
			n, fixed = n+max(a, b), fixed && one && other
		}
		n += len(p.text)
	}
	return n, fixed
}

// text notes the letters of a text.
func (s *shading) text(v term, at, size string, words []letters, color, how string) {
	n, fixed := lengthOf(words)
	if n == 0 && fixed {
		return
	}
	l := s.notes(v)
	if fixed {
		s.more(l, 3*n)
	} else {
		s.more(l, 0)
	}
	if s.counting == nil {
		font := s.own("$font", "float4[]", nil)
		font.plain, s.out.font = true, font
		if library := strings.NewReplacer("L", l.name, "F[", font.name+"[").Replace(textLibrary); !slices.Contains(s.funcs, library) {
			s.funcs = append(s.funcs, library)
		}
		s.emit(l.name + "text(" + at + ", " + size + ", " + color + ", " + how + ");")
	}
	s.letters(l, words)
}

func (s *shading) letters(l *listing, words []letters) {
	count := s.counting != nil
	for _, p := range words {
		switch {
		case p.number != "" && count:
			s.emit(l.name + "at += " + itoa(3*numberLength) + ";")
		case p.number != "":
			s.emit(l.name + "number(" + p.number + ");")
		case p.codes != nil:
			from, to := "0", p.codes.sizeWord(0)
			if p.index != "" {
				from, to = p.codes.name+"["+p.index+"]", p.codes.name+"["+p.index+" + 1]"
			}
			if count {
				s.emit(l.name + "at += 3 * (" + to + " - " + from + ");")
				continue
			}
			i := s.name("n")
			s.emit("for (var " + i + " = " + from + "; " + i + " < " + to + "; " + i + "++) { " + l.name + "letter(" + p.codes.name + "[" + i + "]); }")
		case p.cond != "":
			s.emit("if (" + p.cond + ") {")
			for i := range 2 {
				s.lines = append(s.lines, p.lines[i]...)
				s.letters(l, p.sides[i])
				if i == 0 {
					s.emit("} else {")
				}
			}
			s.emit("}")
		case count && len(p.text) > 0:
			s.emit(l.name + "at += " + itoa(3*len(p.text)) + ";")
		default:
			for _, code := range p.text {
				s.emit(l.name + "letter(" + itoa(int(code)) + ");")
			}
		}
	}
}

// ---- Counting ----

// shapeCounter writes the shader that counts the shapes of each round for another one.
func (r *rounds) shapeCounter(loop Stmt, before []Stmt, of *script, alone bool) *script {
	broken, shared := map[string]bool{}, map[string]bool{}
	for {
		s := r.shading(broken, shared, alone)
		s.counting = of
		for _, l := range of.lists {
			if l.vision != nil {
				s.broken["drawn "+strings.TrimPrefix(l.key, "notes ")] = true
			}
		}
		s.chant(loop, before)
		if s.why != "" {
			r.say(s.whyAt, s.why)
			return nil
		}
		if s.again {
			continue
		}
		l := s.own("$counts", Int+"[]", nil)
		l.write, s.out.starts = true, l
		many := 0
		for _, o := range of.lists {
			if o.vision != nil {
				many++
			}
		}
		i := 0
		for at, o := range of.lists {
			if o.vision != nil {
				s.emit(l.name + "[n * " + itoa(many) + " + " + itoa(i) + "] = m" + itoa(at) + "at / 3;")
				i++
			}
		}
		s.finish()
		return s.out
	}
}

// shadow is what a round that counts has instead of its place in a list.
func (s *shading) shadow(l *listing, name, kind, first string) string {
	name = l.name + name
	if !slices.Contains(s.shadows, "var<private> "+name+": "+kind+";\n") {
		s.shadows = append(s.shadows, "var<private> "+name+": "+kind+";\n", "var<private> "+name+"on: bool;\n")
	}
	s.emit("if (!" + name + "on) { " + name + "on = true; " + name + " = " + first + "; }")
	return name
}

// changes reports whether the rounds that are counted change a list, or a field of what is in it.
func (s *shading) changes(l *listing, field int) bool {
	if s.counting == nil {
		return false
	}
	return slices.ContainsFunc(s.counting.lists, func(o *listing) bool {
		return o.key == l.key && o.write && !o.adds && (field < 0 || o.writesField(field))
	})
}

// turnsOf returns how many rounds a chant inside of another has, or 0 if that is not fixed.
func turnsOf(l *For) int {
	init, ok := l.Init.(*VarDecl)
	cond, compares := l.Cond.(*Binary)
	if !ok || !compares || l.Post == nil || len(init.Decls) != 1 || init.Decls[0].Init == nil || !strings.Contains("< > <= >=", cond.Op) {
		return 0
	}
	own := init.Decls[0].Var
	by, whole := signedStep(l.Post)
	from, fixed := constant(init.Decls[0].Init)
	to, ends := constant(cond.R)
	if !whole || !fixed || !ends || !isVar(cond.L, own) || !isVar(targetOf(l.Post), own) || sets(l.Body, map[localVar]bool{key(own): true}) {
		return 0
	}
	n := (to - from) / float64(by)
	if len(cond.Op) == 1 {
		n = math.Ceil(n)
	} else {
		n = math.Floor(n) + 1
	}
	return int(min(max(n, 1), mostNotes))
}

// startNotes goes before the round: it says where the notes of each one start.
func (s *shading) startNotes() string {
	out, i, many := "", 0, 0
	for _, l := range s.out.lists {
		if l.vision != nil {
			many++
		}
	}
	for _, l := range s.out.lists {
		if l.vision == nil {
			continue
		}
		if s.out.starts != nil {
			out += l.name + "at = " + s.out.starts.name + "[n * " + itoa(many) + " + " + itoa(i) + "] * 3;\n"
		} else {
			l.room = min(s.room[l.name], mostNotes)
			out += l.name + "at = n * " + itoa(l.room) + ";\n"
		}
		i++
	}
	return out
}

// makeNotes makes the list for the notes, if there is room for it. The local has how many shapes
// there are, or it is -1.
func (g *generator) makeNotes(l *listing, p *painting, at, ready, count int) {
	g.op("local.get", ready)
	if count >= 0 {
		g.op("local.get", count)
		g.op("i32.const", mostNotes/3)
	} else {
		g.op("i32.const", 0)
		g.op("i32.load", at+4)
		g.op("i32.const", mostNotes/l.room)
	}
	g.op("i32.le_u")
	g.op("i32.and")
	g.op("local.tee", ready)
	g.op("if")
	g.op("i32.const", 0)
	p.notes.Args[0].(*Held).get = func() {
		if count >= 0 {
			g.op("local.get", count)
			g.op("i32.const", 3)
		} else {
			g.op("i32.const", 0)
			g.op("i32.load", at+4)
			g.op("i32.const", l.room)
		}
		g.op("i32.mul")
		g.op("f64.convert_i32_s")
	}
	g.expr(p.notes)
	g.op("i32.store", at+4*l.word)
	g.op("end")
}

// count runs the shader that counts the shapes, and returns the local with where those of each
// round start. The local "ready" gets whether that worked.
func (g *generator) count(sh *script, p *painting, at, ready int) (id, starts int) {
	c := sh.counts
	many := 0
	for _, l := range sh.lists {
		if l.vision != nil {
			many++
		}
	}
	for _, l := range c.lists { // they are there already
		for _, o := range sh.lists {
			if o.key == l.key {
				l.picks = nil
				l.x = &Held{exprBase: exprBase{T: l.x.typ()}, get: func() {
					g.op("i32.const", 0)
					g.op("i32.load", at+4*o.word)
				}}
			}
		}
	}
	if c.over != nil {
		c.over.get = sh.over.get
	}
	id, _, words := g.blockFor(c, 0)
	starts = g.temp(Boolean)
	rounds := func() {
		g.op("i32.const", 0)
		g.op("i32.load", words+4)
	}
	list := func() { g.op("local.get", starts) }
	size := func() {
		rounds()
		g.op("i32.const", 1)
		g.op("i32.add")
		g.op("i32.const", many)
		g.op("i32.mul")
		g.op("f64.convert_i32_s")
	}
	g.fillBlock(c, words, ready, nil, true)
	g.op("local.get", ready)
	rounds()
	g.op("i32.const", mostNotes)
	g.op("i32.lt_u")
	g.op("i32.and")
	g.op("local.tee", ready)
	g.op("if")
	g.op("i32.const", 0)
	p.counts.Args[0].(*Held).get = size
	g.expr(p.counts)
	g.op("local.tee", starts)
	g.op("i32.store", words+4*c.starts.word)
	g.op("i32.const", id)
	g.op("i32.const", 0)
	g.call("gpu")
	g.op("local.tee", ready)
	g.op("if")
	p.starts.Args[0].(*Held).get = list
	p.starts.Args[1].(*Held).get = func() { g.f64(float64(many)) }
	g.expr(p.starts)
	g.op("i32.const", 0)
	list()
	g.op("i32.store", at+4*sh.starts.word)
	g.op("end")
	g.op("end")
	return id, starts
}

// countOf puts how many shapes there are for a vision into a local.
func (g *generator) countOf(starts, at, ready, i, many, to int) {
	g.op("local.get", ready)
	g.op("if")
	g.op("local.get", starts)
	g.op("i32.load", 8)
	g.op("i32.const", 0)
	g.op("i32.load", at+4)
	g.op("i32.const", many)
	g.op("i32.mul")
	g.op("i32.const", i)
	g.op("i32.add")
	g.op("i32.const", 2)
	g.op("i32.shl")
	g.op("i32.add")
	g.op("i32.load")
	g.op("local.set", to)
	g.op("end")
}

// paint draws what the rounds have noted. The locals have the lists.
func (g *generator) paint(sh *script, p *painting, at int, lists []int) {
	for _, l := range sh.lists {
		if l.vision != nil {
			p.paint.Args[0].(*Held).get = func() { g.expr(l.vision) }
			p.paint.Args[1].(*Held).get = func() { g.op("local.get", lists[0]) }
			if len(p.paint.Args) > 2 {
				p.paint.Args[2].(*Held).get = func() {
					if sh.font != nil {
						g.op("i32.const", 0)
						g.op("i32.load", at+4*sh.font.word)
					} else {
						g.expr(p.font)
					}
				}
				for i := range mostStamps {
					p.paint.Args[3+i].(*Held).get = func() {
						if i < len(sh.stamps) {
							g.expr(sh.stamps[i].x)
						} else {
							g.expr(p.empty)
						}
					}
				}
			}
			g.expr(p.paint)
			g.release(Boolean, lists[0])
			lists = lists[1:]
		}
	}
}

// countedBy returns the chant that a chant over a range or a flow stands for.
func countedBy(s Stmt) Stmt {
	if f, ok := s.(*ForOf); ok && f.As != nil {
		s = f.As
		if b, ok := s.(*Block); ok && len(b.Body) > 0 {
			s = b.Body[len(b.Body)-1]
		}
	}
	return s
}
