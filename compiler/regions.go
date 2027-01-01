package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// Memory in loops.
//
// The loader and package host free memory only while nothing runs, which is too
// late for a loop that makes matrices all the time. So in a program with vectors
// or matrices, loops free memory themselves.
//
// A loop remembers the top of the heap when it starts: its floor. Whatever is
// allocated after that can only be found through what the loop can reach: the
// variables around it, global variables, and older objects that were changed.
// The rituals that called this one, and the values they are working on, are all
// older. At the start of a step nothing else is in use, so then:
//
//   - Words, arrays of numbers and grids move down to the floor if a variable outside of
//     the loop refers to them, or an older object that is in the log. They contain
//     no pointers, so that is easy.
//   - For everything else, storing something new outside of the loop raises the
//     floor to the top of the heap, so it stays where it is, as does all that is
//     older.
//   - The rest is garbage.
//
// Loops can be nested, also through calls. Each has a record, [previous record]
// [floor] [limit], and regionHead refers to the innermost one. It may refer to a
// loop that was left early, until the loop around it takes its next step; that only
// keeps too much. The loader and package host clear it when nothing runs, because
// then objects move. When they have run other rituals in the middle of a loop, they
// raise all floors.

const (
	regionHead  = 48
	regionLog   = 52 // number of entries in the log: [address of a pointer] [layout]
	logSize     = 64
	regionSlack = 1 << 16 // bytes that a loop allocates before it frees any
)

// For tests: give loops regions in all programs and free memory at every step, or never.
var regionsAlways, regionsNever = false, false

type region struct {
	record int // wasm local
	outer  int // variables with a smaller index are outside of the loop
}

// movable tells which objects can move while a ritual runs.
func (t Type) movable() bool {
	return t == String || t == Mat4 || t.isNumbers() || t.isArray() && t.elem().isVec()
}

func (t Type) isNumbers() bool {
	return t.isGrid() || t.isArray() && t.elem().num() == Number
}

// moveLayout describes a movable type for "rescue": size of the header and shift,
// or 0 for words.
func (t Type) moveLayout() int {
	if t == String {
		return 0
	}
	header := (12 + 4*t.rank() + 7) &^ 7
	if !t.isGrid() && t != Mat4 {
		header = 16 // which says that there are only 12 bytes to copy
	}
	return header<<4 | t.elem().shift()
}

func (g *generator) reserve(size int) int {
	for len(g.mod.data)%8 != 0 {
		g.mod.data = append(g.mod.data, 0)
	}
	addr := len(g.mod.data)
	g.mod.data = append(g.mod.data, make([]byte, size)...)
	return addr
}

// allocates reports whether running the given parts may use memory.
func allocates(parts ...any) bool {
	found := false
	for _, n := range parts {
		walk(n, func(n any) {
			switch n := n.(type) {
			case *Call:
				found = found || n.Flow == nil && (n.Fn != nil || !strings.HasPrefix(n.Builtin, "Math.") && !strings.HasPrefix(n.Builtin, "lane."))
			case *Pass, *ArrayLit, *ArchetypeLit, *TemplateLit, *Coven:
				found = true
			case *Index:
				found = found || n.Make != "" || n.X.typ() == String
			case *Assign:
				found = found || g_isPointer(n.T) || n.Target.typ() == String
			case *Binary:
				found = found || g_isPointer(n.T)
			case *Unary:
				found = found || g_isPointer(n.T)
			}
		})
	}
	return found
}

func g_isPointer(t Type) bool { return t == String || t.isArray() || t.isGrid() || t == Mat4 }

// openRegion starts a loop; the result is nil if it does not need a region.
func (g *generator) openRegion(outer int, parts ...any) *region {
	if !g.regions || g.taping || !regionsAlways && !allocates(parts...) {
		return nil
	}
	r := &region{g.temp(Boolean), outer}
	g.callKernel("region")
	g.op("local.set", r.record)
	g.regs = append(g.regs, r)
	return r
}

// movedOnCard tells the host about a sweep, if it has anything on the graphics card: first
// the floor and 0, then where lists were and are, and then 0 and 1.
func (g *generator) movedOnCard(to string, x int) {
	from := g.temp(Boolean)
	g.op("local.set", from)
	g.op("i32.const", 0)
	g.op("i32.load", g.cards.at+4)
	g.op("if")
	g.op("local.get", from)
	g.op(to, x)
	g.call("moved")
	g.op("end")
	g.release(Boolean, from)
}

