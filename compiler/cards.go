package compiler

import (
	"slices"
	"strings"
)

// Lists on the graphics card
//
// What a chant with @gpu has used stays on the card, so that the next chant finds it there.
// So the memory of the program may be behind: the hosts copy a list back when the program
// needs it. This tells them when.
//
// The hosts know nothing about the program, so it asks them before it reads or changes what
// a chant may have on the card. As for curses, that goes by type: a kind is a field of an
// archetype, or the elements of all lists with the same type of elements. Each has a bit in
// two words of the memory, which the hosts set: whether the card has something newer, and
// whether it has anything at all. Only if a bit is set, the program calls "settle".
//
// A statement asks once, before it starts, for everything in it: also a loop, if no chant can
// run inside of it. If a chant or a ritual with one runs in the middle of a statement, it asks
// again right after that. So whenever a statement goes on, what its own expressions need is
// there; "after" is that for all statements around this place. What is certainly there already
// is in "sure".
//
// Kinds are too coarse for vectors and matrices: whoever looks at one number does not want to
// wait for all results so far. If a list is in a variable that stays the same during the
// statement, or in a field of what is there that the program never changes, it asks for this
// one, and if it comes from a call or an operator, right after that; see "current" in works.go.

// needed is what something reads and changes: bits of kinds, and variables.
type needed struct {
	reads, writes uint32
	vars          []neededVar
}

type neededVar struct {
	v      *Var
	path   string // the fields from there to the list
	x      Expr
	writes bool
}

func (x neededVar) is(o neededVar) bool { return x.v == o.v && x.path == o.path }

func (t needed) has(o neededVar) bool {
	return slices.ContainsFunc(t.vars, func(x neededVar) bool { return x.is(o) && (x.writes || !o.writes) })
}

func (t needed) and(o needed) needed {
	out := needed{reads: t.reads & o.reads, writes: t.writes & o.writes}
	for _, x := range t.vars {
		if o.has(x) {
			out.vars = append(out.vars, x)
		}
	}
	return out
}

// with also has what o has. Something that may be changed may be read.
func (t needed) with(o needed) needed {
	out := needed{t.reads | o.reads | o.writes, t.writes | o.writes, slices.Clone(t.vars)}
	for _, x := range o.vars {
		if !out.has(x) {
			out.vars = append(slices.DeleteFunc(out.vars, func(y neededVar) bool { return y.is(x) }), x)
		}
	}
	return out
}

// without lacks what o has.
func (t needed) without(o needed) needed {
	out := needed{reads: t.reads &^ o.reads, writes: t.writes &^ o.writes}
	for _, x := range t.vars {
		if !o.has(x) {
			out.vars = append(out.vars, x)
		}
	}
	return out
}

type cards struct {
	at      int      // of the two words
	kinds   []string // as the hosts call them
	bits    map[source]uint32
	layouts map[Type][]*fieldUse // the fields of archetypes that any chant uses
	runs    map[*Func]bool       // rituals that may run a chant on the card, or an operation
	curses  bool                 // whether curses may
	changes map[source]bool      // fields that get another value somewhere
	checked map[Expr]bool        // their values have to be up to date at once
	found   needed               // what needs() has come across
	known   []*Var               // that have a value already; parameters are not here
	loop    Stmt                 // if needs() is for a part of one, which may change variables
	sure    needed
	after   needed
}

type cardsJSON struct {
	At    int      `json:"at"`
	Kinds []string `json:"kinds"` // for each bit, but the last one is for all others as well
}

const everything = ^uint32(0)

func elemSource(t Type) source {
	if t == Mat4 { // nothing else has its numbers
		return "float4x4"
	}
	return source("[]" + t.elem())
}

func (cs *cards) bit(s source) uint32 {
	if b, ok := cs.bits[s]; ok {
		return b
	}
	b := uint32(1) << min(len(cs.kinds), 31)
	cs.bits[s] = b
	name := string(s)
	if elem, ok := strings.CutPrefix(name, "[]"); ok {
		name = "[]" + Type(elem).js()
	}
	cs.kinds = append(cs.kinds, name)
	return b
}

