package compiler

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// Shaders: what the graphics card runs for a chant with @gpu, in its own language, WGSL.
// This only sees chants that gpu.go has nothing to say about.
//
// A round becomes a function, and so does every ritual that it calls, once for each kind
// of arguments. What comes from outside is one of these:
//
//   - An input: a value that is the same for all rounds. The program computes it before.
//   - A list, which the card gets a copy of. A list of archetypes becomes one list with the
//     fields that the chant uses.
//   - A total, to which every round adds. The card notes what each round adds, and the
//     program puts it together in the usual order.
//
// There are no numbers with 64 bits. A number is an i32 as long as only whole numbers get
// into it, and otherwise an f32. That shows only after everything has been written once, so
// it is written again until nothing changes; see "broken".
//
// The card may find something that only the program can deal with, such as an index beyond
// the end or a whole number that is too large. Then its results are thrown away, and the
// processor does the chant as if there were no card. See gpu/shader/chant.wgsl.
//
// The hosts only know the description of a shader in the metadata, not the program. In
// memory, a shader has a block of 32-bit words: two for the host, the inputs, and for each
// list its address, where the host then puts its sizes for the card.

type (
	script struct {
		code    string
		words   int
		inputs  []*input
		lists   []*listing
		totals  []*tally
		columns []column
		draw    string   // tells the host to draw triangles first
		corners *listing // of those
		alone   []int    // words with the address of an archetype that must not be in a list
		over    *Held    // the list that the chant goes over, or nil if it counts
		count   *For     // or this
		step    int
		starts  *listing  // where the notes of each round start, if their number is not fixed; see shapes.go
		counts  *script   // counts them; there, "starts" is for the numbers
		font    *listing  // the letters
		stamps  []term    // the pictures
		learns  *script   // for the way back of a gradient, or nil; see backward.go
		back    *backward // if it is such a script itself
	}
	input struct {
		x    Expr
		key  string
		kind string // in WGSL, or "address"
		word int
		sure bool // no need to look whether it is a whole number

		on, first int // on the way back: the word that says whether it has cells, and where its gradient goes
	}
	listing struct {
		x      Expr
		key    string
		name   string
		elem   Type
		code   string // of the elements, for the host
		rank   int
		word   int
		write  bool
		adds   bool        // rounds add to places that others add to as well
		plain  bool        // it is used in other ways too
		enters bool        // floats go into it, on the way back
		moves  bool        // others may get into it before the way back, which then needs a copy
		old    int         // on the way back, the word that says which copy of the host this is, or 0
		vision Expr        // it has notes of shapes for this one, see shapes.go
		room   int         // elements for each round, then
		picks  Expr        // words from a field of the archetypes in this list
		picked *Member     // which one
		fields []*fieldUse // of archetypes
	}
	fieldUse struct {
		index, at int
		code      string // for the host
		write     bool
		reads     bool
	}
	tally struct {
		x    Expr
		key  string
		name string
		kind string
	}

	// term is a value, or a way to get at one.
	term struct {
		code  string
		kind  string // a type of WGSL, or one of those below
		fixed bool   // nothing can change it
		temp  bool   // a new archetype that has no name yet
		num   *float64
		x     Expr // from outside
		key   string
		list  *listing  // for one of its elements
		cell  string    // on the way back
		words []letters // see shapes.go
	}
	place struct {
		term
		number string // the variable, if its kind depends on what gets into it
		field  *fieldUse
		lane   string // "x" and so on
		total  bool
	}
	routine struct {
		name  string
		kind  string
		gives *term
		room  map[string]int // see shapes.go
	}
	shading struct {
		c        *checker
		r        *rounds
		out      *script
		depth    int
		why      string
		whyAt    Pos
		lines    []string
		names    int
		vars     map[string]term
		before   map[string]Expr // values of hidden variables
		self     string          // of the ritual
		broken   map[string]bool // numbers that are not always whole
		again    bool
		known    map[string]*routine
		funcs    []string
		kinds    []Type // archetypes that rounds make
		held     map[*Held]term
		loops    int
		times    int             // how often this place comes up in a round, or 0 if that is not fixed
		room     map[string]int  // elements for the notes of shapes, see shapes.go
		single   map[string]Expr // archetypes from outside
		shared   map[string]bool // lists to which rounds add at the same time
		sets     map[string]bool // visions with pixels that get a color, and with shapes; see pixel
		counting *script         // this only counts the shapes for that one
		shadows  []string        // then, variables instead of places in lists

		alone  bool              // chants in the chant stay as they are
		inside map[localVar]bool // the variables of those

		back    *backward // see backward.go
		library string    // for that
	}
)

// drawShader draws triangles for $hit: each pixel gets which one is in front, the shares of its
// second and third corner, and how far away it is.
const drawShader = `struct Corner { @builtin(position) at: vec4f, @location(0) @interpolate(flat) which: u32, @location(1) part: vec2f }
@vertex fn corner(@builtin(vertex_index) i: u32) -> Corner {
return Corner(corners[i], i / 3u, vec2f(select(0f, 1f, i % 3u == 1u), select(0f, 1f, i % 3u == 2u)));
}
@fragment fn pixel(c: Corner) -> @location(0) vec4f { return vec4f(f32(c.which), c.part, c.at.z); }
`

const (
	elsewhere = "outside" // an archetype or list from outside
	inList    = "part"    // an archetype in a list from outside; the code is its index
	lettered  = "words"
)

// shade writes the shader for a chant. It gives nil if that is not possible.
func (r *rounds) shade(loop Stmt, before []Stmt) *script {
	broken, shared, alone := map[string]bool{}, map[string]bool{}, len(r.nests) == 0
	for {
		s := r.shading(broken, shared, alone)
		s.chant(loop, before)
		for _, l := range s.out.lists {
			if l.adds && l.plain && !s.again {
				s.cannot("a list to which rounds add and that they use in other ways" + toCard)
			}
			if l.adds && !shared[l.key] {
				shared[l.key], s.again = true, true
			}
		}
		if len(s.out.totals) > 0 && len(s.out.columns) > 0 { // those take memory for every round
			alone = true
			continue
		}
		if s.why != "" {
			r.say(s.whyAt, s.why)
			return nil
		}
		if s.again {
			continue
		}
		if broken[open] {
			s.out.starts = s.own("$starts", Int+"[]", nil)
			s.finish()
			if s.out.counts = r.shapeCounter(loop, before, s.out, alone); s.out.counts == nil {
				return nil
			}
			return s.out
		}
		s.finish()
		return s.out
	}
}

func (r *rounds) shading(broken, shared map[string]bool, alone bool) *shading {
	return &shading{c: r.c, r: r, out: &script{words: 2}, vars: map[string]term{}, before: map[string]Expr{}, broken: broken, shared: shared, alone: alone,
		known: map[string]*routine{}, held: map[*Held]term{}, single: map[string]Expr{}, times: 1, room: map[string]int{}, sets: map[string]bool{}}
}

func (s *shading) chant(loop Stmt, before []Stmt) {
	for _, b := range before {
		if v, ok := b.(*VarDecl); ok {
			for _, d := range v.Decls {
				if n, ok := d.Init.(*NumLit); ok && n.Val == -1 { // it counts the rounds
					s.emit("var c" + itoa(d.Var.Index) + ": i32 = n - 1;")
					s.vars[s.key(d.Var)] = term{code: "c" + itoa(d.Var.Index), kind: "i32"}
				} else {
					s.before[s.key(d.Var)] = d.Init
				}
			}
		}
	}
	switch l := loop.(type) {
	case *ForOf:
		s.out.over = &Held{exprBase: exprBase{T: l.X.typ()}}
		list := s.list(term{kind: elsewhere, x: s.out.over, key: s.pathOf(l.X)}, l.X.typ())
		list.plain = true
		s.declare(l.Decl.Var, s.read(list, "n"))
		if l.Index != nil {
			s.declare(l.Index.Var, term{code: "n", kind: "i32", fixed: true})
		}
		s.stmt(l.Body)
	case *For:
		by, ok := signedStep(l.Post)
		d := l.Init.(*VarDecl).Decls[0]
		cond, compares := l.Cond.(*Binary)
		if !ok || !compares {
			s.cannot("a range whose step is not a written number" + toCard)
			return
		}
		calls := false
		walk(cond.R, func(n any) {
			switch n := n.(type) {
			case *Assign, *Update:
				calls = true
			case *Call:
				calls = calls || n.Fn != nil
			}
		})
		if calls {
			s.cannot("an end that a ritual works out for every round" + toCard)
			return
		}
		s.out.count, s.out.step = l, by
		var start term
		if v, ok := constant(d.Init); ok {
			start = number(v)
		} else {
			start = s.input(useVar(d.Var), "start", s.isWhole(d.Init))
		}
		round := "n"
		if !s.alone {
			round = s.columns(d.Var, s.r.nests)
			if round == "" {
				s.alone, round = true, "n"
			}
		}
		i := term{code: round, kind: "i32", fixed: true}
		if by != 1 {
			i = arith("*", i, number(float64(by)), true)
		}
		if start.num == nil || *start.num != 0 {
			i = arith("+", start, i, true)
		}
		s.declare(d.Var, i)
		body := l.Body
		if !s.alone {
			for i, n := range s.r.nests {
				s.stmts(n.vars)
				first := n.loop.Init.(*VarDecl).Decls[0]
				from := s.expr(first.Init)
				at := term{code: "p" + itoa(i), kind: "i32", fixed: true}
				if n.step != 1 {
					at = arith("*", at, number(float64(n.step)), true)
				}
				if from.num == nil || *from.num != 0 {
					at = arith("+", from, at, true)
				}
				s.declare(first.Var, at)
				body = n.loop.Body
			}
		}
		s.stmt(body)
	}
}

// signedStep returns what a loop adds to its counter.
func signedStep(e Expr) (int, bool) {
	n, err := strconv.Atoi(stepOf(e))
	op := ""
	switch e := e.(type) {
	case *Update:
		op = e.Op
	case *Assign:
		op = e.Op
		if by, _ := constant(e.Value); by < 0 {
			n = -n
		}
	}
	if op == "-" {
		n = -n
	}
	return n, err == nil
}

