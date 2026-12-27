package compiler

import (
	"math"
	"strconv"
	"strings"
)

// "@gpu" before a chant means that its rounds may run at the same time, on the graphics
// card if there is one:
//
//	@gpu
//	chant (immortal p of all) { p.place += p.speed * dt; }
//
// It never changes what a program means, so what cannot go there is no mistake. It gets a
// warning, and the chant runs on the processor. This file finds out which chants can go to
// the graphics card, and shaders.go writes what runs there.
//
// It follows a round through the chant and the rituals that it calls, and notes where
// each archetype and list comes from. A round may change what is its own: the element it
// got, and what is at its own place of other lists. It may read everything else that no
// round changes, and add to a variable around the chant or to any place of a list.

// markGPU parses what follows "@gpu".
func (p *parser) markGPU() Stmt {
	at := p.advance().pos
	p.prog.study.charm(p.prog, p.cur())
	p.advance()
	s := p.statement()
	switch s := s.(type) {
	case *ForOf:
		s.gpu = &at
	case *For:
		s.gpu = &at
	default:
		p.prog.warn(at, uncounted)
	}
	return s
}

const uncounted = "only a chant over a list or with a counter can run on the graphics card, such as: chant (immortal i := range(n)); this one runs on the processor"

// atGPU recognizes "@gpu chant". Before anything else, @gpu is an enchantment like others.
func (p *parser) atGPU() bool {
	if !p.at("@") {
		return false
	}
	name, next := p.toks[p.i+1], p.toks[min(p.i+2, len(p.toks)-1)]
	return name.kind == tIdent && (name.text == "gpu" || p.prog.study.here(name.text)) && next.kind == tKeyword && next.text == "chant"
}

// warn adds a warning, unless it is there already: enchantments are checked for every use.
func (p *Program) warn(pos Pos, msg string) *Error {
	w := &Error{Pos: pos, Msg: msg}
	if pos.File < len(p.files) {
		w.File = p.files[pos.File].path
	}
	for _, known := range p.warnings {
		if known == w.Error() {
			return w
		}
	}
	p.warnings = append(p.warnings, w.Error())
	p.study.warn(w)
	return w
}

// origin says where a value comes from.
type origin struct {
	kind originKind
	root string // the list or archetype, such as "all" or "world.cells"
	key  string // of a part: where it is if no other round has it, otherwise ""; of an index: its step
}

type originKind int

const (
	value   originKind = iota // a number and the like, which every round has for itself
	index                     // a whole number that is different in every round
	outside                   // an archetype or list that is the same in every round
	part                      // an archetype in a list from outside
	fresh                     // an archetype that the round made
	lost                      // nothing is known, and there was a warning
	deeper                    // the counter of a nest, see nests.go; the key says which one
)

// touch is a use of something from outside.
type touch struct {
	root, key string
	write     bool
	sum       bool
	drawn     bool // by a shape
	pos       Pos
}

type localVar struct {
	fn    *Func
	index int
}

type rounds struct {
	c       *checker
	chant   *ForOf // or nil, if it has a counter
	warned  bool
	pos     Pos // of what is being looked at, in the chant itself
	vars    map[localVar]origin
	counter map[localVar]bool // hidden variables from before the chant that count rounds
	changed map[localVar]bool // variables that get other values
	touches []touch

	fn     *Func  // the ritual that was called, or nil
	why    string // what is wrong in it
	calls  []*Func
	known  map[string]called
	gives  []origin
	loops  int
	nests  []nest
	within int             // how many asks there are around
	shape  bool            // the ritual draws one
	sorts  map[string]bool // visions with shapes in order

	painting *painting         // for those, or nil
	texts    map[localVar]bool // variables with words for a text
}

type called struct {
	gives origin
	why   string
}

// checkRounds warns about a chant with @gpu that cannot go to the graphics card.
func (c *checker) checkRounds(s Stmt) {
	r := &rounds{c: c, vars: map[localVar]origin{}, counter: map[localVar]bool{}, changed: map[localVar]bool{}, known: map[string]called{}, sorts: map[string]bool{},
		texts: map[localVar]bool{}}
	r.painting = paintingOf(countedBy(s))
	switch s := s.(type) {
	case *ForOf:
		r.chant, r.pos = s, *s.gpu
		r.over(s)
	case *For:
		r.pos = *s.gpu
		r.counting(s)
	}
}