func (g *generator) closeRegion(r *region) {
	if r == nil {
		return
	}
	g.regs = g.regs[:len(g.regs)-1]
	g.op("i32.const", 0)
	g.op("local.get", r.record)
	g.op("i32.load")
	g.op("i32.store", regionHead)
	g.release(Boolean, r.record)
}

// sweep frees memory at the start of a step.
func (g *generator) sweep(r *region) {
	if r == nil {
		return
	}
	// Rituals that this step has called may have left their loops early. Without
	// this, there would be more and more of those, and "escape" looks at all.
	g.op("i32.const", 0)
	g.op("local.get", r.record)
	g.op("i32.store", regionHead)
	if !regionsAlways {
		g.op("global.get", 0)
		g.op("local.get", r.record)
		g.op("i32.load", 8)
		g.op("i32.gt_u")
		g.op("if")
	}
	if g.cards != nil { // lists move, and others may get their places
		g.op("local.get", r.record)
		g.op("i32.load", 4)
		g.movedOnCard("i32.const", 0)
	}
	var vars []int
	for i, t := range g.fn.locals[:r.outer] {
		if t.movable() {
			vars = append(vars, i)
		}
	}
	// What was declared in the loop is over, and may refer to garbage soon.
	copies := map[int]bool{}
	for _, c := range g.fn.captures {
		copies[c.to.Index] = true
	}
	for i := r.outer; i < g.declared; i++ {
		if g.isPointer(g.fn.locals[i]) && !copies[i] {
			g.op("i32.const", 0)
			g.op("local.set", i+g.shift)
		}
	}
	spill := g.reserve(4 * len(vars))
	g.op("local.get", r.record)
	g.callKernel("sweep")
	for i, v := range vars {
		g.op("i32.const", spill+4*i)
		g.op("local.get", v+g.shift)
		g.op("i32.store")
		g.op("i32.const", spill+4*i)
		g.op("i32.const", g.fn.locals[v].moveLayout())
		g.callKernel("rescue")
	}
	g.callKernel("rescue_rest")
	if g.cards != nil {
		g.op("i32.const", 0)
		g.movedOnCard("i32.const", 1)
	}
	for i, v := range vars {
		g.op("i32.const", spill+4*i)
		g.op("i32.load")
		g.op("local.set", v+g.shift)
	}
	if !regionsAlways {
		g.op("end")
	}
}

// escapes says that the program stored a pointer of type t in the object field or
// element whose address "slot" pushes.
func (g *generator) escapes(t Type, slot func()) {
	if !g.regions || !g.isPointer(t) {
		return
	}
	slot()
	if t.movable() {
		g.op("i32.const", t.moveLayout())
		g.callKernel("remember")
	} else {
		g.callKernel("escape_from")
	}
}

// filled does that for a part of a new object. That is not as new as it seems if
// making the part has called a ritual that raised the floor.
func (g *generator) filled(part Expr, slot func()) {
	if _, ok := part.(*StrLit); !ok {
		g.escapes(part.typ(), slot)
	}
}

// putVar sets a variable, which may be outside of the current loops.
func (g *generator) putVar(v *Var) {
	g.setVar(v)
	if !g.regions || !g.isPointer(v.Type) || v.Type.movable() { // sweep looks at those
		return
	}
	if v.Global {
		g.op("i32.const", 0)
		g.getVar(v)
		g.callKernel("escape")
		return
	}
	n := 0 // how many loops it is outside of
	for n < len(g.regs) && v.Index < g.regs[len(g.regs)-1-n].outer {
		n++
	}
	if n == 0 {
		return
	}
	regs := g.regs[len(g.regs)-n:]
	// Forget loops that were left early, so that floors never go down on the
	// way from the outermost loop to the innermost one.
	g.op("i32.const", 0)
	g.op("local.get", regs[n-1].record)
	g.op("i32.store", regionHead)
	g.getVar(v)
	g.op("local.get", regs[0].record)
	g.op("i32.load", 4)
	g.op("i32.ge_u")
	g.op("if")
	for _, r := range regs {
		g.op("local.get", r.record)
		g.op("global.get", 0)
		g.op("i32.store", 4)
	}
	g.op("end")
}