// startCards finds out what chants use, if any can go to the card. In a program that
// multiplies matrices, that can as well.
func (g *generator) startCards(scripts []*script, funcs []*Func, matmul bool) {
	if len(scripts) == 0 && !matmul {
		return
	}
	cs := &cards{at: g.reserve(8), kinds: []string{}, bits: map[source]uint32{}, layouts: map[Type][]*fieldUse{}, runs: map[*Func]bool{}, changes: map[source]bool{}, checked: map[Expr]bool{}}
	g.cards = cs
	for _, f := range funcs {
		walk(&Block{f.Body}, func(n any) {
			var to Expr
			switch n := n.(type) {
			case *Assign:
				to = n.Target
			case *Update:
				to = n.Target
			}
			if m, ok := to.(*Member); ok && m.Field >= 0 && m.Lanes == nil {
				for _, s := range fieldSources(g.prog, m.X.typ(), m.Name) {
					cs.changes[s] = true
				}
			}
		})
	}
	cs.bit("[]float")
	for _, sh := range slices.Clone(scripts) {
		if sh.learns != nil {
			scripts = append(slices.Clip(scripts), sh.learns)
		}
	}
	for _, sh := range scripts {
		for _, l := range sh.lists {
			cs.bit(elemSource(l.x.typ()))
			if l.code == "m" {
				cs.bit(elemSource(Mat4))
			}
			for _, f := range l.fields {
				if !slices.ContainsFunc(cs.layouts[l.elem], func(o *fieldUse) bool { return o.index == f.index }) {
					cs.layouts[l.elem] = append(cs.layouts[l.elem], &fieldUse{index: f.index, code: f.code})
				}
			}
		}
	}
	for _, sh := range scripts { // in this order, which is the same in both compilers
		for _, l := range sh.lists {
			at := 0
			slices.SortFunc(cs.layouts[l.elem], func(a, b *fieldUse) int { return a.index - b.index })
			for _, f := range cs.layouts[l.elem] {
				f.at = at
				at += f.lanes()
				cs.bit(g.fieldKind(l.elem, f))
				if f.code == "m" {
					cs.bit(elemSource(Mat4))
				}
			}
		}
	}
	for again := true; again; {
		again = false
		for _, f := range funcs {
			if !cs.runs[f] && g.runs(&Block{f.Body}) {
				cs.runs[f], again = true, true
			}
		}
		for _, cu := range g.curses {
			if !cs.curses && (cs.runs[cu.Fn] || g.runs(cu.Cond)) {
				cs.curses, again = true, true
			}
		}
	}
}

func (g *generator) fieldKind(t Type, f *fieldUse) source {
	return fieldSource(t, g.fields[t][f.index].Name)
}

func (f *fieldUse) lanes() int {
	switch f.code {
	case "2", "3", "4":
		return int(f.code[0] - '0')
	case "m":
		return 16
	}
	return 1
}

// layoutOf writes where a shader finds the fields of the archetypes in a list.
func (cs *cards) layoutOf(l *listing) string {
	out, size := "", 0
	for _, f := range cs.layouts[l.elem] {
		out += "const " + l.name + "f" + itoa(f.index) + " = " + itoa(f.at) + ";\n"
		size = f.at + f.lanes()
	}
	if size > 0 {
		out += "const " + l.name + "s = " + itoa(size) + ";\n"
	}
	return out
}

// usesOf is what the card has of a list, and what a chant changes there.
func (g *generator) usesOf(l *listing) needed {
	cs := g.cards
	out := needed{reads: cs.bits[elemSource(l.x.typ())]}
	if l.code == "m" {
		out.reads |= cs.bits[elemSource(Mat4)]
	}
	if l.write && l.code != "" {
		out.writes = out.reads
	}
	for _, f := range cs.layouts[l.elem] {
		bit := cs.bits[g.fieldKind(l.elem, f)]
		out.reads |= bit
		if f.code == "m" {
			out.reads |= cs.bits[elemSource(Mat4)]
		}
		if l.writesField(f.index) {
			out.writes |= bit
		}
	}
	return out
}

func (l *listing) writesField(index int) bool {
	return slices.ContainsFunc(l.fields, func(f *fieldUse) bool { return f.index == index && f.write })
}

// ---- What a statement needs ----