// counting looks at chant (mortal i = 0; i < n; i++), where only the last part changes i.
func (r *rounds) counting(s *For) {
	step := stepOf(s.Post)
	init, ok := s.Init.(*VarDecl)
	cond, compares := s.Cond.(*Binary)
	if !ok || !compares || step == "" || len(init.Decls) != 1 || init.Decls[0].Init == nil || !strings.Contains("< > <= >=", cond.Op) {
		r.c.prog.warn(r.pos, uncounted)
		return
	}
	v := init.Decls[0].Var
	if v == nil {
		return // there is a mistake in it
	}
	r.findChanged([]Stmt{s.Body})
	if !isVar(cond.L, v) || !isVar(targetOf(s.Post), v) || r.changed[key(v)] {
		r.c.prog.warn(r.pos, uncounted)
		return
	}
	r.set(v, origin{kind: index, key: step})
	r.expr(cond.R)
	r.nests = nestsIn(s.Body)
	r.stmt(s.Body)
	r.compare()
	s.card = r.finish(s, s, nil)
}

// finish writes the shader, unless there was a warning or a mistake.
func (r *rounds) finish(s, loop Stmt, before []Stmt) *script {
	if study := r.c.prog.study; r.warned || study != nil && study.trouble > 0 {
		return nil
	}
	sh := r.shade(loop, before)
	if sh != nil {
		if r.c.learned.chants[loop] || r.c.learned.chants[s] {
			sh.learns = r.shadeBack(loop, before)
		}
		r.c.shaded = true
		r.c.scripts = append(r.c.scripts, sh)
	}
	return sh
}

func isVar(e Expr, v *Var) bool {
	id, ok := e.(*Ident)
	return ok && id.Var != nil && key(id.Var) == key(v) && id.Var.Global == v.Global
}

func targetOf(e Expr) Expr {
	switch e := e.(type) {
	case *Assign:
		return e.Target
	case *Update:
		return e.Target
	}
	return nil
}

// stepOf returns how far i++ or i += 4 goes, or "" if that is not a written whole number.
func stepOf(e Expr) string {
	switch e := e.(type) {
	case *Update:
		return "1"
	case *Assign:
		if by, ok := constant(e.Value); ok && (e.Op == "+" || e.Op == "-") && isWholeNumber(by) && by != 0 {
			return strconv.Itoa(int(math.Abs(by)))
		}
	}
	return ""
}

// over looks at a chant over a list or a range.
func (r *rounds) over(s *ForOf) {
	if s.As == nil && s.X.typ() == "" {
		return // there is a mistake in it
	}
	if s.X.typ().isTome() {
		r.pos = s.X.position()
		r.cannot("a tome cannot go to the graphics card")
		return
	}
	r.findChanged([]Stmt{s})
	var loop Stmt = s
	var before []Stmt
	if b, ok := s.As.(*Block); ok {
		before = b.Body[:len(b.Body)-1]
		for _, before := range b.Body[:len(b.Body)-1] {
			if v, ok := before.(*VarDecl); ok {
				for _, d := range v.Decls {
					r.setBefore(d)
				}
			}
		}
		loop = b.Body[len(b.Body)-1]
	}
	switch l := loop.(type) {
	case *ForOf:
		if s.X.position().Line > 0 {
			r.pos = s.X.position()
		}
		own := origin{kind: index, key: "1"}
		r.set(l.Decl.Var, r.read(r.rootOf(l.X), l.X.typ().elem(), "0:1"))
		if l.Index != nil {
			r.set(l.Index.Var, own)
		}
		r.stmt(l.Body)
	case *For:
		if v, ok := l.Init.(*VarDecl); ok {
			o := origin{}
			if step := stepOf(l.Post); step != "" {
				o = origin{kind: index, key: step}
			}
			r.vars[key(v.Decls[0].Var)] = o
		}
		r.nests = nestsIn(l.Body)
		r.stmt(l.Body)
	}
	r.compare()
	card := r.finish(s, loop, before)
	switch l := loop.(type) {
	case *ForOf:
		l.card = card
	case *For:
		l.card = card
	}
}

func key(v *Var) localVar { return localVar{v.fn, v.Index} }