func regionKernels(g *generator, part []string) (kernel, bool) {
	head, log := "#"+strconv.Itoa(regionHead), "#"+strconv.Itoa(regionLog)
	cell := func(at *int, size int) string {
		if *at == 0 {
			*at = g.reserve(size)
		}
		return "#" + strconv.Itoa(*at)
	}
	moved := ""
	if g.cards != nil {
		moved = fmt.Sprintf(" #0 i32.load %d if p .data d base - floor + $moved end", g.cards.at+4)
	}
	switch part[0] {
	case "region": // -> record of a new loop
		return kernel{"", "i", "r:i", `#16 $alloc =r r ` + head + ` i32.load i32.store r top i32.store 4
			r top #` + strconv.Itoa(regionSlack) + ` + i32.store 8 ` + head + ` r i32.store r`}, true
	case "escape_from": // (address of a pointer)
		return kernel{"at:i", "", "", "at at i32.load $escape"}, true
	case "escape": // (address, pointer stored there)
		// If it is new for a loop for which the address is old, everything so far
		// stays: for the outermost such loop, and those in it.
		return kernel{"at:i p:i", "", "r:i last:i", head + ` i32.load =r
			block loop r ! br_if 1 r i32.load 4 at > ! br_if 1 r =last r i32.load =r br 0 end end
			last ! if return end
			p last i32.load 4 < if return end
			` + head + ` i32.load =r
			loop r top i32.store 4 r last == if return end r i32.load =r br 0 end`}, true
	case "remember": // (address, layout)
		entries := cell(&g.logAt, logSize*8)
		return kernel{"at:i l:i", "", "r:i i:i n:i", head + ` i32.load =r r ! if return end at r i32.load 4 >= if return end
			` + log + ` i32.load =n ` +
			count("i", "n", entries+` i #3 << + i32.load at == if return end`) +
			` n #` + strconv.Itoa(logSize) + ` == if #0 #-1 $escape ` + log + ` #0 i32.store return end
			` + entries + ` n #3 << + at i32.store ` + entries + ` n #3 << + l i32.store 4 ` + log + ` n #1 + i32.store`}, true
	case "sweep": // (record): what is rescued goes to the top of the heap first
		return kernel{"r:i", "", "", head + ` r i32.store ` + cell(&g.sweepAt, 8) + ` top i32.store`}, true
	case "rescue": // (address of a pointer, layout)
		return kernel{"at:i l:i", "", "p:i floor:i base:i q:i d:i size:i", `at i32.load =p ` + head + ` i32.load i32.load 4 =floor
			p floor < if return end
			l ! if
				p .len #-1 == if at p i32.load 4 i32.store return end
				p .len #1 << #4 + =size
				size $alloc =q q p size memory.copy
				q ` + cell(&g.sweepAt, 8) + ` i32.load - floor + =q
				p #-1 i32.store p q i32.store 4 at q i32.store return
			end
			p .cap #-1 == if at p .data i32.store return end
			` + cell(&g.sweepAt, 8) + ` i32.load =base
			l #4 >> $alloc =q q p l #4 >> #16 == if:i32 #12 else l #4 >> end memory.copy
			p .cap l #15 & << =size size $alloc =d d p .data size memory.copy
			q d base - floor + i32.store 8` + moved + `
			q base - floor + =q
			p #-1 i32.store 4 p q i32.store 8 at q i32.store`}, true
	case "rescue_rest": // global variables and the log, and then the end of the sweep
		entries, body := cell(&g.logAt, logSize*8), ""
		spill := "#" + strconv.Itoa(g.reserve(8))
		for _, v := range g.globals {
			if v.Type.movable() {
				index := strconv.Itoa(v.Index + 1)
				body += " " + spill + " global.get " + index + " i32.store " + spill + " #" + strconv.Itoa(v.Type.moveLayout()) + " $rescue " + spill + " i32.load global.set " + index
			}
		}
		return kernel{"", "", "r:i floor:i base:i i:i n:i at:i size:i", head + ` i32.load =r r i32.load 4 =floor ` + cell(&g.sweepAt, 8) + ` i32.load =base ` + body + `
			` + log + ` i32.load =n
			block loop i n >= br_if 1
				` + entries + ` i #3 << + =at
				at i32.load floor >= if
					n #1 - =n at ` + entries + ` n #3 << + #8 memory.copy
				else
					at i32.load at i32.load 4 $rescue i #1 + =i
				end
				br 0
			end end
			` + log + ` n i32.store
			top base - =size floor base size memory.copy
			floor size + #0 top floor size + - memory.fill floor size + =top
			r top size #` + strconv.Itoa(regionSlack) + ` > if:i32 size else #` + strconv.Itoa(regionSlack) + ` end + i32.store 8`}, true
	}
	return kernel{}, false
}
