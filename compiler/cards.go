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

// needed is what something reads and changes: bits of kinds.
type needed struct{ reads, writes uint32 }

func (t needed) and(o needed) needed { return needed{t.reads & o.reads, t.writes & o.writes} }

// with also has what o has. Something that may be changed may be read.
func (t needed) with(o needed) needed {
	return needed{t.reads | o.reads | o.writes, t.writes | o.writes}
}

type cards struct {
	at      int      // of the two words
	kinds   []string // as the hosts call them
	bits    map[source]uint32
	layouts map[Type][]*fieldUse // the fields of archetypes that any chant uses
	runs    map[*Func]bool       // rituals that may run a chant on the card
	curses  bool                 // whether curses may
	sure    needed
	after   needed
}

type cardsJSON struct {
	At    int      `json:"at"`
	Kinds []string `json:"kinds"` // for each bit, but the last one is for all others as well
}

const everything = ^uint32(0)

func elemSource(t Type) source {
	if t == Mat4 {
		return "[]float"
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

// startCards finds out what chants use, if any can go to the card.
func (g *generator) startCards(scripts []*script, funcs []*Func) {
	if len(scripts) == 0 {
		return
	}
	cs := &cards{at: g.reserve(8), kinds: []string{}, bits: map[source]uint32{}, layouts: map[Type][]*fieldUse{}, runs: map[*Func]bool{}}
	g.cards = cs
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
			found = found || n.card != nil && !g.taping
		case *ForOf:
			found = found || n.card != nil && !g.taping
		case *Pass:
			found = found || cs.runs[n.Fn]
		case *Call:
			found = found || n.Fn != nil && cs.runs[n.Fn] || cs.curses && changesList(n.Builtin)
		case *Coven:
			for _, a := range n.Arms {
				found = found || cs.runs[a.Fn]
			}
		case *Assign, *Update, *VarDecl, *Curse:
			found = found || cs.curses
		}
	})
	return found
}

func changesList(builtin string) bool {
	switch builtin {
	case "array.push", "array.pop", "grid.fill", "descend", "adam":
		return true
	}
	return false
}

// needs returns what the parts read and change.
func (g *generator) needs(parts ...any) needed {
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
	deep = func(t Type, writes bool) { // everything in a t
		t = t.base()
		if s := g.spirit(t); s != nil {
			for _, o := range s.Of {
				deep(o.Type, writes)
			}
		} else if t.isGrid() || t.isArray() || t == Mat4 {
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
	whole := func(t Type, writes bool) {
		seen = nil
		deep(t, writes)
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
			if isList(x.X.typ()) {
				add(elemSource(x.X.typ()), true)
			}
		}
	}
	for _, n := range parts {
		walk(n, func(n any) {
			if e, ok := n.(Expr); ok && e.swap() != nil {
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
				} else if isList(n.X.typ()) && n.Name != "length" && n.Name != "shape" {
					add(elemSource(n.X.typ()), false)
				}
			case *Index:
				if isList(n.X.typ()) {
					add(elemSource(n.X.typ()), false)
				}
			case *ForOf:
				if n.As == nil && isList(n.X.typ()) {
					add(elemSource(n.X.typ()), false)
				}
			case *Assign:
				place(n.Target)
				if n.Call == nil && isList(n.T) {
					if n.Op != "" {
						whole(n.T, true)
					}
					whole(n.Value.typ(), false)
				}
			case *Update:
				place(n.Target)
			case *TemplateLit:
				for _, x := range n.Parts {
					whole(x.typ(), false)
				}
			case *Binary:
				if n.Call == nil && n.Op != "===" && n.Op != "!==" {
					whole(n.L.typ(), false)
					whole(n.R.typ(), false)
				}
			case *Unary:
				if n.Call == nil {
					whole(n.X.typ(), false)
				}
			case *Doom:
				whole(n.X.typ(), false)
			case *Call:
				if n.Flow != nil || n.Fn != nil || n.Builtin == "$behold" {
					return
				}
				if n.Builtin == "gradient" { // it goes back over all that the ritual has used
					out.reads = everything
				}
				if m, ok := n.Callee.(*Member); ok && m.X.typ() != "" {
					whole(m.X.typ(), changesList(n.Builtin))
				}
				for _, a := range n.Args {
					whole(a.typ(), changesList(n.Builtin))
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
	g.settle(needed{n.reads &^ cs.sure.reads, n.writes &^ cs.sure.writes})
	cs.sure = cs.sure.with(n)
}

// settle asks the host if one of the bits is set.
func (g *generator) settle(n needed) {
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
	after := cs.after
	runs := g.runs(s) || g.w != nil && mayWait(s)
	parts, loops := partsOf(s)
	if isCard(s) && !g.taping { // it asks by itself if the processor does it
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
	g.statement(s)
	if loops && runs {
		cs.sure = cs.after
	}
	cs.after = after
}

func isCard(s Stmt) bool {
	switch s := s.(type) {
	case *For:
		return s.card != nil
	case *ForOf:
		return s.card != nil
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
	if g.runs(children(s)[len(children(s))-1]) {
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
		g.cards.sure, g.cards.after = needed{}, needed{}
	}
}