// findChanged notes the variables that get other values in some statements.
func (r *rounds) findChanged(body []Stmt) {
	walk(&Block{body}, func(n any) {
		var target Expr
		switch n := n.(type) {
		case *Assign:
			target = n.Target
		case *Update:
			target = n.Target
		}
		if m, ok := target.(*Member); ok && m.Lanes != nil {
			target = m.X
		}
		if id, ok := target.(*Ident); ok && id.Var != nil && !id.Var.Global {
			r.changed[key(id.Var)] = true
		}
	})
}

// setBefore notes a hidden variable that a flow sets before its chant.
func (r *rounds) setBefore(d *Declarator) {
	if d.Var == nil || d.Init == nil {
		return
	}
	if n, ok := d.Init.(*NumLit); ok && n.Val == -1 {
		r.vars[key(d.Var)] = origin{kind: index, key: "1"}
		r.counter[key(d.Var)] = true
		return
	}
	o := origin{}
	if d.Var.Type.isArray() || d.Var.Type.isGrid() {
		o = origin{kind: outside, root: r.rootOf(d.Init)}
	}
	r.vars[key(d.Var)] = o
}

func (r *rounds) set(v *Var, o origin) {
	if v == nil {
		return
	}
	if (o.kind == index || o.kind == deeper) && v.Name != " " && r.changed[key(v)] {
		o = origin{}
	}
	r.vars[key(v)] = o
}

// rootOf names what a chant goes over, which is worked out before it starts.
func (r *rounds) rootOf(e Expr) string {
	switch e := e.(type) {
	case *Ident:
		if e.Var != nil {
			if o, ok := r.vars[key(e.Var)]; ok && !e.Var.Global {
				return o.root
			}
			return e.Var.Name
		}
	case *Member:
		if e.Field >= 0 {
			return r.rootOf(e.X) + "." + e.Name
		}
	}
	return "list"
}

// ---- Warnings ----

const toCard, onCard = " cannot go to the graphics card", " cannot run on the graphics card"

// cannot warns about something, or notes it for the call that led here.
func (r *rounds) cannot(why string) origin {
	if r.fn == nil {
		r.say(r.pos, why)
	} else if r.why == "" {
		r.why = "in " + r.fn.title() + ", " + why
	}
	return origin{kind: lost}
}

func (r *rounds) say(pos Pos, why string) {
	r.warned = true
	r.c.prog.warn(pos, why+", so this chant runs on the processor")
}

func (r *rounds) at(pos Pos) {
	if r.fn == nil && pos.Line > 0 {
		r.pos = pos
	}
}

// compare looks for rounds that need what others change.
func (r *rounds) compare() {
	r.nests = r.nests[:r.depth(len(r.nests))]
	for i := range r.touches {
		r.touches[i].key, _, _ = strings.Cut(r.touches[i].key, "|")
	}
	// If a round adds to any place, that is the one that counts.
	first := map[string]touch{}
	for _, t := range r.touches {
		if w, ok := first[t.root]; t.write && (!ok || t.key == "" && w.key != "") {
			first[t.root] = t
		}
	}
	if r.painting != nil { // if pixels get a color, the other shapes need an order too
		drawn, set := map[string]bool{}, map[string]bool{}
		for _, t := range r.touches {
			drawn[t.root] = drawn[t.root] || t.drawn
			set[t.root] = set[t.root] || t.write && !t.sum
			if drawn[t.root] && set[t.root] {
				r.sorts[t.root] = true
			}
		}
	}
	for _, t := range r.touches {
		w, ok := first[t.root]
		all := w.sum && w.key == ""
		if r.sorts[t.root] { // no round may look at it, but all can change it, in their order
			ok, all = !t.write, false
			w.key = ""
		}
		switch {
		case !ok || all && t.sum || t.key == w.key && t.key != "":
		case all:
			r.say(t.pos, "'"+t.root+"' has its value only after the last round")
		case t.write:
			r.say(t.pos, "two rounds could change the same place in '"+t.root+"'")
		default:
			r.say(t.pos, "other rounds change '"+t.root+"' at the same time; read from one list and change another")
		}
	}
}

func (r *rounds) note(root, key string, write, sum bool) {
	r.touches = append(r.touches, touch{root, key, write, sum, r.shape, r.pos})
}

// unfit says why a value of a type cannot go to the graphics card, or gives "".
func (r *rounds) unfit(t Type) string {
	switch {
	case t == String:
		return "words" + toCard
	case t.isTome():
		return "a tome" + toCard
	case t.isMaybe() || t == nothing:
		return "something that may be void" + toCard
	case t == artifact:
		return "an artifact" + toCard
	case r.c.spirits[t] != nil:
		return "a spirit such as " + string(t) + toCard
	}
	return ""
}