// finish puts the parts together.
func (s *shading) finish() {
	o := s.out
	var b strings.Builder
	b.WriteString("struct In { first: u32, count: u32")
	word := func(i int, kind string) { b.WriteString(", a" + itoa(i) + ": " + kind) }
	kinds := make([]string, o.words)
	for _, in := range o.inputs {
		scalar, n := laneKind(in.kind)
		for i := range n {
			kinds[in.word+i] = scalar
		}
	}
	for i, k := range kinds[2:] {
		if k == "" { // the size of a list
			k = "i32"
		}
		word(i+2, k)
	}
	b.WriteString(" }\n@group(0) @binding(0) var<uniform> u: In;\n")
	for i, l := range o.lists {
		l.code = s.codeOf(l.elem)
		access, elem := "read", map[string]string{"": "u32", "f": "f32", "h": "f32", "2": "vec2f", "3": "vec4f", "4": "vec4f", "m": "mat4x4f"}[l.code]
		if elem == "" {
			elem = "i32"
		}
		if l.write {
			access = "read_write"
		}
		if s.shared[l.key] {
			elem = "atomic<u32>"
		}
		b.WriteString("@group(0) @binding(" + itoa(i+2) + ") var<storage, " + access + "> " + l.name + ": array<" + elem + ">;\n")
		if s.shared[l.key] && l.elem != Int { // there is nothing ready that adds floats
			b.WriteString("fn " + l.name + "add(i: i32, x: f32) {\nif (x == 0f) { return; }\nvar old = atomicLoad(&" + l.name + "[i]);\n" +
				"loop {\nlet got = atomicCompareExchangeWeak(&" + l.name + "[i], old, bitcast<u32>(bitcast<f32>(old) + x));\n" +
				"if (got.exchanged) { return; }\nold = got.old_value;\n}\n}\n")
		}
	}
	for _, t := range s.kinds {
		b.WriteString("struct " + s.kindOf(t) + " { ")
		for i, f := range s.c.archetypes[string(t)].Fields {
			b.WriteString("m" + itoa(i) + ": " + s.kindOf(f.Type) + ", ")
			if s.back != nil && isFloaty(s.kindOf(f.Type)) {
				b.WriteString("k" + itoa(i) + ": " + cellKind(s.kindOf(f.Type)) + ", ")
			}
		}
		b.WriteString("}\n")
	}
	if o.corners != nil {
		b.WriteString("@group(0) @binding(" + itoa(2+len(o.lists)) + ") var drawn: texture_2d<f32>;\n" + strings.ReplaceAll(drawShader, "corners", o.corners.name))
	}
	for _, t := range o.totals {
		b.WriteString("var<private> " + t.name + ": " + t.kind + ";\n")
	}
	notes := s.startNotes()
	for _, l := range o.lists {
		if l.vision != nil {
			b.WriteString("var<private> " + l.name + "at: i32;\n")
		}
	}
	if s.counting != nil {
		for i, l := range s.counting.lists {
			if l.vision != nil {
				b.WriteString("var<private> m" + itoa(i) + "at: i32;\n")
			}
		}
		b.WriteString(strings.Join(s.shadows, ""))
	}
	if s.back != nil {
		b.WriteString("@group(0) @binding(" + itoa(2+len(o.lists)) + ") var<storage, read_write> tape: array<vec4u>;\n" + s.library)
	}
	for _, f := range s.funcs {
		b.WriteString(f)
	}
	b.WriteString("fn turn(n: i32) {\n" + notes + strings.Join(s.lines, "\n") + "\n}\n" +
		"@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u")
	if s.back != nil {
		b.WriteString(", @builtin(num_workgroups) groups: vec3u")
	}
	b.WriteString(") {\n")
	for _, l := range o.lists { // a layout only has the lists that something mentions
		b.WriteString("_ = arrayLength(&" + l.name + ");\n")
	}
	b.WriteString("let n = u.first + id.x;\nif (n >= u.count || atomicLoad(&out.bad) != 0u) { return; }\n")
	if s.back != nil {
		b.WriteString("slot = id.x;\nlots = groups.x * 64u;\nroom = arrayLength(&tape) / lots * 4u / 5u;\nbegin();\nturn(i32(n));\nif (atomicLoad(&out.bad) != 0u) { return; }\nsweep();\n")
	} else {
		b.WriteString("turn(i32(n));\n")
	}
	if s.counting != nil {
		o.totals = nil
	}
	size, at := 0, 0
	for _, t := range o.totals {
		_, n := laneKind(t.kind)
		size += n
	}
	for _, t := range o.totals {
		_, n := laneKind(t.kind)
		for i := range n {
			lane := ""
			if n > 1 {
				lane = "." + "xyzw"[i:i+1]
			}
			b.WriteString("out.sums[n * " + itoa(size) + "u + " + itoa(at) + "u] = bitcast<u32>(" + t.name + lane + ");\n")
			at++
		}
	}
	b.WriteString("}\n")
	o.code = o.draw + b.String()

	// An archetype that rounds read must not be one that they change.
	for _, key := range slices.Sorted(mapsKeys(s.single)) {
		x := s.single[key]
		for _, l := range o.lists {
			if l.elem == x.typ() {
				in := &input{x: x, kind: "address", sure: true, word: o.words}
				o.words++
				o.inputs = append(o.inputs, in)
				o.alone = append(o.alone, in.word)
				break
			}
		}
	}
}

func mapsKeys(m map[string]Expr) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// ---- Kinds ----

// laneKind returns what a kind is made of, and of how many.
func laneKind(kind string) (string, int) {
	switch kind {
	case "vec2f":
		return "f32", 2
	case "vec3f":
		return "f32", 3
	case "vec4f":
		return "f32", 4
	case "mat4x4f":
		return "f32", 16
	case "bool", "address":
		return "i32", 1
	}
	return kind, 1
}

func isVector(kind string) bool { return strings.HasPrefix(kind, "vec") }

// kindOf returns the kind that holds a t. A number may also be whole.
func (s *shading) kindOf(t Type) string {
	switch {
	case t == Number || t == Float || t == Half:
		return "f32"
	case t == Boolean:
		return "bool"
	case t.isVec():
		return "vec" + itoa(t.lanes()) + "f"
	case t == Mat4:
		return "mat4x4f"
	case s.c.archetypes[string(t)] != nil:
		i := slices.Index(s.kinds, t)
		if i < 0 {
			i = len(s.kinds)
			s.kinds = append(s.kinds, t)
		}
		return "S" + itoa(i)
	}
	return "i32" // also glyphs
}

// codeOf says how the program stores a t.
func (s *shading) codeOf(t Type) string {
	switch {
	case t.isVec():
		return itoa(t.lanes())
	case t == Mat4:
		return "m"
	case t.isSmall():
		return string(t[:1])
	case s.c.archetypes[string(t)] != nil:
		return ""
	}
	return "w"
}

// ---- Pieces ----

func number(v float64) term {
	if isWholeNumber(v) {
		return term{code: wholeText(v), kind: "i32", fixed: true, num: &v}
	}
	return term{code: realText(v), kind: "f32", fixed: true, num: &v}
}

func wholeText(v float64) string {
	text := strconv.Itoa(int(v))
	if v < 0 {
		return "(" + text + ")"
	}
	return text
}

func realText(v float64) string {
	switch {
	case v != v:
		return "bits(0x7fc00000u)"
	case v > math.MaxFloat32:
		return "bits(0x7f800000u)"
	case v < -math.MaxFloat32:
		return "bits(0xff800000u)"
	case v < 0:
		return "(-" + numberText(-v) + "f)"
	}
	return numberText(v) + "f"
}

// numberText writes a positive number as the language does.
func numberText(v float64) string {
	if v != 0 && (v >= 1e21 || v < 1e-6) {
		return strings.NewReplacer("e+0", "e+", "e-0", "e-").Replace(strconv.FormatFloat(v, 'e', -1, 64))
	}
	return strconv.FormatFloat(math.Abs(v), 'f', -1, 64)
}

// as returns the code for a value of another kind.
func (p term) as(kind string) string {
	switch {
	case p.kind == kind:
		return p.code
	case isVector(kind):
		return kind + "(" + p.as("f32") + ")"
	case kind == "f32" && p.num != nil:
		return realText(*p.num)
	case kind == "i32" && p.num != nil && isWholeNumber(math.Trunc(*p.num)):
		return wholeText(math.Trunc(*p.num))
	case kind == "i32" && p.kind == "f32":
		return "cut(" + p.code + ")"
	}
	return kind + "(" + p.code + ")"
}

func (p term) to(kind string) term {
	if p.kind == kind {
		return p
	}
	out := term{code: p.as(kind), kind: kind, fixed: p.fixed, num: p.num}
	if p.cell != "" && isFloaty(kind) {
		out.cell = p.cellAs(kind)
	}
	return out
}

// narrow makes what a t can hold.
func (p term) narrow(t Type) term {
	switch t {
	case Float:
		return p.to("f32")
	case Half:
		return term{code: "quantizeToF16(" + p.as("f32") + ")", kind: "f32", cell: p.cell}
	case Int:
		return p.to("i32")
	case Byte:
		return term{code: "(" + p.as("i32") + " & 255)", kind: "i32"}
	case Tiny:
		return term{code: "((" + p.as("i32") + " << 24u) >> 24u)", kind: "i32"}
	}
	return p
}

// truth is the code for whether a value counts as yes.
func (p term) truth() string {
	switch p.kind {
	case "bool":
		return p.code
	case "i32":
		return "(" + p.code + " != 0)"
	case "f32":
		return "(abs(" + p.code + ") > 0f)"
	}
	return "true"
}

func (s *shading) cannot(why string) term {
	if s.why == "" {
		s.why, s.whyAt = why, s.r.pos
	}
	return term{code: "0", kind: "i32"}
}

func (s *shading) at(pos Pos) {
	if s.depth == 0 && pos.Line > 0 {
		s.r.pos = pos
	}
}

func (s *shading) emit(line string) { s.lines = append(s.lines, line) }

// name makes a new name. The letter must not make one of a type with a number, such as f32.
func (s *shading) name(letter string) string {
	s.names++
	return letter + itoa(s.names)
}

// keep gives a value a name, so that nothing changes it anymore.
func (s *shading) keep(p term) term {
	if p.fixed || p.code == "" || p.kind == elsewhere || strings.HasPrefix(p.kind, "S") {
		return p
	}
	name := s.name("t")
	s.emit("let " + name + " = " + p.code + ";")
	p.code, p.fixed = name, true
	if p.cell != "" {
		name := s.name("c")
		s.emit("let " + name + " = " + p.cell + ";")
		p.cell = name
	}
	return p
}

