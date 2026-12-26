package compiler

import "strings"

// Curses are reactive effects without a runtime for signals. The compiler works
// out what a condition reads, and calls the curse's check right after every
// write to one of those sources. Nothing is subscribed or polled at run time.
//
// Archetypes and arrays can be shared by any number of variables, so their
// contents are tracked by type: a condition that reads b.x depends on field x
// of every Ball. That may cause a needless check, but never misses a change.

// source is something that a condition can depend on: "var N" for a global,
// "Archetype.field", or an array type.
type source string

func varSource(v *Var) source                        { return source("var " + v.Name) } // globals have unique names
func fieldSource(archetype Type, name string) source { return source(string(archetype) + "." + name) }

// fieldSources does that for an archetype or for any of a spirit.
func fieldSources(p *Program, t Type, name string) []source {
	for _, s := range p.Spirits {
		if Type(s.Name) == t {
			var out []source
			for _, o := range s.Of {
				out = append(out, fieldSource(o.Type, name))
			}
			return out
		}
	}
	return []source{fieldSource(t, name)}
}

func arraySource(t Type) source { return source(t) }

// sources returns what a condition reads, also through the rituals it calls.
func (c *checker) sources(cond Expr) map[source]bool {
	out := map[source]bool{}
	seen := map[*Func]bool{}

	var deep func(t Type) // everything that converting a t to words reads
	deep = func(t Type) {
		t = t.base()
		if s := c.spirits[t]; s != nil {
			for _, o := range s.Of {
				deep(o.Type)
			}
		} else if t.isGrid() {
			out[arraySource(t)] = true
		} else if t.isArray() {
			if !out[arraySource(t)] {
				out[arraySource(t)] = true
				deep(t.elem())
			}
		} else if r := c.archetypes[string(t)]; r != nil {
			for _, f := range r.Fields {
				if s := fieldSource(t, f.Name); !out[s] {
					out[s] = true
					deep(f.Type)
				}
			}
		}
	}
	reject := func(format string, args ...any) { fail(cond.position(), format, args...) }
	changes := func() { reject("the condition of a curse must not change anything, nor call a ritual that does") }

	var visit func(n any)
	enter := func(f *Func) {
		if f.Declared {
			reject("a curse cannot watch '%s': only JavaScript knows when its answer changes", f.Name)
		}
		if !seen[f] {
			seen[f] = true
			for _, s := range f.Body {
				walk(s, visit)
			}
		}
	}
	visit = func(n any) {
		if e, ok := n.(Expr); ok && e.swap() != nil {
			return
		}
		switch n := n.(type) {
		case *Ident:
			if n.Var != nil && n.Var.Global && !n.Var.Const {
				out[varSource(n.Var)] = true
			}
		case *Member:
			if n.Flow != nil {
				return
			}
			if n.Field >= 0 {
				for _, s := range fieldSources(c.prog, n.X.typ(), n.Name) {
					out[s] = true
				}
			} else if n.X.typ().isArray() || n.X.typ().isGrid() {
				out[arraySource(n.X.typ())] = true
			}
		case *Index:
			if n.X.typ().isArray() || n.X.typ().isGrid() {
				out[arraySource(n.X.typ())] = true
			}
		case *ForOf:
			if n.As != nil {
				return
			}
			out[arraySource(n.X.typ())] = true
		case *Assign:
			if !isLocal(n.Target) || n.Op != "" && n.Call == nil && n.T.isTensor() {
				changes()
			}
		case *Update:
			if !isLocal(n.Target) {
				changes()
			}
		case *TemplateLit:
			for _, x := range n.Parts {
				deep(x.typ())
			}
		case *Binary:
			if n.Call != nil {
				return
			}
			if n.Op == "+" && n.T == String {
				deep(n.L.typ())
				deep(n.R.typ())
			}
			if n.L.typ().isTensor() && n.Op != "===" && n.Op != "!==" {
				deep(n.L.typ())
			}
			if n.R.typ().isTensor() && n.Op != "===" && n.Op != "!==" {
				deep(n.R.typ())
			}
		case *Unary:
			if n.Call == nil {
				deep(n.X.typ())
			}
		case *Doom:
			deep(n.X.typ())
		case *Falter:
			deep(n.X.typ())
		case *Pass:
			enter(n.Fn)
		case *Call:
			switch {
			case n.Flow != nil:
			case n.Builtin == "array.push" && isHidden(n.Callee.(*Member).X): // the result of a flow
			case n.Fn != nil:
				enter(n.Fn)
			case n.Builtin == "array.push" || n.Builtin == "array.pop" || n.Builtin == "grid.fill" || n.Builtin == "descend" || n.Builtin == "adam":
				changes()
			case n.Builtin == "Math.random":
				reject("a curse cannot watch Math.random()")
			case !strings.Contains(n.Builtin, ".") || n.Builtin == "console.log" || strings.HasSuffix(n.Builtin, ".imprint") || strings.HasPrefix(n.Builtin, "grid.") || strings.HasPrefix(n.Builtin, "lane."):
				if m, ok := n.Callee.(*Member); ok && m.X.typ() != "" {
					deep(m.X.typ())
				}
				for _, a := range n.Args {
					deep(a.typ())
				}
			}
		}
	}
	walk(cond, visit)
	if len(out) == 0 {
		reject("this curse can never change its mind: the condition must read a top-level mortal, a field or an array")
	}
	return out
}