// thing reports whether t is an archetype or a list.
func (r *rounds) thing(t Type) bool {
	return t.isArray() || t.isGrid() || r.c.archetypes[string(t)] != nil
}

// stored checks a field or an element of a list, which the graphics card would have to hold.
func (r *rounds) stored(name string, t Type) bool {
	if t != Number {
		return true
	}
	r.cannot("'" + name + "' holds numbers with 64 bits, but the graphics card only has 32: make it a float or an int")
	return false
}

// read is an element of type t of a list from outside.
func (r *rounds) read(root string, t Type, key string) origin {
	if why := r.unfit(t); why != "" {
		return r.cannot(why)
	}
	if t.isArray() || t.isGrid() {
		return r.cannot("a list of lists" + toCard)
	}
	if r.thing(t) {
		return origin{part, root, key}
	}
	if r.stored(root, t) {
		r.note(root, key, false, false)
	}
	return origin{}
}

// watched warns if a curse has to look after each change of something.
func (r *rounds) watched(name string, s source) {
	for _, cu := range r.c.prog.Curses {
		if cu.sources[s] {
			r.cannot("a curse watches '" + name + "' after every change")
			return
		}
	}
}

// ---- Statements ----

func (r *rounds) stmts(list []Stmt) {
	for _, s := range list {
		r.stmt(s)
	}
}

func (r *rounds) stmt(s Stmt) {
	switch s := s.(type) {
	case *VarDecl:
		for _, d := range s.Decls {
			r.at(d.Pos)
			o := origin{}
			if d.Var != nil && d.Var.Type == String && d.Init != nil && r.painting != nil && !r.changed[key(d.Var)] {
				r.wording(d.Init)
				r.texts[key(d.Var)] = true
			} else if d.Init != nil {
				o = r.expr(d.Init)
			}
			r.set(d.Var, o)
		}
	case *ExprStmt:
		switch x := s.X.(type) {
		case *Assign:
			r.assign(x, true)
		case *Update:
			r.update(x, true)
		default:
			r.expr(x)
		}
	case *Block:
		r.stmts(s.Body)
	case *If:
		if by, ok := s.Cond.(*Call); ok && by.Builtin == "$onCard" { // the rest is only for the processor
			r.stmt(s.Then)
			return
		}
		r.expr(s.Cond)
		r.within++
		r.stmt(s.Then)
		if s.Else != nil {
			r.stmt(s.Else)
		}
		r.within--
	case *While:
		r.expr(s.Cond)
		r.loop(s.Body)
	case *DoWhile:
		r.loop(s.Body)
		r.expr(s.Cond)
	case *For:
		if s.Init != nil {
			r.stmt(s.Init)
		}
		for i, n := range r.nests {
			if n.loop == s {
				r.vars[key(s.Init.(*VarDecl).Decls[0].Var)] = origin{kind: deeper, key: itoa(i)}
			}
		}
		if s.Cond != nil {
			r.expr(s.Cond)
		}
		if s.Post != nil {
			r.stmt(&ExprStmt{s.Post})
		}
		r.loop(s.Body)
	case *ForOf:
		if s.As != nil {
			r.stmt(s.As)
			return
		}
		o := r.expr(s.X)
		e := origin{kind: lost}
		if o.kind == outside && s.X.typ().isArray() {
			e = r.read(o.root, s.X.typ().elem(), "")
		}
		r.set(s.Decl.Var, e)
		if s.Index != nil {
			r.set(s.Index.Var, origin{})
		}
		r.loop(s.Body)
	case *Return:
		o := origin{}
		if r.fn == nil {
			r.at(s.Pos)
			r.cannot("'give' would end the chant early")
			return
		}
		if s.X != nil {
			o = r.expr(s.X)
		}
		r.gives = append(r.gives, o)
	case *Doom:
		r.at(s.X.position())
		r.cannot("doom" + onCard)
	case *Falter:
		r.at(s.Pos)
		r.cannot("falter" + onCard)
	case *Bury:
		r.at(s.Pos)
		r.cannot("bury" + onCard)
	case *Branch:
		if !s.Continue && r.loops == 0 {
			r.at(s.Pos)
			r.cannot("'banish' would end the chant early")
		}
	}
}

func (r *rounds) loop(body Stmt) {
	r.loops++
	r.stmt(body)
	r.loops--
}