// several works out values one after the other. If one of them needs statements, those
// before it get names first.
func (s *shading) several(parts ...func() term) []term {
	var out []term
	for _, get := range parts {
		mark := len(s.lines)
		p := get()
		if len(s.lines) > mark {
			later := slices.Clone(s.lines[mark:])
			s.lines = s.lines[:mark]
			for i := range out {
				out[i] = s.keep(out[i])
			}
			s.lines = append(s.lines, later...)
		}
		out = append(out, p)
	}
	return out
}

func (s *shading) all(list []Expr) []term {
	var parts []func() term
	for _, e := range list {
		parts = append(parts, func() term { return s.expr(e) })
	}
	return s.several(parts...)
}

// aside collects the statements that something needs.
func (s *shading) aside(get func()) []string {
	lines := s.lines
	s.lines = nil
	get()
	own := s.lines
	s.lines = lines
	return own
}

// ---- What comes from outside ----

func (s *shading) key(v *Var) string { return s.self + ":" + itoa(v.Index) }

func varPath(v *Var) string {
	if v.Global {
		return "g" + itoa(v.Index)
	}
	return "v" + itoa(v.Index)
}

// pathOf names what a chant goes over, so that the same list has the same name.
func (s *shading) pathOf(e Expr) string {
	switch e := e.(type) {
	case *Ident:
		if e.Var != nil {
			if from, ok := s.before[s.key(e.Var)]; ok && !e.Var.Global {
				return s.pathOf(from)
			}
			return varPath(e.Var)
		}
	case *Member:
		if e.Field >= 0 {
			return s.pathOf(e.X) + "." + e.Name
		}
	}
	return "list"
}

// isWhole reports whether a number from outside probably is a whole one. The program
// looks before it uses the card.
func (s *shading) isWhole(e Expr) bool {
	if v, ok := constant(e); ok {
		return isWholeNumber(v)
	}
	if e.from().isWhole() || isLength(e) {
		return true
	}
	if e.swap() != nil {
		return false
	}
	switch e := e.(type) {
	case *Ident:
		if e.Var == nil {
			return false
		}
		if from, ok := s.before[s.key(e.Var)]; ok && !e.Var.Global {
			return s.isWhole(from)
		}
		return e.Var.Const && e.Var.start != nil && e.Var.start.typ() == Number && s.isWhole(e.Var.start)
	case *Binary:
		return e.Call == nil && (e.Op == "+" || e.Op == "-" || e.Op == "*") && s.isWhole(e.L) && s.isWhole(e.R)
	case *Call:
		return e.Builtin == "Math.floor" || e.Builtin == "Math.ceil" || e.Builtin == "Math.round" || e.Builtin == "Math.trunc"
	}
	return false
}

// input is a value that the program computes before the chant.
func (s *shading) input(x Expr, key string, whole bool) term {
	kind := s.kindOf(x.typ())
	if whole {
		kind = "i32"
	}
	var in *input
	for _, old := range s.out.inputs {
		if old.key == key {
			in = old
		}
	}
	_, n := laneKind(kind)
	if in == nil {
		in = &input{x: x, key: key, kind: kind, word: s.out.words, sure: x.typ() != Number}
		s.out.words += n
		if n == 3 { // storing three stores four
			s.out.words++
		}
		s.out.inputs = append(s.out.inputs, in)
	}
	var words []string
	for i := range n {
		words = append(words, "u.a"+itoa(in.word+i))
	}
	code := words[0]
	if kind == "bool" {
		code = "(" + code + " != 0)"
	} else if n > 1 {
		code = kind + "(" + strings.Join(words, ", ") + ")"
	}
	return term{code: code, kind: kind, fixed: true, cell: s.cellOfInput(in)}
}

// list is a list from outside whose elements the card needs.
func (s *shading) list(p term, t Type) *listing {
	for _, l := range s.out.lists {
		if l.key == p.key {
			return l
		}
	}
	l := &listing{x: p.x, key: p.key, name: "l" + itoa(len(s.out.lists)), elem: t.elem(), rank: t.rank(), word: s.out.words}
	s.out.words++
	if t.isGrid() {
		s.out.words += l.rank
	}
	s.out.lists = append(s.out.lists, l)
	return l
}

func (l *listing) sizeWord(i int) string { return "u.a" + itoa(l.word+i) }

// element reads an element of a list.
func (s *shading) element(l *listing, index string) term {
	code := s.codeOf(l.elem)
	if code == "" {
		return term{code: index, kind: inList, list: l, fixed: true}
	}
	at := l.name + "[" + index + "]"
	if s.changes(l, -1) {
		kind := map[string]string{"f": "f32", "h": "f32", "2": "vec2f", "3": "vec4f", "4": "vec4f"}[code]
		if kind == "" {
			kind = "i32"
		}
		at = s.shadow(l, "s", kind, at)
	}
	if code == "3" {
		return term{code: at + ".xyz", kind: "vec3f"}
	}
	if l.elem == Boolean {
		return term{code: "(" + at + " != 0)", kind: "bool"}
	}
	return term{code: at, kind: s.kindOf(l.elem)}
}

// fieldOf notes that the card needs a field of the archetypes in a list.
func (s *shading) fieldOf(l *listing, index int) *fieldUse {
	for _, f := range l.fields {
		if f.index == index {
			return f
		}
	}
	t := s.c.archetypes[string(l.elem)].Fields[index].Type
	f := &fieldUse{index: index, code: s.codeOf(t)}
	switch f.code { // in an archetype, all numbers have 64 bits
	case "h":
		f.code = "f"
	case "b", "t":
		f.code = "i"
	}
	l.fields = append(l.fields, f)
	return f
}

// wordOf is part of a field. The layout comes later, when all chants are known; see layoutOf.
func (s *shading) wordOf(l *listing, index string, f *fieldUse, lane int) string {
	at := l.name + "[" + index + " * " + l.name + "s + " + l.name + "f" + itoa(f.index)
	if lane > 0 {
		at += " + " + itoa(lane)
	}
	at += "]"
	if s.changes(l, f.index) {
		return s.shadow(l, "f"+itoa(f.index)+"l"+itoa(lane), "u32", at)
	}
	return at
}

// fieldRead reads a field of an archetype in a list.
func (s *shading) fieldRead(p term, index int) term {
	f := s.fieldOf(p.list, index)
	f.reads = true
	t := s.c.archetypes[string(p.list.elem)].Fields[index].Type
	kind, cell := s.kindOf(t), ""
	if s.back != nil && (t == Float || t.isFixed()) {
		p.code = s.keep(term{code: p.code, kind: "i32"}).code
		cell = s.fieldCells(p, index, kind)
	}
	if kind == "bool" {
		return term{code: "(" + s.wordOf(p.list, p.code, f, 0) + " != 0u)", kind: kind}
	}
	scalar, n := laneKind(kind)
	var words []string
	for i := range n {
		words = append(words, "bitcast<"+scalar+">("+s.wordOf(p.list, p.code, f, i)+")")
	}
	if n == 1 {
		return term{code: words[0], kind: kind, cell: cell}
	}
	return term{code: kind + "(" + strings.Join(words, ", ") + ")", kind: kind, cell: cell}
}

// total is something from outside to which every round adds.
func (s *shading) total(x Expr, key string) place {
	kind, number := s.kindOf(x.typ()), ""
	if x.typ() == Number {
		number = "total " + key
		if !s.broken[number] {
			kind = "i32"
		}
	}
	if s.back != nil { // see addBack
		return place{term: term{kind: kind, x: x, key: key}, total: true}
	}
	for _, t := range s.out.totals {
		if t.key == key {
			return place{term: term{code: t.name, kind: t.kind}, number: number, total: true}
		}
	}
	t := &tally{x: x, key: key, name: "s" + itoa(len(s.out.totals)), kind: kind}
	s.out.totals = append(s.out.totals, t)
	return place{term: term{code: t.name, kind: kind}, number: number, total: true}
}

// ---- Statements ----

func (s *shading) stmts(list []Stmt) {
	for _, x := range list {
		s.stmt(x)
	}
}

func (s *shading) block(body Stmt) {
	s.emit("{")
	s.stmt(body)
	s.emit("}")
}

func (s *shading) stmt(x Stmt) {
	switch x := x.(type) {
	case *VarDecl:
		for _, d := range x.Decls {
			s.at(d.Pos)
			p := term{code: s.kindOf(d.Var.Type) + "()", kind: s.kindOf(d.Var.Type)}
			if d.Init != nil {
				p = s.expr(d.Init)
			} else if d.Var.Type == Number {
				p = number(0)
			}
			s.declare(d.Var, p)
		}
	case *ExprStmt:
		switch e := x.X.(type) {
		case *Assign:
			s.assign(e, false)
		case *Update:
			s.update(e, false)
		default:
			s.expr(e)
		}
	case *Block:
		s.emit("{")
		s.stmts(x.Body)
		s.emit("}")
	case *If:
		if by, ok := x.Cond.(*Call); ok && by.Builtin == "$onCard" {
			s.stmt(x.Then)
			return
		}
		s.emit("if (" + s.expr(x.Cond).truth() + ") {")
		s.stmt(x.Then)
		if x.Else != nil {
			s.emit("} else {")
			s.stmt(x.Else)
		}
		s.emit("}")
	case *While:
		s.loop(x.Cond, nil, x.Body, 0)
	case *DoWhile:
		s.emit("loop {")
		s.loops++
		times := s.times
		s.times = 0
		s.block(x.Body)
		s.times = times
		s.loops--
		s.emit("continuing {")
		s.emit("break if !" + s.keep(term{code: s.expr(x.Cond).truth(), kind: "bool"}).code + ";")
		s.emit("}")
		s.emit("}")
	case *For:
		s.emit("{")
		if x.Init != nil {
			s.stmt(x.Init)
		}
		s.loop(x.Cond, func() {
			if x.Post != nil {
				s.stmt(&ExprStmt{x.Post})
			}
		}, x.Body, turnsOf(x))
		s.emit("}")
	case *ForOf:
		if x.As != nil {
			s.stmt(x.As)
			return
		}
		p := s.expr(x.X)
		if p.kind != elsewhere {
			s.cannot("this list" + toCard)
			return
		}
		l := s.list(p, x.X.typ())
		l.plain = true
		i := s.name("n")
		s.emit("for (var " + i + " = 0; " + i + " < " + l.sizeWord(0) + "; " + i + "++) {")
		s.declare(x.Decl.Var, s.keep(s.read(l, i)))
		if x.Index != nil {
			s.declare(x.Index.Var, term{code: i, kind: "i32"})
		}
		s.loops++
		times := s.times
		s.times = 0
		s.stmt(x.Body)
		s.times = times
		s.loops--
		s.emit("}")
	case *Return:
		s.give(x)
	case *Branch:
		switch {
		case !x.Continue:
			s.emit("break;")
		case s.loops == 0:
			s.emit("return;")
		default:
			s.emit("continue;")
		}
	default:
		s.cannot("this" + onCard)
	}
}