// runs reports whether a chant may go to the card while n runs.
func (g *generator) runs(n any) bool {
	cs, found := g.cards, false
	walk(n, func(n any) {
		switch n := n.(type) {
		case *For:
			found = found || g.isCarded(n.card)
		case *ForOf:
			found = found || g.isCarded(n.card)
		case *Pass:
			found = found || cs.runs[n.Fn]
		case *Binary, *Unary:
			found = found || g.cardedNode(n)
		case *Call:
			found = found || n.Fn != nil && cs.runs[n.Fn] || cs.curses && changesList(n.Builtin) || g.cardedNode(n) || learnsOnCard(n.Builtin)
		case *Coven:
			for _, a := range n.Arms {
				found = found || cs.runs[a.Fn]
			}
		case *Assign:
			found = found || cs.curses || g.cardedNode(n)
		case *Update, *VarDecl, *Curse:
			found = found || cs.curses
		}
	})
	return found
}

// learnsOnCard is for calls that see to vectors and matrices themselves.
func learnsOnCard(builtin string) bool {
	return builtin == "gradient" || builtin == "descend" || builtin == "adam"
}

func changesList(builtin string) bool {
	switch builtin {
	case "array.push", "array.pop", "grid.fill", "descend", "adam":
		return true
	}
	return false
}

// cardedNode reports whether n is an operation that sees to its operands itself.
func (g *generator) cardedNode(n any) bool {
	switch n := n.(type) {
	case *Binary:
		return n.Call == nil && n.T.isFloats() && (n.Op != "@" || n.L.typ().rank() > 1 && n.R.typ().rank() > 1)
	case *Unary:
		return n.Call == nil && n.Op == "-" && n.T.isFloats()
	case *Assign:
		return n.Op != "" && n.Op != "@" && n.Call == nil && n.T.isFloats()
	case *Call:
		name, ok := strings.CutPrefix(n.Builtin, "grid.")
		if !ok || n.Flow != nil {
			return false
		}
		if m, ok := n.Callee.(*Member); ok {
			return m.X.typ().isFloats() && (name == "copy" || name == "reshape" || name == "row" || name == "slice")
		}
		if len(n.Args) == 0 || !n.Args[0].typ().isFloats() {
			return false
		}
		switch name {
		case "fill", "uniform", "normal", "dropout", "floats", "halves", "ints", "bytes", "tinies", "numbers", "matrix", "toHex", "fromHex":
			return false
		}
		return true
	}
	return false
}

// needs returns what the parts read and change.
//
// What parts have inside of statements is only there to ask early, since each statement asks
// for itself. So variables that they declare do not matter.
func (g *generator) needs(parts ...any) needed {
	var own map[*Var]bool // that statements in the parts declare, and no value of a flow uses
	isOwn := func(v *Var) bool {
		if own == nil {
			own = map[*Var]bool{}
			var out []*Var
			for _, n := range parts {
				walk(n, func(n any) {
					if d, ok := n.(*VarDecl); ok {
						for _, d := range d.Decls {
							own[d.Var] = true
						}
					} else if f := flowOf(n); f != nil && f.Out != nil {
						if _, ok := f.Out.(*Ident); !ok {
							walk(f.Out, func(n any) {
								if i, ok := n.(*Ident); ok {
									out = append(out, i.Var)
								}
							})
						}
					}
				})
			}
			for _, v := range out {
				delete(own, v)
			}
		}
		return own[v]
	}
	var changes map[string]bool // of the variables that they assign to
	asks := func(x Expr, writes bool) bool {
		list, t := x, x.typ()
		if t == String || t == Mat4 || !t.movable() {
			return false
		}
		root, path := g.steady(x)
		if root != nil {
			x := root
			if x.Var == nil || g.w != nil || x.swap() != nil || x.Var.Global && path != "" { // it may not be there yet
				return false
			}
			if !x.Var.Global && !x.Var.param && !slices.Contains(g.cards.known, x.Var) {
				return isOwn(x.Var)
			}
			if !x.Var.Const {
				if changes == nil {
					changes = map[string]bool{}
					for _, n := range append([]any{g.cards.loop}, parts...) {
						for name := range changedIn(n) {
							changes[name] = true
						}
					}
				}
				if x.Var.Global || changes[x.Name] && (x.Name != " " || isTarget(x.Var, append([]any{g.cards.loop}, parts...))) {
					return false
				}
			}
			if g.cards.bits[elemSource(t)] == 0 { // no chant has any of these
				return true
			}
			g.cards.found = g.cards.found.with(needed{vars: []neededVar{{x.Var, path, list, writes}}})
			return true
		}
		switch x := x.(type) {
		case *Binary, *Unary, *Call:
			if writes || x.(Expr).swap() != nil {
				return false
			}
			g.cards.checked[x.(Expr)] = true
			return true
		}
		return false
	}
	outer := g.cards.found
	g.cards.found = needed{}
	out := g.needsOf(asks, parts)
	out = out.with(g.cards.found)
	g.cards.found = outer
	return out
}