// ---- Expressions ----

func (r *rounds) exprs(list []Expr) {
	for _, e := range list {
		r.expr(e)
	}
}

func (r *rounds) flow(f *Flow) origin {
	r.stmts(f.Body)
	if f.Out == nil {
		return origin{}
	}
	return r.expr(f.Out)
}

func (r *rounds) expr(e Expr) origin {
	if e == nil || e.typ() == "" { // this is a mistake already
		return origin{kind: lost}
	}
	if isVoid(e) { // what it is compared with or put into has a warning
		return origin{kind: lost}
	}
	r.at(e.position())
	if entryOf(e) != nil {
		return r.cannot("a tome" + toCard)
	}
	if why := r.unfit(e.typ()); why != "" {
		if id, ok := e.(*Ident); ok && id.Var != nil && r.vars[key(id.Var)].kind == lost && !id.Var.Global {
			return origin{kind: lost} // that was said where it was made
		}
		return r.cannot(why)
	}
	if f := e.swap(); f != nil {
		return r.flow(f)
	}
	switch e := e.(type) {
	case *NumLit, *BoolLit:
	case *ArrayLit:
		if !e.T.isFixed() {
			return r.cannot("a new list" + toCard)
		}
		r.exprs(e.Elems)
	case *Ident:
		return r.use(e.Var)
	case *Unary:
		if e.Call != nil {
			return r.expr(e.Call)
		}
		r.expr(e.X)
	case *Binary:
		return r.binary(e)
	case *Logical:
		return r.either(r.expr(e.L), r.expr(e.R))
	case *Is:
		r.expr(e.X)
	case *Ternary:
		r.expr(e.Cond)
		return r.either(r.expr(e.Then), r.expr(e.Else))
	case *Assign:
		return r.assign(e, false)
	case *Update:
		r.update(e, false)
	case *Member:
		return r.member(e)
	case *Index:
		return r.element(e, false)
	case *ArchetypeLit:
		for _, f := range r.c.archetypes[string(e.T)].Fields {
			if why := r.unfit(f.Type); why != "" {
				return r.cannot(why)
			}
			if r.thing(f.Type) {
				return r.cannot("an archetype with others or lists in it, such as " + string(e.T) + "," + toCard)
			}
		}
		for _, f := range e.Fields {
			r.expr(f.Value)
		}
		return origin{kind: fresh}
	case *Pass:
		var args []origin
		for _, v := range e.Vars {
			args = append(args, r.use(v))
		}
		return r.enter(e.Fn, args)
	case *Call:
		return r.call(e)
	case *Salvage:
		return r.cannot("salvage" + onCard)
	case *Coven:
		return r.cannot("a coven" + onCard)
	case *CharmArg:
		return r.expr(e.X)
	default: // what a sigil already has
		return origin{kind: lost}
	}
	return origin{}
}

// entryOf returns e, or what it changes, if that is an entry of a tome.
func entryOf(e Expr) *Index {
	switch x := e.(type) {
	case *Assign:
		e = x.Target
	case *Update:
		e = x.Target
	}
	if i, ok := e.(*Index); ok && i.X != nil && i.X.typ().isTome() {
		return i
	}
	return nil
}

// use reads a variable.
func (r *rounds) use(v *Var) origin {
	if v == nil {
		return origin{}
	}
	if o, ok := r.vars[key(v)]; ok && !v.Global {
		return o
	}
	if r.thing(v.Type.base()) {
		return origin{kind: outside, root: v.Name}
	}
	r.note(v.Name, "", false, false)
	return origin{}
}

// either is one of two values.
func (r *rounds) either(a, b origin) origin {
	if a == b {
		return a
	}
	if a.kind == deeper {
		a = origin{}
	}
	if b.kind == deeper {
		b = origin{}
	}
	switch {
	case a == b:
		return a
	case a.kind == lost || b.kind == lost:
		return origin{kind: lost}
	case a.kind <= index && b.kind <= index:
		return origin{}
	case a.kind == part && b.kind == part && a.root == b.root:
		return origin{kind: part, root: a.root}
	}
	return r.cannot("an archetype or a list that is not always the same one" + toCard)
}