func (s *shading) loop(cond Expr, after func(), body Stmt, turns int) {
	s.emit("loop {")
	if cond != nil {
		s.emit("if (!" + s.keep(term{code: s.expr(cond).truth(), kind: "bool"}).code + ") { break; }")
	}
	s.loops++
	times := s.times
	s.times = min(times*turns, mostNotes)
	s.block(body)
	s.times = times
	s.loops--
	if after != nil {
		s.emit("continuing {")
		after()
		s.emit("}")
	}
	s.emit("}")
}

// declare makes a variable of the program.
func (s *shading) declare(v *Var, p term) {
	if v == nil {
		return
	}
	k := s.key(v)
	switch {
	case p.kind == elsewhere, p.kind == inList, p.kind == lettered, strings.HasPrefix(p.kind, "S"):
		if p.kind == inList {
			p = s.keep(p)
		}
		p.temp = false
		s.vars[k] = p
		return
	}
	kind := s.kindOf(v.Type)
	if v.Type == Number {
		kind = s.numberKind(k, p)
	}
	name := s.name("v")
	s.emit("var " + name + ": " + kind + " = " + p.as(kind) + ";")
	made := term{code: name, kind: kind}
	if s.back != nil && isFloaty(kind) {
		made.cell = "k" + name
		s.emit("var k" + name + ": " + cellKind(kind) + " = " + p.cellAs(kind) + ";")
	}
	s.vars[k] = made
}

// numberKind returns the kind of a number that gets the value p.
func (s *shading) numberKind(k string, p term) string {
	if p.kind == "f32" && !s.broken[k] {
		s.broken[k], s.again = true, true
	}
	if s.broken[k] {
		return "f32"
	}
	return "i32"
}

func (s *shading) give(x *Return) {
	r := s.known[s.self]
	if x.X == nil {
		s.emit("return;")
		return
	}
	p := s.expr(x.X)
	same := r.gives == nil || r.gives.kind == p.kind && r.gives.key == p.key && r.gives.list == p.list
	switch {
	case p.kind == elsewhere, p.kind == inList, strings.HasPrefix(p.kind, "S"):
		if r.gives != nil && !same || strings.HasPrefix(p.code, "(*") {
			s.cannot("an archetype or a list that is not always the same one" + toCard)
		}
	}
	if r.gives == nil {
		r.gives = &p
	}
	switch p.kind {
	case elsewhere:
		s.emit("return;")
		return
	case inList:
		s.emit("return " + p.code + ";")
		return
	}
	if r.kind == "number" {
		kind := s.numberKind("gives "+s.self, p)
		s.cellsOf(p, kind)
		s.emit("return " + p.as(kind) + ";")
		return
	}
	s.cellsOf(p, r.kind)
	s.emit("return " + p.as(r.kind) + ";")
}

// ---- Expressions ----

func (s *shading) expr(e Expr) term { return s.value(e).narrow(e.as()) }

func (s *shading) flow(f *Flow) term {
	s.stmts(f.Body)
	if f.Out == nil {
		return term{}
	}
	return s.expr(f.Out)
}

func (s *shading) value(e Expr) term {
	s.at(e.position())
	if v, ok := constant(e); ok && e.typ() == Number {
		return number(v)
	}
	if h, ok := e.(*Held); ok {
		return s.held[h]
	}
	if e.typ() == String {
		return term{kind: lettered, words: s.wording(e), fixed: true}
	}
	if call := sigilOf(e); call != nil {
		if b, ok := e.(*Binary); ok && b.Op == ">" {
			sides := s.all([]Expr{b.L, b.R})
			s.held[call.Args[1].(*Held)], s.held[call.Args[0].(*Held)] = sides[0], sides[1]
		}
		return s.expr(call)
	}
	if f := e.swap(); f != nil {
		return s.flow(f)
	}
	switch e := e.(type) {
	case *NumLit:
		return number(e.Val)
	case *BoolLit:
		return term{code: strconv.FormatBool(e.Val), kind: "bool", fixed: true}
	case *ArrayLit:
		return s.pack(e.T, e.Elems)
	case *Ident:
		return s.variable(e)
	case *Unary:
		x := s.expr(e.X)
		switch {
		case e.Op == "!":
			return term{code: "!" + x.truth(), kind: "bool"}
		case e.Op == "~":
			return term{code: "(~" + x.as("i32") + ")", kind: "i32"}
		case e.Op == "-" && x.kind == "mat4x4f":
			return s.arith("*", x, number(-1), false)
		case e.Op == "-" && x.cell != "":
			x = s.keep(x)
			return term{code: "(-" + x.code + ")", kind: x.kind, cell: s.link(x.kind, x, "-1f", term{}, "")}
		case e.Op == "-":
			return term{code: "(-" + x.code + ")", kind: x.kind}
		}
		return x
	case *Binary:
		return s.binary(e)
	case *Logical:
		return s.logical(e)
	case *Ternary:
		cond := s.expr(e.Cond).truth()
		var a, b term
		first := s.aside(func() { a = s.expr(e.Then) })
		second := s.aside(func() { b = s.expr(e.Else) })
		return s.either(cond, a, b, first, second)
	case *Assign:
		return s.assign(e, true)
	case *Update:
		return s.update(e, true)
	case *Index:
		p := s.placeOf(e)
		if p.list != nil {
			p.list.plain = true
			if p.kind != inList {
				return s.read(p.list, p.key)
			}
		}
		return s.load(p)
	case *Member:
		return s.member(e)
	case *ArchetypeLit:
		var values []Expr
		for _, f := range e.Fields {
			values = append(values, f.Value)
		}
		got := s.all(values)
		fields := s.c.archetypes[string(e.T)].Fields
		sorted := make([]string, len(fields))
		for i, f := range e.Fields {
			kind := s.kindOf(fields[f.Index].Type)
			sorted[f.Index] = got[i].as(kind)
			if s.back != nil && isFloaty(kind) {
				sorted[f.Index] += ", " + got[i].cellAs(kind)
			}
		}
		kind, name := s.kindOf(e.T), s.name("v")
		s.emit("var " + name + " = " + kind + "(" + strings.Join(sorted, ", ") + ");")
		return term{code: name, kind: kind, temp: true}
	case *Pass:
		var args []term
		for _, v := range e.Vars {
			args = append(args, s.variable(useVar(v).(*Ident)))
		}
		return s.enter(e.Fn, args)
	case *CharmArg:
		return s.expr(e.X)
	case *Call:
		return s.call(e)
	}
	return s.cannot("this" + onCard)
}

func (s *shading) variable(e *Ident) term {
	v := e.Var
	if v == nil { // NaN or Infinity
		if e.Name == "NaN" {
			return number(math.NaN())
		}
		return number(math.Inf(1))
	}
	if p, ok := s.vars[s.key(v)]; ok && !v.Global {
		return p
	}
	x := useVar(v)
	if s.r.thing(v.Type) {
		return term{kind: elsewhere, x: x, key: varPath(v), fixed: true}
	}
	return s.input(x, varPath(v), s.isWhole(x))
}

// either is one of two values, and only works out that one.
func (s *shading) either(cond string, a, b term, first, second []string) term {
	kind := a.kind
	switch {
	case a.kind == elsewhere && a.key == b.key:
		return a
	case a.kind == b.kind && a.list == b.list && a.kind != elsewhere && (!strings.HasPrefix(kind, "S") || a.temp && b.temp):
	case a.kind == "i32" && b.kind == "f32" || a.kind == "f32" && b.kind == "i32":
		kind = "f32"
	default:
		return s.cannot("an archetype or a list that is not always the same one" + toCard)
	}
	if kind == inList {
		kind = "i32"
	}
	l, r := a.code, b.code
	if a.kind != b.kind {
		l, r = a.as(kind), b.as(kind)
	}
	cells := a.cell+b.cell != "" && isFloaty(kind)
	if len(first)+len(second) == 0 && !strings.Contains(l+r, "(") && !strings.Contains(l+r, "[") {
		out := term{code: "select(" + r + ", " + l + ", " + cond + ")", kind: a.kindWith(kind), list: a.list}
		if cells {
			out.cell = "select(" + b.cellAs(kind) + ", " + a.cellAs(kind) + ", " + cond + ")"
		}
		return out
	}
	name, cell := s.name("t"), ""
	s.emit("var " + name + ": " + kind + ";")
	if cells {
		cell = s.name("c")
		s.emit("var " + cell + ": " + cellKind(kind) + ";")
	}
	s.emit("if (" + cond + ") {")
	s.lines = append(s.lines, first...)
	s.emit(name + " = " + l + ";")
	if cells {
		s.emit(cell + " = " + a.cellAs(kind) + ";")
	}
	if len(second) > 0 || r != "" {
		s.emit("} else {")
		s.lines = append(s.lines, second...)
		s.emit(name + " = " + r + ";")
		if cells {
			s.emit(cell + " = " + b.cellAs(kind) + ";")
		}
	}
	s.emit("}")
	return term{code: name, kind: a.kindWith(kind), list: a.list, fixed: true, temp: a.temp, cell: cell}
}

func (p term) kindWith(kind string) string {
	if p.kind == inList {
		return inList
	}
	return kind
}

func (s *shading) logical(e *Logical) term {
	l := s.expr(e.L)
	var r term
	lines := s.aside(func() { r = s.expr(e.R) })
	if e.Cond || e.T == Boolean {
		if len(lines) == 0 {
			return term{code: "(" + l.truth() + " " + e.Op + " " + r.truth() + ")", kind: "bool"}
		}
		name, not := s.name("t"), ""
		if e.Op == "||" {
			not = "!"
		}
		s.emit("var " + name + " = " + l.truth() + ";")
		s.emit("if (" + not + name + ") {")
		s.lines = append(s.lines, lines...)
		s.emit(name + " = " + r.truth() + ";")
		s.emit("}")
		return term{code: name, kind: "bool", fixed: true}
	}
	l = s.keep(l)
	if e.Op == "||" {
		return s.either(l.truth(), l, r, nil, lines)
	}
	return s.either(l.truth(), r, l, lines, nil)
}