// steady returns the variable at the start of x and the fields after it, if they are always the
// same as long as the variable is, or nil.
func (g *generator) steady(x Expr) (*Ident, string) {
	switch x := x.(type) {
	case *Ident:
		return x, ""
	case *Member:
		t := x.X.typ()
		if x.swap() != nil || x.Flow != nil || x.Field < 0 || t.isMaybe() || g.fields[t] == nil || g.cards.changes[fieldSource(t, x.Name)] {
			return nil, ""
		}
		root, path := g.steady(x.X)
		return root, path + "." + x.Name
	}
	return nil, ""
}

func (g *generator) steadyList(x Expr) {
	if m, ok := x.(*Member); ok {
		g.steadyList(m.X)
		g.op("i32.load", g.placeOf(m))
		return
	}
	g.getVar(x.(*Ident).Var)
}

// isTarget reports whether parts assign to v. Hidden variables all have the same name.
func isTarget(v *Var, parts []any) bool {
	found := false
	for _, n := range parts {
		walk(n, func(n any) {
			var to Expr
			switch n := n.(type) {
			case *Assign:
				to = n.Target
			case *Update:
				to = n.Target
			}
			if i, ok := to.(*Ident); ok && i.Var == v {
				found = true
			}
		})
	}
	return found
}

func changedIn(n any) map[string]bool {
	if s, ok := n.(Stmt); ok {
		return changed([]Stmt{s})
	}
	if e, ok := n.(Expr); ok && e != nil {
		return changed([]Stmt{&ExprStmt{X: e}})
	}
	return nil
}

func (g *generator) needsOf(list func(x Expr, writes bool) bool, parts []any) needed {
	var out needed
	kinds := g.cards.bits
	var seen []Type
	var deep func(t Type, writes bool)
	add := func(s source, writes bool) {
		out.reads |= kinds[s]
		if writes {
			out.writes |= kinds[s]
		}
	}
	learning := false
	deep = func(t Type, writes bool) { // everything in a t
		t = t.base()
		if s := g.spirit(t); s != nil {
			for _, o := range s.Of {
				deep(o.Type, writes)
			}
		} else if t.isGrid() || t.isArray() || t == Mat4 {
			if learning && t.isFloats() {
				return
			}
			add(elemSource(t), writes)
			deep(t.elem(), writes)
		} else if fields := g.fields[t]; fields != nil && !slices.Contains(seen, t) {
			seen = append(seen, t)
			for _, f := range fields {
				add(fieldSource(t, f.Name), writes)
				deep(f.Type, writes)
			}
		}
	}
	whole := func(x Expr, writes bool) {
		if learning && x.typ().isFloats() {
			return
		}
		if x.typ() != "" && list(x, writes) {
			return
		}
		seen = nil
		deep(x.typ(), writes)
	}
	isList := func(t Type) bool { return t.isArray() || t.isGrid() || t == Mat4 }
	place := func(x Expr) { // that changes
		if m, ok := x.(*Member); ok && m.Lanes != nil {
			x = m.X
		}
		switch x := x.(type) {
		case *Member:
			if x.Flow == nil && x.Field >= 0 {
				for _, s := range fieldSources(g.prog, x.X.typ(), x.Name) {
					add(s, true)
				}
			}
		case *Index:
			if isList(x.X.typ()) && !list(x.X, true) {
				add(elemSource(x.X.typ()), true)
			}
		}
	}
	for _, n := range parts {
		walk(n, func(n any) {
			if e, ok := n.(Expr); ok && e.swap() != nil || g.cardedNode(n) {
				if c, ok := n.(*Call); ok && g.cardedNode(n) {
					for _, a := range c.Args[min(1, len(c.Args)):] {
						if !a.typ().isFloats() {
							whole(a, false)
						}
					}
				}
				return
			}
			switch n := n.(type) {
			case *Member:
				if n.Flow != nil {
					return
				}
				if n.Field >= 0 {
					for _, s := range fieldSources(g.prog, n.X.typ(), n.Name) {
						add(s, false)
					}
				} else if isList(n.X.typ()) && n.Name != "length" && n.Name != "shape" && !list(n.X, false) {
					add(elemSource(n.X.typ()), false)
				}
			case *Index:
				if isList(n.X.typ()) && !list(n.X, false) {
					add(elemSource(n.X.typ()), false)
				}
			case *ForOf:
				if n.As == nil && isList(n.X.typ()) && !list(n.X, false) {
					add(elemSource(n.X.typ()), false)
				}
			case *Assign:
				place(n.Target)
				if n.Call == nil && isList(n.T) && (n.Op != "" || n.T == Mat4) {
					if n.Op != "" {
						whole(n.Target, true)
					}
					whole(n.Value, false)
				}
			case *Update:
				place(n.Target)
			case *TemplateLit:
				for _, x := range n.Parts {
					whole(x, false)
				}
			case *Binary:
				if n.Call == nil && n.Op != "===" && n.Op != "!==" {
					whole(n.L, false)
					whole(n.R, false)
				}
			case *Unary:
				if n.Call == nil {
					whole(n.X, false)
				}
			case *Doom:
				whole(n.X, false)
			case *Call:
				if n.Flow != nil || n.Fn != nil || n.Builtin == "$behold" {
					return
				}
				if n.Builtin == "gradient" { // it goes back over all that the ritual has used
					out.reads = everything &^ kinds["[]float"]
				}
				learning = learnsOnCard(n.Builtin)
				defer func() { learning = false }()
				if m, ok := n.Callee.(*Member); ok && m.X.typ() != "" {
					whole(m.X, changesList(n.Builtin))
				}
				for _, a := range n.Args {
					whole(a, changesList(n.Builtin))
				}
			}
		})
	}
	return out
}