func (r *rounds) binary(e *Binary) origin {
	if e.Call != nil {
		if e.Op == ">" {
			r.expr(e.L)
			r.expr(e.R)
		}
		return r.expr(e.Call)
	}
	for _, x := range []Expr{e.L, e.R} {
		if x.typ().isArray() || x.typ().isGrid() {
			r.at(e.Pos)
			return r.cannot("calculating with a whole list" + onCard)
		}
	}
	l, right := r.expr(e.L), r.expr(e.R)
	if r.thing(e.L.typ()) || r.thing(e.R.typ()) {
		r.at(e.Pos)
		return r.cannot("comparing archetypes" + onCard)
	}
	// i * 4 + 1 is different in every round as well.
	if by, ok := constant(e.R); ok && l.kind == index && isWholeNumber(by) {
		step, _ := strconv.Atoi(l.key)
		if e.Op == "*" && step == 1 && by >= 1 {
			return origin{kind: index, key: strconv.Itoa(int(by))}
		}
		if e.Op == "+" && by >= 0 && by < float64(step) {
			return l
		}
	}
	if right.kind == lost && l.kind == lost {
		return l
	}
	return origin{}
}

func (r *rounds) member(e *Member) origin {
	if e.Flow != nil {
		return r.flow(e.Flow)
	}
	if e.Glyph >= 0 || e.X.typ() == "" { // a value of a glyph, or Math.PI
		return origin{}
	}
	o := r.expr(e.X)
	r.at(e.Pos)
	switch {
	case o.kind == lost || e.Lanes != nil:
		return origin{}
	case e.Field < 0:
		if e.T.isArray() { // the shape of a grid
			return origin{kind: outside, root: o.root + "." + e.Name}
		}
		return origin{}
	}
	t := e.T
	if e.From != "" {
		t = e.From
	}
	return r.field(o, e.Name, t)
}

// field reads a field of type t.
func (r *rounds) field(o origin, name string, t Type) origin {
	root := o.root + "." + name
	switch o.kind {
	case outside:
		if r.thing(t) {
			return origin{kind: outside, root: root}
		}
		r.note(root, "", false, false)
	case part:
		if r.thing(t) {
			return r.cannot("'" + name + "' is a list or another archetype inside of one, which" + toCard)
		}
		if r.stored(name, t) {
			r.note(root, o.key, false, false)
		}
	}
	return origin{}
}

// place works out which element an index means, if no other round has it.
func (r *rounds) place(e *Index) string {
	found, nests := "", ""
	if c, ok := e.I.(*Call); ok && c.Fn != nil && c.Fn.Name == "$spot" { // sky[y, x]
		if place := r.place(&Index{I: c.Args[1], More: c.Args[2:]}); place != "" {
			found = "spot " + place
		}
	}
	for i, x := range append([]Expr{e.I}, e.More...) {
		switch o := r.expr(x); {
		case o.kind == index && found == "":
			found = strconv.Itoa(i) + ":" + o.key
		case o.kind == deeper:
			nests += "|" + o.key + "|"
		}
	}
	if found == "" {
		return ""
	}
	return found + nests
}

// element is an element of a list, or a lane. If it is there to be changed, it is not read.
func (r *rounds) element(e *Index, change bool) origin {
	if e.Make != "" {
		return r.cannot("a new list" + toCard)
	}
	o := r.expr(e.X)
	place := r.place(e)
	r.at(e.Pos)
	t := e.X.typ()
	if o.kind != outside || !t.isArray() && !t.isGrid() {
		return origin{}
	}
	if m, ok := e.X.(*Member); ok && m.Field < 0 { // a size of a grid
		return origin{}
	}
	if !change {
		return r.read(o.root, t.elem(), place)
	}
	return origin{part, o.root, place}
}

// ---- Changes ----

func (r *rounds) assign(e *Assign, alone bool) origin {
	if e.typ() == "" || e.Swap != nil || entryOf(e) != nil {
		if e.Swap != nil && alone && entryOf(e) == nil {
			r.at(e.Pos)
			return r.flow(e.Swap)
		}
		return r.expr(e)
	}
	if why := r.unfit(e.Target.typ()); why != "" {
		r.at(e.Target.position())
		return r.cannot(why)
	}
	if t := e.Target.typ(); e.Op != "" && e.Call == nil && (t.isArray() || t.isGrid()) {
		r.at(e.Pos)
		return r.cannot("calculating with a whole list" + onCard)
	}
	r.change(e.Target, e.Pos, alone && (e.Op == "+" || e.Op == "-") && e.Call == nil)
	if e.Call != nil {
		return r.expr(e.Call)
	}
	r.expr(e.Value)
	return origin{}
}