func (s *shading) binary(e *Binary) term {
	op := e.Op
	if v, ok := constant(e.R); op == "|" && ok && v == 0 {
		if q, ok := s.quotient(e.L, "over"); ok { // (a / b) | 0
			return q
		}
	}
	if q, ok := s.quotient(e, "over"); ok && e.As == Int {
		return q
	}
	sides := s.all([]Expr{e.L, e.R})
	return s.arith(op, sides[0], sides[1], e.From == Int)
}

// quotient divides whole numbers without a fraction, if e is a division of two.
func (s *shading) quotient(e Expr, how string) (term, bool) {
	b, ok := e.(*Binary)
	if !ok || b.Op != "/" || b.Call != nil || b.Swap != nil {
		return term{}, false
	}
	var sides []term
	lines, names := s.aside(func() { sides = s.all([]Expr{b.L, b.R}) }), s.names
	if sides[0].kind == "i32" && sides[1].kind == "i32" {
		s.lines = append(s.lines, lines...)
		return term{code: how + "(" + sides[0].code + ", " + sides[1].code + ")", kind: "i32"}, true
	}
	if how == "below" && (sides[0].kind == "i32" || sides[0].kind == "f32") {
		s.lines = append(s.lines, lines...)
		return term{code: "belowf(" + sides[0].as("f32") + ", " + sides[1].as("f32") + ")", kind: "f32"}, true
	}
	s.names = names
	return term{}, false
}

// arith is an operator on two values. With wraps, whole numbers may become too large.
func arith(op string, l, r term, wraps bool) term {
	whole := l.kind == "i32" && r.kind == "i32"
	infix := func(kind, a, op, b string) term { return term{code: "(" + a + " " + op + " " + b + ")", kind: kind} }
	if l.kind == "mat4x4f" || r.kind == "mat4x4f" {
		return matrices(op, l, r, infix)
	}
	if v := l.kind; isVector(v) || isVector(r.kind) {
		if !isVector(v) {
			v = r.kind
		}
		a, b := l.code, r.code
		if !isVector(l.kind) {
			a = l.as("f32")
		}
		if !isVector(r.kind) {
			b = r.as("f32")
		}
		switch op {
		case "@":
			return term{code: "dot(" + a + ", " + b + ")", kind: "f32"}
		case "===":
			return term{code: "all(" + a + " == " + b + ")", kind: "bool"}
		case "!==":
			return term{code: "any(" + a + " != " + b + ")", kind: "bool"}
		}
		return infix(v, a, op, b)
	}
	switch op {
	case "===", "!==", "<", "<=", ">", ">=":
		if op[1:] == "==" {
			op = op[:2]
		}
		if l.kind != r.kind {
			l, r = l.to("f32"), r.to("f32")
		}
		return infix("bool", l.code, op, r.code)
	case "+", "-", "*":
		if !whole {
			return infix("f32", l.as("f32"), op, r.as("f32"))
		}
		if wraps || op != "*" && (l.num != nil || r.num != nil) {
			return infix("i32", l.code, op, r.code)
		}
		return term{code: map[string]string{"+": "plus", "-": "minus", "*": "times"}[op] + "(" + l.code + ", " + r.code + ")", kind: "i32"}
	case "/":
		if whole {
			return term{code: "parts(" + l.as("f32") + ", " + r.as("f32") + ")", kind: "f32"}
		}
		return infix("f32", l.as("f32"), op, r.as("f32"))
	case "%":
		if whole {
			return term{code: "left(" + l.code + ", " + r.code + ")", kind: "i32"}
		}
		return term{code: "leftf(" + l.as("f32") + ", " + r.as("f32") + ")", kind: "f32"}
	case "**":
		return term{code: "power(" + l.as("f32") + ", " + r.as("f32") + ")", kind: "f32"}
	case "<<", ">>", ">>>":
		by := "(u32(" + r.as("i32") + ") & 31u)"
		if op != ">>>" {
			return infix("i32", l.as("i32"), op, by)
		}
		code := "(bitcast<u32>(" + l.as("i32") + ") >> " + by + ")"
		if r.num != nil && int(*r.num)&31 != 0 {
			return term{code: "i32(" + code + ")", kind: "i32"}
		}
		return term{code: "f32(" + code + ")", kind: "f32"}
	}
	return infix("i32", l.as("i32"), op, r.as("i32")) // & | ^
}

// matrices is an operator with a float4x4. Its rows are the columns of the card's, so
// everything is the other way round.
func matrices(op string, l, r term, infix func(kind, a, op, b string) term) term {
	const m = "mat4x4f"
	switch {
	case op == "@" && l.kind == m && r.kind == m:
		return infix(m, r.code, "*", l.code)
	case op == "@":
		return infix("vec4f", r.code, "*", l.code)
	case op == "*":
		return infix(m, l.asIn(m), "*", r.asIn(m))
	case op == "/":
		return infix(m, l.code, "*", "(1f / "+r.as("f32")+")")
	case l.kind == m && r.kind == m:
		return infix(m, l.code, op, r.code)
	case l.kind == m && op == "-":
		return term{code: "shifted(" + l.code + ", -" + r.as("f32") + ")", kind: m}
	case l.kind == m:
		return term{code: "shifted(" + l.code + ", " + r.as("f32") + ")", kind: m}
	case op == "-":
		return term{code: "shifted(" + r.code + " * -1f, " + l.as("f32") + ")", kind: m}
	}
	return term{code: "shifted(" + r.code + ", " + l.as("f32") + ")", kind: m}
}

// asIn is one side of an operator with a matrix.
func (p term) asIn(kind string) string {
	if p.kind == kind {
		return p.code
	}
	return p.as("f32")
}

func (s *shading) member(e *Member) term {
	switch {
	case e.Flow != nil:
		return s.flow(e.Flow)
	case e.Glyph >= 0:
		v := float64(e.Glyph)
		return term{code: itoa(e.Glyph), kind: "i32", fixed: true, num: &v}
	}
	x := s.expr(e.X)
	if e.Lanes != nil {
		lanes := ""
		for _, i := range e.Lanes {
			lanes += "xyzw"[i : i+1]
		}
		kind := "f32"
		if len(lanes) > 1 {
			kind = "vec" + itoa(len(lanes)) + "f"
		}
		out := term{code: x.code + "." + lanes, kind: kind}
		if x.cell != "" {
			if strings.HasSuffix(x.cell, ")") { // of an input or a choice
				x = s.keep(x)
				out.code = x.code + "." + lanes
			}
			out.cell = x.cell + "." + lanes
		}
		return out
	}
	if x.kind == "mat4x4f" {
		if e.Name == "length" {
			return number(16)
		}
		return number(4)
	}
	if e.Field >= 0 && x.kind == inList {
		return s.fieldRead(x, e.Field)
	}
	if e.Field >= 0 && x.kind != elsewhere {
		return s.part(x, e)
	}
	own := *e
	own.X, own.As = x.x, ""
	key := x.key + "." + e.Name
	t := e.T
	if e.From != "" {
		t = e.From
	}
	if s.r.thing(t) {
		return term{kind: elsewhere, x: &own, key: key, fixed: true}
	}
	if e.Field >= 0 {
		s.single[x.key] = x.x
	}
	return s.input(&own, key, s.isWhole(&own))
}

// part is a field of an archetype that a round made.
func (s *shading) part(x term, e *Member) term {
	i := itoa(e.Field)
	out := term{code: x.code + ".m" + i, kind: s.kindOf(s.c.archetypes[string(e.X.typ())].Fields[e.Field].Type)}
	if s.back != nil && isFloaty(out.kind) {
		out.cell = x.code + ".k" + i
	}
	return out
}

// placeOf works out where an element is, or a lane.
func (s *shading) placeOf(e *Index) place {
	t := e.X.typ()
	indices := append([]Expr{e.I}, e.More...)
	if t.isFixed() { // a float4x4, which nothing can change
		all := s.all(append([]Expr{e.X}, indices...))
		row, column, cell := checked(all[1], "4"), checked(all[2], "4"), ""
		if all[0].cell != "" {
			cell = "spotOf(" + all[0].cell + ", " + row + ", " + column + ")"
		}
		return place{term: term{code: all[0].code + "[" + row + "][" + column + "]", kind: "f32", cell: cell}}
	}
	x := s.expr(e.X)
	if x.kind != elsewhere {
		return place{term: s.cannot("this list" + toCard)}
	}
	if m, ok := x.x.(*Member); ok && m.Name == "shape" && m.Field < 0 {
		i := *e
		i.X, i.As = x.x, ""
		if v, ok := constant(e.I); ok {
			return place{term: s.input(&i, x.key+"["+numberText(v)+"]", true)}
		}
		return place{term: s.cannot("a shape with an index that is not written" + toCard)}
	}
	l := s.list(x, t)
	got := s.all(indices)
	index := ""
	for i, p := range got {
		size := l.sizeWord(0)
		if len(got) > 1 {
			size = l.sizeWord(1 + i)
		}
		if i == 0 {
			index = checked(p, size)
		} else {
			index = "(" + index + " * " + size + " + " + checked(p, size) + ")"
		}
	}
	p := s.element(l, index)
	p.list, p.fixed = l, false
	if p.kind != inList {
		p.key = index
	}
	return place{term: p}
}

// checked is an index that is less than the size.
func checked(p term, size string) string {
	if p.kind == "f32" {
		return "spot(" + p.code + ", " + size + ")"
	}
	return "at(" + p.code + ", " + size + ")"
}

func (s *shading) load(p place) term {
	switch {
	case p.field != nil && p.lane != "":
		return term{code: s.fieldRead(p.term, p.field.index).code + "." + p.lane, kind: "f32"}
	case p.field != nil:
		return s.fieldRead(p.term, p.field.index)
	case p.lane != "":
		out := term{code: p.code + "." + p.lane, kind: "f32"}
		if p.cell != "" {
			out.cell = p.cell + "." + p.lane
		}
		return out
	case p.kind == inList:
		return term{code: p.code, kind: inList, list: p.list}
	}
	return term{code: p.code, kind: p.kind, fixed: p.fixed, cell: p.cell}
}