func isHidden(e Expr) bool {
	id, ok := e.(*Ident)
	return ok && id.Name[0] == ' '
}

func isLocal(target Expr) bool {
	if m, ok := target.(*Member); ok && m.Lanes != nil {
		target = m.X
	}
	id, ok := target.(*Ident)
	return ok && !id.Var.Global
}

// ---- Code generation ----

// States of a curse, kept in one wasm global each.
const (
	curseOff     = iota // not reached yet, or lifted
	curseWaiting        // the condition was "no"
	curseMet            // the condition was "yes", so it has fired already
	curseRunning
)

// curseCheck is the body of the function that runs after a relevant write.
type curseCheck struct{ *Curse }

// curseCalm is the body of "$calm", which the loader calls after an error, so
// that curses which were interrupted do not count as running forever.
type curseCalm struct{ curses []*Curse }

// notify checks the curses that depend on s. It may leave the stack as it is.
func (g *generator) notify(s source) {
	for _, cu := range g.curses {
		if cu.sources[s] {
			if !g.fn.stops {
				g.op("call", g.user[cu.check])
				g.ranCurse()
				continue
			}
			// Curses are not stopped: suspend the deadline.
			g.op("i32.const", 0)
			g.op("i32.const", 0)
			g.op("f64.load", deadline)
			g.noDeadline()
			g.op("call", g.user[cu.check])
			g.op("f64.store", deadline)
			g.ranCurse()
		}
	}
}

func (g *generator) notifyField(m *Member) {
	if len(g.curses) > 0 {
		for _, s := range fieldSources(g.prog, m.X.typ(), m.Name) {
			g.notify(s)
		}
	}
}

func (g *generator) curseIs(cu *Curse, state int) {
	g.op("global.get", cu.state)
	g.op("i32.const", state)
	g.op("i32.eq")
}

func (g *generator) curseBecomes(cu *Curse, state int) {
	g.op("i32.const", state)
	g.op("global.set", cu.state)
}

func (g *generator) curseCheck(cu *Curse) {
	g.curseIs(cu, curseOff)
	g.curseIs(cu, curseRunning)
	g.op("i32.or")
	g.op("if")
	g.op("return")
	g.op("end")

	g.cond(cu.Cond)
	g.op("if")
	g.curseIs(cu, curseWaiting)
	g.op("if")
	g.curseBecomes(cu, curseRunning)
	g.op("call", g.user[cu.Fn])
	g.ranCurse()
	g.curseIs(cu, curseRunning) // otherwise it was lifted
	g.op("if")
	g.cond(cu.Cond) // the curse may have undone its own cause
	g.op("i32.const", curseWaiting)
	g.op("i32.add") // curseWaiting or curseMet
	g.op("global.set", cu.state)
	g.op("end")
	g.op("end")
	g.op("else")
	g.curseBecomes(cu, curseWaiting)
	g.op("end")
}