func (r *rounds) update(e *Update, alone bool) {
	if e.Swap != nil || entryOf(e) != nil || e.typ() == "" {
		if e.Swap != nil && entryOf(e) == nil {
			r.at(e.Pos)
			r.flow(e.Swap)
			return
		}
		if entryOf(e) != nil {
			r.at(e.Pos)
			r.cannot("a tome" + toCard)
		}
		return
	}
	r.change(e.Target, e.Pos, alone)
}

// change looks at what an assignment changes. A sum is x += 1 as a statement.
func (r *rounds) change(to Expr, pos Pos, sum bool) {
	r.at(to.position())
	all := func(root string) {
		if sum {
			r.note(root, "", true, true)
			return
		}
		r.cannot("every round would change '" + root + "'; they can only add to it, as in x += 1")
	}
	switch to := to.(type) {
	case *Ident:
		if to.Var == nil {
			return
		}
		if _, ok := r.vars[key(to.Var)]; ok && !to.Var.Global {
			switch {
			case r.counter[key(to.Var)] && r.within > 0:
				if r.chant.Index != nil {
					r.pos = r.chant.Index.Pos
				}
				r.cannot("the index after filter() depends on the rounds before")
			case r.thing(to.Var.Type):
				r.cannot("'" + to.Name + "' stands for different archetypes or lists, which" + toCard)
			}
			return
		}
		if to.Var.Global {
			r.watched(to.Name, varSource(to.Var))
		}
		all(to.Var.Name)
	case *Member:
		if to.Lanes != nil {
			r.change(to.X, pos, sum)
			return
		}
		if to.Field < 0 {
			return
		}
		o := r.expr(to.X)
		r.at(to.position())
		t := to.T
		if to.From != "" {
			t = to.From
		}
		root := o.root + "." + to.Name
		if o.kind == outside || o.kind == part {
			for _, s := range fieldSources(r.c.prog, to.X.typ(), to.Name) {
				r.watched(to.Name, s)
			}
		}
		switch {
		case o.kind == outside:
			all(root)
		case o.kind != part:
		case r.thing(t):
			r.cannot("'" + to.Name + "' is a list or another archetype inside of one, which" + toCard)
		case o.key == "":
			r.cannot("a round can only change its own element of '" + o.root + "'")
		case r.stored(to.Name, t):
			r.note(root, o.key, true, false)
		}
	case *Index:
		if to.X.typ().isFixed() {
			r.place(to)
			r.change(to.X, pos, sum)
			return
		}
		o := r.element(to, true)
		if o.kind != part {
			return
		}
		r.watched(o.root, arraySource(to.X.typ()))
		t := to.X.typ().elem()
		switch {
		case r.unfit(t) != "":
			r.cannot(r.unfit(t))
		case r.thing(t):
			r.cannot("putting another archetype into a list" + onCard)
		case sum && o.key == "" && (t == Float || t == Int || t.isVec()):
			to.adds = true
			r.note(o.root, "", true, true)
		case o.key == "":
			r.cannot("a round can only change its own place in '" + o.root + "'")
		case r.stored(o.root, t):
			r.note(o.root, o.key, true, sum && (t == Float || t == Int || t.isVec()))
		}
	}
}

// ---- Calls ----

func (r *rounds) call(e *Call) origin {
	if e.Flow != nil {
		return r.flow(e.Flow)
	}
	if e.Fn != nil {
		var args []origin
		_, shape := r.c.draws(e.Fn)
		for _, a := range e.Args {
			if shape && a.typ() == String {
				r.wording(a)
				args = append(args, origin{})
				continue
			}
			args = append(args, r.expr(a))
		}
		r.at(e.Pos)
		if id, ok := e.Callee.(*Ident); ok {
			r.at(id.Pos)
		}
		return r.enter(e.Fn, args)
	}
	name := ""
	switch f := e.Callee.(type) {
	case *Ident:
		r.at(f.Pos)
		name = f.Name
	case *Member:
		name = f.Name
		if e.Builtin == "array.push" && isHidden(f.X) { // the result of map(); that was said
			return origin{kind: lost}
		}
	}
	switch {
	case e.Builtin == "$hit":
		corners := r.expr(e.Args[0])
		r.exprs(e.Args[1:])
		return r.read(corners.root, "float4", "")
	case e.Builtin == "$swap":
		heads := r.expr(e.Args[0])
		r.exprs(e.Args[1:])
		r.note(heads.root, "", true, true)
		return origin{}
	case e.Builtin == "$room":
		return r.cannot("a new list" + toCard)
	case e.Builtin == "Math.random":
		return r.cannot("Math.random()" + onCard)
	case strings.HasPrefix(e.Builtin, "lane."):
		if m, ok := e.Callee.(*Member); ok {
			r.expr(m.X)
		}
	case strings.HasPrefix(e.Builtin, "Math."), e.Builtin == "pack", e.Builtin == "isNaN":
	default:
		return r.cannot(name + "()" + onCard)
	}
	r.exprs(e.Args)
	return origin{}
}