// ---- Changes ----

// target works out what an assignment changes. It is not read yet.
func (s *shading) target(e Expr) place {
	s.at(e.position())
	switch e := e.(type) {
	case *Ident:
		if p, ok := s.vars[s.key(e.Var)]; ok && !e.Var.Global {
			to := place{term: p}
			if e.Var.Type == Number {
				to.number = s.key(e.Var)
			}
			return to
		}
		x := useVar(e.Var)
		x.setAs(e.As)
		return s.total(x, varPath(e.Var))
	case *Member:
		if e.Lanes != nil {
			p := s.target(e.X)
			p.lane = "xyzw"[e.Lanes[0] : e.Lanes[0]+1]
			return p
		}
		x := s.expr(e.X)
		switch {
		case x.kind == inList:
			x = s.keep(x)
			f := s.fieldOf(x.list, e.Field)
			f.write, x.list.write = true, true
			return place{term: x, field: f}
		case x.kind == elsewhere:
			own := *e
			own.X = x.x
			s.single[x.key] = x.x
			return s.total(&own, x.key+"."+e.Name)
		}
		return place{term: s.part(x, e)}
	case *Index:
		p := s.placeOf(e)
		if p.list == nil {
			return p
		}
		p.list.write = true
		i := s.keep(term{code: p.key, kind: "i32"})
		own := s.element(p.list, i.code)
		own.list, own.key = p.list, i.code
		return place{term: own}
	}
	return place{term: s.cannot("this change" + onCard)}
}

// spot is a place in a list.
func (s *shading) spot(to place) string {
	if s.changes(to.list, -1) { // element made that
		return to.list.name + "s"
	}
	return to.list.name + "[" + to.key + "]"
}

// store puts a value where target said.
func (s *shading) store(to place, p term) {
	if to.number != "" {
		s.numberKind(to.number, p)
	}
	switch {
	case to.field != nil:
		kind := s.kindOf(s.c.archetypes[string(to.list.elem)].Fields[to.field.index].Type)
		_, n := laneKind(kind)
		word := func(i int, code string) { s.emit(s.wordOf(to.list, to.code, to.field, i) + " = " + code + ";") }
		switch {
		case kind == "mat4x4f":
			s.cannot("changing a float4x4 inside of an archetype" + onCard)
		case to.lane != "":
			word(strings.Index("xyzw", to.lane), "bitcast<u32>("+p.as("f32")+")")
		case kind == "bool":
			word(0, "select(0u, 1u, "+p.code+")")
		case n == 1:
			word(0, "bitcast<u32>("+p.as(kind)+")")
		default:
			p = s.keep(p.to(kind))
			for i := range n {
				word(i, "bitcast<u32>("+p.code+"."+"xyzw"[i:i+1]+")")
			}
		}
	case to.lane != "" && to.list != nil:
		s.emit(s.spot(to) + "." + to.lane + " = " + p.as("f32") + ";")
	case to.lane != "":
		s.emit(to.code + "." + to.lane + " = " + p.as("f32") + ";")
		if to.cell != "" {
			s.emit(to.cell + "." + to.lane + " = " + p.cellAs("f32") + ";")
		}
	case to.list != nil:
		code := p.as(to.kind)
		switch {
		case to.kind == "mat4x4f":
			s.cannot("changing a list of float4x4" + onCard)
		case to.kind == "bool":
			code = "select(0, 1, " + code + ")"
		case to.kind == "vec3f":
			code = "vec4f(" + code + ", 0f)"
		}
		s.emit(s.spot(to) + " = " + code + ";")
	default:
		s.emit(to.code + " = " + p.as(to.kind) + ";")
		if to.cell != "" {
			s.emit(to.cell + " = " + p.cellAs(to.kind) + ";")
		}
	}
}

// add adds to a total.
func (s *shading) add(to place, op string, p term) {
	if to.number != "" {
		s.numberKind(to.number, p)
	}
	kind, code := to.kind, to.code
	if to.lane != "" {
		kind, code = "f32", code+"."+to.lane
	}
	if to.number != "" && kind == "i32" {
		s.emit(to.code + " = " + arith(op, to.term, p, false).as(kind) + ";")
		return
	}
	s.emit(code + " " + op + "= " + p.as(kind) + ";")
}

// scatter adds to a place of a list where other rounds may do the same. It gives false if
// that is not what an assignment does.
func (s *shading) scatter(to place, target Expr, op string, alone bool, get func() term) bool {
	l := to.list
	if l == nil || to.field != nil {
		return false
	}
	if !alone || op != "+" && op != "-" {
		l.plain = true
		return false
	}
	if m, ok := target.(*Member); ok && m.Lanes != nil {
		target = m.X
	}
	if at, ok := target.(*Index); ok && at.adds {
		l.adds = true
	}
	if s.counting != nil && !s.changes(l, -1) { // nobody reads it
		get()
		return true
	}
	if !s.shared[l.key] {
		return false
	}
	p := get()
	if l.elem == Int {
		if p.kind != "i32" {
			s.cannot("adding something other than whole numbers to ints" + onCard)
			return true
		}
		how := map[string]string{"+": "atomicAdd", "-": "atomicSub"}[op]
		s.emit(how + "(&" + l.name + "[" + to.key + "], bitcast<u32>(" + p.code + "));")
		return true
	}
	add := func(at, x string) {
		if op == "-" {
			x = "-(" + x + ")"
		}
		s.emit(l.name + "add(" + at + ", " + x + ");")
	}
	stride := map[string]string{"2": " * 2", "3": " * 4", "4": " * 4"}[s.codeOf(l.elem)]
	switch _, n := laneKind(to.kind); {
	case to.lane != "":
		add(to.key+stride+" + "+itoa(strings.Index("xyzw", to.lane)), p.as("f32"))
	case n == 1 || !isVector(p.kind):
		x := s.keep(p.to("f32")).code
		for i := range n {
			add(to.key+stride+" + "+itoa(i), x)
		}
	default:
		p = s.keep(p)
		for i := range n {
			add(to.key+stride+" + "+itoa(i), p.code+"."+"xyzw"[i:i+1])
		}
	}
	return true
}

func (s *shading) assign(e *Assign, want bool) term {
	if e.Swap != nil {
		return s.flow(e.Swap)
	}
	if s.pixel(e.Target, e.Op, want || e.Call != nil, func() term { return s.expr(e.Value) }) {
		return term{}
	}
	to := s.target(e.Target)
	if to.total {
		if s.back != nil {
			s.addBack(to.x, to.key, to.lane, e.Op, s.expr(e.Value))
			return term{}
		}
		s.add(to, e.Op, s.expr(e.Value))
		return term{}
	}
	if s.enters(to, e.Op, e.Call != nil || want) {
		return s.enterList(to, e.Op, s.expr(e.Value))
	}
	if s.back == nil && s.scatter(to, e.Target, e.Op, !want && e.Call == nil, func() term { return s.expr(e.Value) }) {
		return term{}
	}
	var p term
	switch {
	case e.Op == "":
		p = s.expr(e.Value)
	case e.Call != nil:
		s.held[e.Call.Args[0].(*Held)] = s.keep(s.there(to))
		p = s.expr(e.Call)
	default:
		sides := s.several(func() term { return s.there(to) }, func() term { return s.expr(e.Value) })
		p = s.arith(e.Op, sides[0], sides[1], e.Target.as() == Int)
	}
	p = p.narrow(e.Target.as())
	if want || s.back != nil && to.list != nil {
		p = s.keep(p)
	}
	s.store(to, p)
	if s.back != nil && to.list != nil {
		s.enterList(to, "", p)
	}
	return p
}

func (s *shading) update(e *Update, want bool) term {
	if e.Swap != nil {
		return s.flow(e.Swap)
	}
	if s.pixel(e.Target, e.Op, want, func() term { return number(1) }) {
		return term{}
	}
	to := s.target(e.Target)
	if s.back != nil && to.total || s.enters(to, e.Op, want) { // one more changes nothing
		return term{}
	}
	if to.total {
		s.add(to, e.Op, number(1))
		return term{}
	}
	if s.back == nil && s.scatter(to, e.Target, e.Op, !want, func() term { return number(1) }) {
		return term{}
	}
	old := s.there(to)
	if want {
		old = s.keep(old)
	}
	p := s.arith(e.Op, old, number(1), e.Target.as() == Int).narrow(e.Target.as())
	if want && e.Prefix {
		p = s.keep(p)
		old = p
	}
	if s.back != nil && to.list != nil {
		p = s.keep(p)
		s.enterList(to, "", p)
	}
	s.store(to, p)
	return old
}

// ---- Calls ----

func (s *shading) call(e *Call) term {
	if e.Flow != nil {
		return s.flow(e.Flow)
	}
	if e.Fn != nil {
		return s.enter(e.Fn, s.all(e.Args))
	}
	if name, ok := strings.CutPrefix(e.Builtin, "Math."); ok {
		return s.math(e, name)
	}
	if name, ok := strings.CutPrefix(e.Builtin, "lane."); ok {
		return s.lanes(e, name)
	}
	switch e.Builtin {
	case "pack":
		if len(e.Args) == 1 && e.T == Mat4 && e.Args[0].typ() != Mat4 {
			return s.cannot("making a float4x4 of a matrix" + onCard)
		}
		return s.pack(e.T, e.Args)
	case "$swap":
		if s.back != nil {
			return s.cannot(noWay)
		}
		if s.counting != nil {
			return s.cannot("this" + onCard)
		}
		args := s.all(e.Args)
		l := s.list(args[0], e.Args[0].typ())
		l.write, l.adds = true, true
		return s.keep(term{code: "bitcast<i32>(atomicExchange(&" + l.name + "[" + args[1].to("i32").code + "], bitcast<u32>(" + args[2].to("i32").code + ")))", kind: "i32"})
	case "$hit":
		if s.back != nil {
			return s.cannot(noWay)
		}
		args := s.all(e.Args)
		l := s.list(args[0], e.Args[0].typ())
		l.plain = true
		// The host draws before the rounds: it needs the words with the size, and where the corners are.
		s.out.draw = fmt.Sprintf("// draw %s %s %d\n", strings.TrimPrefix(args[3].code, "u.a"), strings.TrimPrefix(args[4].code, "u.a"), slices.Index(s.out.lists, l))
		s.out.corners = l
		return term{code: "textureLoad(drawn, vec2i(" + args[1].to("i32").code + ", " + args[2].to("i32").code + "), 0)", kind: "vec4f"}
	case "isNaN":
		return term{code: "isNone(" + s.expr(e.Args[0]).as("f32") + ")", kind: "bool"}
	}
	return s.cannot("this" + onCard)
}