func (g *generator) spirit(t Type) *Spirit {
	for _, s := range g.prog.Spirits {
		if Type(s.Name) == t {
			return s
		}
	}
	return nil
}

// ---- Asking ----

// guard asks for what the parts need.
func (g *generator) guard(parts ...any) {
	if g.cards != nil {
		g.ask(g.needs(parts...))
	}
}

func (g *generator) ask(n needed) {
	cs := g.cards
	n = needed{}.with(n)
	cs.after = cs.after.with(n)
	g.settle(n.without(cs.sure))
	cs.sure = cs.sure.with(n)
}

// settle asks the host if one of the bits is set.
func (g *generator) settle(n needed) {
	for _, x := range n.vars {
		g.current(x.x.typ(), x.writes, func() { g.steadyList(x.x) })
	}
	n.reads &^= n.writes
	if n.reads|n.writes == 0 {
		return
	}
	bits := func(at int, mask uint32) {
		g.op("i32.const", 0)
		g.op("i32.load", at)
		if mask != everything {
			g.op("i32.const", int(int32(mask)))
			g.op("i32.and")
		}
	}
	if n.reads != 0 {
		bits(g.cards.at, n.reads)
	}
	if n.writes != 0 {
		bits(g.cards.at+4, n.writes)
	}
	if n.reads != 0 && n.writes != 0 {
		g.op("i32.or")
	}
	g.op("if")
	g.op("i32.const", int(int32(n.reads)))
	g.op("i32.const", int(int32(n.writes)))
	g.call("settle")
	g.op("end")
}

// current makes sure that the program can read a list, or change it.
func (g *generator) current(t Type, writes bool, get func()) {
	bit := int(int32(g.cards.bits[elemSource(t)]))
	if bit == 0 {
		return
	}
	at, how := g.cards.at, 1
	if writes {
		at, how = at+4, 3
	}
	g.op("i32.const", 0)
	g.op("i32.load", at)
	g.op("i32.const", bit)
	g.op("i32.and")
	g.op("if")
	get()
	g.op("i32.const", how)
	g.call("look")
	g.op("end")
}

// check does that for a value on the stack.
func (g *generator) check(t Type) {
	x := g.temp(Boolean)
	g.op("local.set", x)
	g.current(t, false, func() { g.op("local.get", x) })
	g.op("local.get", x)
	g.release(Boolean, x)
}

// made follows an operation that may have gone to the card. Only its result is new there.
func (g *generator) made() {
	cs := g.cards
	bit := cs.bits["[]float"]
	n := needed{reads: cs.after.reads & bit, writes: cs.after.writes & bit}
	g.settle(n)
	cs.sure.reads = cs.sure.reads&^bit | n.reads
	cs.sure.writes = cs.sure.writes&^bit | n.writes
}