// wording looks at the words for a text; see the one in shapes.go.
func (r *rounds) wording(e Expr) {
	if e.typ() != String {
		r.expr(e)
		return
	}
	r.at(e.position())
	if e.swap() == nil {
		switch e := e.(type) {
		case *StrLit:
			return
		case *TemplateLit:
			for _, part := range e.Parts {
				r.wording(part)
			}
			return
		case *Binary:
			if e.Op == "+" && e.Call == nil {
				r.wording(e.L)
				r.wording(e.R)
				return
			}
		case *Ternary:
			r.expr(e.Cond)
			r.wording(e.Then)
			r.wording(e.Else)
			return
		case *Ident:
			if e.Var == nil {
				return
			}
			if _, own := r.vars[key(e.Var)]; !own || e.Var.Global || r.texts[key(e.Var)] {
				return
			}
		case *Index:
			if o := r.expr(e.X); o.kind == outside && e.X.typ().isArray() {
				r.place(e)
				return
			}
		case *Member:
			if e.Field >= 0 && e.Flow == nil {
				if o := r.expr(e.X); o.kind != fresh {
					return
				}
			}
		}
	}
	r.at(e.position())
	r.cannot("words" + toCard)
}

// enter follows a call into the ritual.
func (r *rounds) enter(f *Func, args []origin) origin {
	if f.Declared {
		return r.cannot("'" + f.Name + "' comes from JavaScript, which" + onCard)
	}
	if f.kind == "runes" {
		return r.cannot("'" + f.Name + "' is made of runes, which" + onCard)
	}
	for _, g := range r.calls {
		if g == f {
			return r.cannot("'" + f.Name + "' calls itself, which" + onCard)
		}
	}
	if len(f.vars) != len(args) { // there is a mistake in it
		return origin{kind: lost}
	}
	inOrder, shape := r.c.draws(f)
	if inOrder && args[0].kind == outside {
		r.sorts[args[0].root+".pixels"] = true
		r.watched(args[0].root, arraySource("float4[]"))
		if f.Name == "$stamp" && args[1].kind == outside {
			r.note(args[1].root+".pixels", "", false, false)
		}
		return origin{}
	}
	id := f.Name + " " + strconv.Itoa(f.Pos.File) + ":" + strconv.Itoa(f.Pos.Line) + ":" + strconv.Itoa(f.Pos.Col) + f.charm
	for _, a := range args {
		id += " " + strconv.Itoa(int(a.kind)) + a.root + " " + a.key
	}
	res, ok := r.known[id]
	if !ok {
		was := *r
		r.fn, r.why, r.calls, r.gives, r.loops, r.within = f, "", append(r.calls[:len(r.calls):len(r.calls)], f), nil, 0, 0
		r.shape = r.shape || shape
		r.findChanged(f.Body)
		for i, v := range f.vars {
			r.set(v, args[i])
		}
		r.stmts(f.Body)
		for i, o := range r.gives {
			if i == 0 {
				res.gives = o
			} else {
				res.gives = r.either(res.gives, o)
			}
		}
		res.why = r.why
		r.fn, r.why, r.calls, r.gives, r.loops, r.within, r.shape = was.fn, was.why, was.calls, was.gives, was.loops, was.within, was.shape
		r.known[id] = res
	}
	if res.why != "" {
		if r.fn == nil {
			r.say(r.pos, res.why)
		} else if r.why == "" {
			r.why = res.why
		}
		if res.gives.kind != value {
			return origin{kind: lost}
		}
	}
	return res.gives
}

// checkGPU looks at every chant with @gpu.
func (c *checker) checkGPU() {
	for _, s := range c.gpu {
		c.prog.try(func() { c.checkRounds(s) })
	}
}