// pack makes a small vector or a float4x4 of its parts.
func (s *shading) pack(t Type, parts []Expr) term {
	kind := s.kindOf(t)
	var code, cells []string
	some := false
	for _, p := range s.all(parts) {

		if !isVector(p.kind) && p.kind != kind {
			p = p.to("f32")
		}
		code = append(code, p.code)
		cells = append(cells, p.cellAs(p.kind))
		some = some || p.cell != ""
	}
	out := term{code: kind + "(" + strings.Join(code, ", ") + ")", kind: kind}
	switch {
	case some && len(cells) == 1 && kind == "mat4x4f":
		out.cell = cells[0]
	case some && kind == "mat4x4f":
		if len(cells) == 16 {
			for i := range 4 {
				cells[i] = "vec4u(" + strings.Join(cells[4*i:4*i+4], ", ") + ")"
			}
		}
		out = s.keep(out)
		out.cell = s.name("c")
		s.emit("let " + out.cell + " = four(" + strings.Join(cells[:4], ", ") + ");")
	case some:
		out.cell = cellKind(kind) + "(" + strings.Join(cells, ", ") + ")"
	}
	return out
}

func (s *shading) math(e *Call, name string) term {
	if name == "floor" || name == "trunc" {
		if out, ok := s.divided(e, name); ok {
			return out
		}
	}
	return s.through(name, s.all(e.Args), func(args []term) term { return mathTerm(name, args) })
}

func (s *shading) divided(e *Call, name string) (term, bool) {
	if name == "floor" {
		return s.quotient(e.Args[0], "below")
	}
	return s.quotient(e.Args[0], "over")
}

func mathTerm(name string, args []term) term {
	whole := !slices.ContainsFunc(args, func(p term) bool { return p.kind != "i32" })
	switch name {
	case "floor", "ceil", "trunc", "round":
		if whole {
			return args[0]
		}
	case "abs", "min", "max", "sign":
	default:
		whole = false
	}
	kind := "f32"
	if whole {
		kind = "i32"
	}
	var code []string
	for _, p := range args {
		code = append(code, p.as(kind))
	}
	all := strings.Join(code, ", ")
	switch name {
	case "min", "max":
		out := code[0]
		for _, x := range code[1:] {
			out = name + "(" + out + ", " + x + ")"
		}
		return term{code: out, kind: kind}
	case "round":
		return term{code: "floor(" + all + " + 0.5f)", kind: kind}
	case "pow":
		return term{code: "power(" + all + ")", kind: kind}
	case "log10":
		return term{code: "(log(" + all + ") * 0.4342944819032518f)", kind: kind}
	case "hypot":
		return term{code: "length(vec2f(" + all + "))", kind: kind}
	}
	return term{code: name + "(" + all + ")", kind: kind}
}

// lanes is a function that works lane by lane.
func (s *shading) lanes(e *Call, name string) term {
	args := s.all(e.Args)
	kind := s.kindOf(e.Args[0].typ())
	if e.T != Number {
		kind = s.kindOf(e.T)
	}
	get := func(args []term) term { return laneTerm(name, kind, args) }
	if name == "clamp" && args[0].cell+args[1].cell+args[2].cell != "" {
		low := s.through("max", args[:2], func(args []term) term { return laneTerm("max", kind, args) })
		return s.through("min", []term{low, args[2]}, func(args []term) term { return laneTerm("min", kind, args) })
	}
	return s.through(name, args, get)
}

func laneTerm(name, kind string, args []term) term {
	switch {
	case name == "clamp":
		return term{code: "min(max(" + args[0].as(kind) + ", " + args[1].as(kind) + "), " + args[2].as(kind) + ")", kind: kind}
	case len(args) == 2:
		return term{code: name + "(" + args[0].as(kind) + ", " + args[1].as(kind) + ")", kind: kind}
	case name == "min" || name == "max":
		_, n := laneKind(kind)
		return term{code: map[string]string{"min": "low", "max": "high"}[name] + itoa(n) + "(" + args[0].code + ")", kind: "f32"}
	case name == "round":
		return term{code: "floor(" + args[0].code + " + 0.5f)", kind: kind}
	}
	return term{code: name + "(" + args[0].code + ")", kind: kind}
}

// enter calls a ritual, and writes it if there is none yet for such arguments.
func (s *shading) enter(f *Func, args []term) term {
	if s.drawn(f, args) {
		return term{}
	}
	id := f.Name + " " + itoa(f.Pos.File) + ":" + itoa(f.Pos.Line) + ":" + itoa(f.Pos.Col) + f.charm
	var given []string
	for _, p := range args {
		id += " " + p.kind
		switch {
		case p.kind == elsewhere:
			id += p.key
		case p.kind == inList:
			id += p.list.name
			given = append(given, p.code)
		case strings.HasPrefix(p.kind, "S"):
			if ref, ok := strings.CutPrefix(p.code, "(*"); ok {
				given = append(given, ref[:len(ref)-1])
			} else {
				given = append(given, "&"+p.code)
			}
		default:
			given = append(given, p.code)
			if s.back != nil && isFloaty(p.kind) {
				given = append(given, p.cellAs(p.kind))
			}
		}
	}
	r := s.known[id]
	if r == nil {
		r = s.routine(id, f, args)
	}
	for name, n := range r.room {
		if s.times == 0 {
			s.opens()
		}
		s.room[name] = min(s.room[name]+n*s.times, mostNotes)
	}
	call := r.name + "(" + strings.Join(given, ", ") + ")"
	if r.kind == "" || r.gives == nil || r.gives.kind == elsewhere {
		s.emit(call + ";")
		if r.gives == nil {
			return term{}
		}
		return *r.gives
	}
	kind := r.kind
	if kind == "number" {
		kind = "i32"
		if s.broken["gives "+id] {
			kind = "f32"
		}
	}
	if strings.HasPrefix(kind, "S") && r.gives.kind != inList {
		name := s.name("v")
		s.emit("var " + name + " = " + call + ";")
		return term{code: name, kind: kind, temp: true}
	}
	name := s.name("t")
	s.emit("let " + name + " = " + call + ";")
	if r.gives.kind == inList {
		return term{code: name, kind: inList, list: r.gives.list, fixed: true}
	}
	return term{code: name, kind: kind, fixed: true, cell: s.cellOfResult(kind)}
}

func (s *shading) routine(id string, f *Func, args []term) *routine {
	r := &routine{name: s.name("r"), kind: ""}
	if f.Result == Number {
		r.kind = "number"
	} else if f.Result != Void {
		r.kind = s.kindOf(f.Result)
	}
	s.known[id] = r
	self, loops, times, room := s.self, s.loops, s.times, s.room
	s.self, s.loops, s.times, s.room = id, 0, 1, map[string]int{}
	s.depth++
	var params []string
	lines := s.aside(func() {
		for i, v := range f.vars {
			p, name := args[i], s.name("p")
			switch {
			case p.kind == elsewhere:
				s.vars[s.key(v)] = p
				continue
			case p.kind == inList:
				params = append(params, name+": i32")
				s.vars[s.key(v)] = term{code: name, kind: inList, list: p.list, fixed: true}
				continue
			case strings.HasPrefix(p.kind, "S"):
				params = append(params, name+": ptr<function, "+p.kind+">")
				s.vars[s.key(v)] = term{code: "(*" + name + ")", kind: p.kind}
				continue
			}
			params = append(params, name+": "+p.kind)
			given := term{code: name, kind: p.kind, fixed: true}
			if s.back != nil && isFloaty(p.kind) {
				given.cell = "c" + name
				params = append(params, "c"+name+": "+cellKind(p.kind))
			}
			s.declare(v, given)
		}
		s.stmts(f.Body)
	})
	s.depth--
	r.room = s.room
	s.self, s.loops, s.times, s.room = self, loops, times, room
	head := "fn " + r.name + "(" + strings.Join(params, ", ") + ")"
	if kind := r.kind; kind != "" && r.gives != nil && r.gives.kind != elsewhere {
		if kind == "number" {
			kind = "i32"
			if s.broken["gives "+id] {
				kind = "f32"
			}
		} else if r.gives.kind == inList {
			kind = "i32"
		}
		head += " -> " + kind
		if n := len(lines); n == 0 || !strings.HasPrefix(lines[n-1], "return ") {
			lines = append(lines, "return "+kind+"();") // each way through has to end with one
		}
	}
	s.funcs = append(s.funcs, head+" {\n"+strings.Join(lines, "\n")+"\n}\n")
	return r
}

// ---- Starting a chant ----

// What the hosts get to know about a shader, see "chant" in loader.js and host/chants.go.
type (
	chantJSON struct {
		Code   string     `json:"code"`
		At     int        `json:"at"`    // where its words are; the totals are before them, 16 bytes for each
		Words  int        `json:"words"` // how many
		Lists  []listJSON `json:"lists"`
		Alone  []int      `json:"alone,omitempty"`
		Totals []string   `json:"totals,omitempty"`
		Save   int        `json:"save,omitempty"`  // where the program puts what it needs to do the chant later, see redo.go
		Saved  int        `json:"saved,omitempty"` // how many bytes
		Back   int        `json:"back,omitempty"`  // the number of the chant for the way back, see backward.go
		Tape   bool       `json:"tape,omitempty"`  // it is one
		Along  bool       `json:"along,omitempty"` // it draws what a chant on the card has noted, see shapes.go
	}
	listJSON struct {
		Word   int      `json:"word"` // which has the address of the list, and gets its length and then its sizes
		Rank   int      `json:"rank"`
		Kind   string   `json:"kind"`
		Write  bool     `json:"write,omitempty"`
		Old    int      `json:"old,omitempty"`    // the word with the number of a copy from before the chant, on the way back
		Uses   uint32   `json:"uses"`             // the kinds of what the card has then; see cards.go
		Writes uint32   `json:"writes,omitempty"` // those that change
		Fields [][3]any `json:"fields,omitempty"` // of archetypes: offset in bytes, kind, and whether they change
	}
)