// ran follows everything during which a chant may have gone to the card.
func (g *generator) ran() {
	if g.cards != nil {
		g.settle(g.cards.after)
		g.cards.sure = g.cards.after
	}
}

// ranFn follows a call of f.
func (g *generator) ranFn(f *Func) {
	if g.cards != nil && g.cards.runs[f] {
		g.ran()
	}
}

// guarded compiles a statement and asks before it.
func (g *generator) guarded(s Stmt) {
	cs := g.cards
	after, known := cs.after, cs.known
	runs := g.runs(s) || g.w != nil && mayWait(s)
	parts, loops := partsOf(s)
	cs.loop = nil
	if loops {
		cs.loop = s
	}
	if g.isCard(s) { // it asks by itself if the processor does it
		if l, ok := s.(*ForOf); ok {
			parts = []any{l.X}
		}
		g.guard(parts...)
	} else if loops && !runs {
		g.guard(s)
	} else {
		g.guardParts(s)
	}
	if loops && runs {
		cs.sure = cs.after
	}
	cs.loop = nil
	g.statement(s)
	cs.known = known
	if loops && runs {
		cs.sure = cs.after
	}
	changes := changedIn(s)
	if d, ok := s.(*VarDecl); ok { // in a loop, it is another one each time
		for _, v := range d.Decls {
			changes[v.Var.Name] = true
			cs.known = append(slices.Clone(cs.known), v.Var)
		}
	}
	cs.sure.vars = slices.DeleteFunc(slices.Clone(cs.sure.vars), func(x neededVar) bool { return changes[x.v.Name] })
	cs.after = after
}

func (g *generator) isCard(s Stmt) bool {
	switch s := s.(type) {
	case *For:
		return g.isCarded(s.card)
	case *ForOf:
		return g.isCarded(s.card)
	}
	return false
}

// partsOf returns what belongs to a statement itself, without other statements in it,
// and whether it is a loop.
func partsOf(s Stmt) ([]any, bool) {
	switch s := s.(type) {
	case *Block, *forOfBody:
		return nil, false
	case *If:
		return []any{s.Cond}, false
	case *While:
		return []any{s.Cond}, true
	case *DoWhile:
		return []any{s.Cond}, true
	case *For:
		return []any{s.Init, s.Cond, s.Post}, true
	case *ForOf:
		if s.As != nil {
			return nil, false
		}
		return []any{s.X}, true
	case *curseCheck:
		return []any{s.Cond}, false
	}
	return []any{s}, false
}

func (g *generator) guardParts(s Stmt) {
	parts, _ := partsOf(s)
	n := g.needs(parts...)
	if l, ok := s.(*ForOf); ok && l.As == nil && l.X.typ() != String {
		n.reads |= g.cards.bits[elemSource(l.X.typ())]
	}
	g.ask(n)
}

// guardLoop is for a chant that the processor does although it could go to the card.
func (g *generator) guardLoop(s Stmt) {
	g.cards.loop = s
	defer func() { g.cards.loop = nil }()
	var body Stmt
	switch s := s.(type) {
	case *For:
		body = s.Body
	case *ForOf:
		body = s.Body
	}
	if g.runs(body) {
		g.guardParts(s)
		g.cards.sure = g.cards.after
	} else {
		g.guard(s)
	}
}

// ranCurse follows a call that may set off a curse.
func (g *generator) ranCurse() {
	if g.cards != nil && g.cards.curses {
		g.ran()
	}
}

// either compiles two ways to go on, of which only one is taken.
func (g *generator) either(one, other func()) {
	if g.cards == nil {
		one()
		other()
		return
	}
	cs := g.cards
	sure, after := cs.sure, cs.after
	one()
	then := cs.sure
	cs.sure, cs.after = sure, after
	other()
	cs.sure, cs.after = cs.sure.and(then), after
}

// forget is for the start of a ritual.
func (g *generator) forget() {
	if g.cards != nil {
		g.cards.sure, g.cards.after, g.cards.known = needed{}, needed{}, nil
	}
}

// flowOf returns the statements that stand for an expression, if some do.
func flowOf(n any) *Flow {
	if e, ok := n.(Expr); ok && e.swap() != nil {
		return e.swap()
	}
	switch n := n.(type) {
	case *Call:
		return n.Flow
	case *Member:
		return n.Flow
	}
	return nil
}