// onCard does a chant on the graphics card, or runs the loop if that is not possible.
func (g *generator) onCard(s Stmt, sh *script, loop func()) {
	owing := g.owing == s
	if !g.isCarded(sh) {
		loop()
		return
	}
	id, totals, at := g.blockFor(sh, 0)
	need := needed{}
	for _, in := range sh.inputs {
		need = need.with(g.needs(in.x))
	}
	for _, c := range sh.columns {
		need = need.with(g.needs(c.from)).with(g.needs(c.to))
	}
	for _, t := range sh.totals {
		need = need.with(g.needs(&Assign{Target: t.x, Value: &NumLit{}}))
	}
	g.ask(need)
	g.chants[id].Along = g.fn.Pos.File == g.prog.ready && slices.Contains([]string{"$near", "$paint", "$paintAll"}, g.fn.Name)

	ready := g.temp(Boolean)
	paint := paintingOf(s)
	var notes []int // locals with the lists of shapes
	if sh.font != nil {
		sh.font.x.(*Held).get = func() { g.expr(paint.font) }
	}
	g.fillBlock(sh, at, ready, nil, false)
	first, starts, count := id, -1, -1 // which chant goes to the card first
	if sh.counts != nil {
		first, starts = g.count(sh, paint, at, ready)
		count = g.temp(Boolean)
		g.chants[id].Along = true
	}
	many := 0
	for _, l := range sh.lists {
		many += b2i(l.vision != nil)
	}
	for _, l := range sh.lists {
		if l.vision != nil {
			if count >= 0 {
				g.countOf(starts, at, ready, len(notes), many, count)
			}
			g.makeNotes(l, paint, at, ready, count)
			notes = append(notes, g.temp(Boolean))
			g.op("i32.const", 0)
			g.op("i32.load", at+4*l.word)
			g.op("local.set", notes[len(notes)-1])
		}
	}
	if count >= 0 {
		g.release(Boolean, count)
		g.release(Boolean, starts)
	}
	var way *wayBack
	if g.taping {
		way = g.goBack(sh, ready)
		g.chants[id].Back = way.id
	}
	owing = g.saveForRedo(id, s, sh, totals, owing) && owing
	g.op("local.get", ready)
	g.release(Boolean, ready)
	g.op("if", valI32)
	g.op("i32.const", id)
	g.op("i32.const", 0)
	g.call("gpu")
	g.op("else")
	g.op("i32.const", 0)
	g.op("end")
	var debt *owed
	if owing {
		debt = &owed{sh: sh, id: id, totals: totals, number: g.temp(Boolean), vars: totalVars(sh)}
		g.op("local.tee", debt.number)
	}
	g.ran()
	g.op("if")
	g.either(func() {
		if way != nil {
			g.record(way)
		}
		if debt != nil {
			g.op("local.get", debt.number)
			g.op("i32.const", 1)
			g.op("i32.eq")
			g.op("if")
			g.addTotals(sh, totals, way)
			g.op("end")
		} else {
			g.addTotals(sh, totals, way)
		}
		g.paint(sh, paint, at, notes)
	}, func() {
		g.op("else")
		for _, o := range g.debts { // others may run during the loop, and look at a global variable
			if slices.ContainsFunc(o.vars, func(v *Var) bool { return v.Global }) {
				g.collect(o)
			}
		}
		g.guardLoop(s)
		loop()
		g.op("i32.const", first) // so that the host knows how long it took
		g.op("i32.const", 1)
		g.call("gpu")
		g.op("drop")
	})
	g.op("end")
	if debt != nil {
		g.debt = debt
	}
	if way != nil {
		g.stay(way)
	}
}

// isCarded reports whether a chant with this shader may go to the card here.
func (g *generator) isCarded(sh *script) bool { return sh != nil && (!g.taping || sh.learns != nil) }

// blockFor makes room for the totals and words of a shader, and more bytes.
func (g *generator) blockFor(sh *script, more int) (id, totals, at int) {
	for len(g.mod.data)%16 != 0 {
		g.mod.data = append(g.mod.data, 0)
	}
	totals = len(g.mod.data)
	at = totals + 16*len(sh.totals)
	g.mod.data = append(g.mod.data, make([]byte, at-totals+4*sh.words+more)...)
	id = len(g.chants)
	g.chants = append(g.chants, g.describe(sh, at))
	return id, totals, at
}

// fillBlock gives a shader its words. The local gets whether they are fine; for the way back and
// others that come along, that is about both shaders.
func (g *generator) fillBlock(sh *script, at, ready int, way *wayBack, also bool) {
	x := g.temp(Number)
	g.op("i32.const", 0)
	if sh.over != nil {
		sh.over.get()
		g.op("i32.load")
		g.op("i32.store", at+4)
		g.op("i32.const", 1)
	} else {
		cond := sh.count.Cond.(*Binary)
		g.expr(cond.R)
		g.getVar(sh.count.Init.(*VarDecl).Decls[0].Var)
		g.roundsOf(cond.Op, sh.step)
		for _, c := range sh.columns {
			g.op("i32.const", 0)
			g.expr(c.to)
			g.expr(c.from)
			g.roundsOf(c.op, c.step)
			g.f64(0) // so that two negative numbers do not make a positive one
			g.op("f64.max")
			g.op("local.tee", x)
			g.op("i32.trunc_sat_f64_s")
			g.op("i32.store", at+4*c.word)
			g.op("local.get", x)
			g.op("f64.mul")
		}
		g.op("local.tee", x)
		g.op("i32.trunc_sat_f64_s")
		g.op("i32.store", at+4)
		g.op("local.get", x)
		g.f64(0)
		g.op("f64.gt")
		g.op("local.get", x)
		g.f64(1 << 31)
		g.op("f64.lt")
		g.op("i32.and")
	}
	if also {
		g.op("local.get", ready)
		g.op("i32.and")
	}
	g.op("local.set", ready)
	for i, in := range sh.inputs {
		to := at + 4*in.word

		if in.kind == "mat4x4f" {
			g.op("i32.const", to)
			g.expr(in.x)
			g.op("i32.load", 8)
			g.op("i32.const", 64)
			g.op("memory.copy")
			if way != nil && in.on != 0 { // the matrix itself stands for its cells
				g.op("i32.const", 0)
				g.expr(in.x)
				g.callKernel("ad_held")
				g.op("i32.store", way.cells[i])
				g.op("i32.const", 0)
				g.op("i32.const", 0)
				g.op("i32.load", way.cells[i])
				g.op("i32.const", 0)
				g.op("i32.ne")
				g.op("i32.store", at+4*in.on)
			}
			continue
		}
		g.op("i32.const", 0)
		g.expr(in.x)
		switch {
		case isVector(in.kind):
			g.store(in.x.typ(), to)
		case in.kind == "f32":
			g.demote()
			g.op("f32.store", to)
		case in.sure:
			g.op("i32.store", to)
		default: // the shader only works if this is a whole number
			g.op("local.tee", x)
			g.op("i32.trunc_sat_f64_s")
			g.op("i32.store", to)
			g.op("i32.const", 0)
			g.op("i32.load", to)
			g.op("f64.convert_i32_s")
			g.op("local.get", x)
			g.op("f64.eq")
			g.op("local.get", ready)
			g.op("i32.and")
			g.op("local.set", ready)
		}
		if way != nil && in.on != 0 {
			g.op("i32.const", 0)
			g.cell()
			g.op("i32.store", way.cells[i])
			g.op("i32.const", 0)
			g.cell()
			g.op("i32.const", 0)
			g.op("i32.ne")
			g.op("i32.store", at+4*in.on)
		}
	}
	for _, l := range sh.lists {
		if h, ok := l.x.(*Held); ok && h.get == nil { // see backChant and makeNotes
			continue
		}
		if l.picks != nil { // the words in a field of each archetype
			call := l.x.(*Call)
			call.Args[0].(*Held).get = func() {
				g.expr(l.picks)
				g.callKernel("picked:%d", g.fieldAt(l.picked.X.typ(), l.picked.Field))
			}
		}
		g.op("i32.const", 0)
		g.expr(l.x)
		g.op("i32.store", at+4*l.word)
	}
	g.release(Number, x)
}

// roundsOf works out how many rounds there are from the difference between two numbers.
func (g *generator) roundsOf(op string, step int) {
	g.op("f64.sub")
	g.f64(float64(step))
	g.op("f64.div")
	if len(op) == 1 {
		g.op("f64.ceil")
	} else {
		g.op("f64.floor")
		g.f64(1)
		g.op("f64.add")
	}
}

func (g *generator) addTotals(sh *script, totals int, way *wayBack) {
	for i, t := range sh.totals {
		kind := t.x.typ()
		sum := g.temp(kind)
		g.op("i32.const", 0)
		g.load(kind, totals+16*i)
		g.op("local.set", sum)
		more := &Held{exprBase: exprBase{T: kind}, get: func() {
			g.op("local.get", sum)
			if way != nil && way.sums[i] != 0 {
				g.op("i32.const", 0)
				g.op("i32.const", 0)
				g.op("i32.load", way.sums[i])
				g.op("i32.store", adCell)
			} else if way != nil {
				g.noCell()
			}
		}}
		g.assign(&Assign{exprBase: exprBase{T: kind}, Op: "+", Target: t.x, Value: more}, false)
		g.release(kind, sum)
	}
}

func (g *generator) describe(sh *script, at int) chantJSON {
	out := chantJSON{Code: sh.code, At: at, Words: sh.words, Lists: []listJSON{}, Alone: sh.alone, Tape: sh.back != nil}
	for _, l := range sh.lists {
		out.Code += g.cards.layoutOf(l)
		t := g.usesOf(l)
		j := listJSON{Word: l.word, Rank: l.rank, Kind: l.code, Write: l.write, Old: l.old, Uses: t.reads, Writes: t.writes}
		for _, f := range g.cards.layouts[l.elem] {
			j.Fields = append(j.Fields, [3]any{g.fieldAt(l.elem, f.index), f.code, l.writesField(f.index)})
		}
		out.Lists = append(out.Lists, j)
	}
	for _, t := range sh.totals {
		kind := t.kind[:1]
		if isVector(t.kind) {
			kind = t.kind[3:4]
		}
		out.Totals = append(out.Totals, kind)
	}
	return out
}
