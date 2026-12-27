package host

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"

	"github.com/tetratelabs/wazero/api"
)

// metadata is what the compiler stores in the "ritual" section of a program.
type metadata struct {
	Killable   bool                   `json:"killable"`
	Main       bool                   `json:"main"`
	Exports    map[string]signature   `json:"exports"`
	Imports    map[string]signature   `json:"imports"`
	Glyphs     map[string][]string    `json:"glyphs"`
	Archetypes map[string][][2]string `json:"archetypes"` // name and type of each field
	Kinds      []string               `json:"kinds"`      // archetypes of spirits, by tag; see compiler/spirits.go
	Spirits    []string               `json:"spirits"`
	Texts      []string               `json:"texts"`
	Globals    []slot                 `json:"globals"`
	Cards      *struct {
		At    uint32
		Kinds []string
	}
	Works  []workInfo `json:"works"` // see works.go
	Chants []chantInfo
	Frames map[int32]struct {
		Vars            uint32
		Refs            []slot
		Result, Falters string
	} `json:"frames"`
}

type signature struct {
	Params  []string `json:"params"`
	Result  string   `json:"result"`
	Falters string   `json:"falters"`
	Waits   bool     `json:"waits"`
}

// Addresses and layouts; see compiler/waiting.go.
const (
	faultFlag  = 16
	faultWhy   = 24
	current    = 44
	regionHead = 48 // innermost loop that frees memory, and the length of its log; see compiler/regions.go

	frameID     = 0
	frameParent = 8
	frameStatus = 12
	frameResult = 16
	frameWhy    = 24
	frameVars   = 32
	frameBusy   = 24 // while it is pending

	statusPending  = 0
	statusDone     = 1
	statusFaltered = 2
)

func (p *Program) memory() []byte {
	mem := p.mod.Memory()
	all, _ := mem.Read(0, mem.Size()) // a view, until the memory grows
	return all
}

func (p *Program) u32(addr uint32) uint32 {
	v, _ := p.mod.Memory().ReadUint32Le(addr)
	return v
}

func (p *Program) setU32(addr, v uint32) { p.mod.Memory().WriteUint32Le(addr, v) }

// read returns a value of type t as wasm would pass it.
func (p *Program) read(addr uint32, t string) uint64 {
	if isNumber(t) {
		v, _ := p.mod.Memory().ReadUint64Le(addr)
		return v
	}
	if isVec(t) {
		return uint64(addr)
	}
	return uint64(p.u32(addr))
}

func (p *Program) write(addr uint32, bits uint64, t string) {
	if isNumber(t) {
		p.mod.Memory().WriteUint64Le(addr, bits)
	} else if isVec(t) {
		for i := uint32(0); i < sizeOf(t); i += 4 {
			p.setU32(addr+i, p.u32(uint32(bits)+i))
		}
	} else if t != "void" {
		p.setU32(addr, uint32(bits))
	}
}

// ---- Freeing memory ----
//
// This works like "Memory" in loader.js: while nothing runs, what the program
// can still reach is copied to the start of the heap, and the rest is free.

type heap struct {
	start, limit uint32
	min          int
	top          api.MutableGlobal
	globals      []root32
	leaves       map[*leaf]bool // that Go has yet to complete
	layouts      map[string]*layout
	kinds        []*layout // of the archetypes of spirits, by tag
	frame        *layout
}

type leaf struct{ ptr uint32 }

type root32 struct {
	global api.MutableGlobal
	layout *layout
}

type layoutKind int

const (
	kindString layoutKind = iota
	kindArray
	kindArchetype
	kindFrame
	kindSpirit
)

// layout describes what a pointer refers to.
type layout struct {
	kind layoutKind
	elem *layout // of an array, or nil if the elements are not pointers
	size uint32  // of an archetype, or the header of an array
	each uint32  // size of an element
	refs []ref

	before uint32 // bytes in front of an archetype, for its tag
}

type ref struct {
	offset uint32
	layout *layout
}

func (h *heap) init(p *Program, min int) {
	global := func(i string) api.MutableGlobal { return p.mod.ExportedGlobal("$." + i).(api.MutableGlobal) }
	h.top = global("0")
	h.start = uint32(h.top.Get())
	if min == 0 {
		min = 1 << 20
	}
	h.min = max(min, 0)
	h.limit = h.start + uint32(h.min)
	h.leaves = map[*leaf]bool{}
	h.layouts = map[string]*layout{}
	h.frame = &layout{kind: kindFrame}
	h.layouts["$frame"] = h.frame
	for _, s := range p.types.Spirits {
		h.layouts[s] = &layout{kind: kindSpirit}
	}
	h.kinds = []*layout{nil}
	for _, k := range p.types.Kinds {
		h.kinds = append(h.kinds, h.layout(p, k))
	}
	for _, g := range p.types.Globals {
		h.globals = append(h.globals, root32{global(formatNumber(float64(g.Index))), h.layout(p, g.Type)})
	}
}

func (h *heap) hold(ptr uint32) *leaf {
	l := &leaf{ptr}
	h.leaves[l] = true
	return l
}

// release returns false if the ritual that waited is gone.
func (h *heap) release(l *leaf) bool {
	ok := h.leaves[l]
	delete(h.leaves, l)
	return ok
}

// layout returns nil for types that are not pointers.
func (h *heap) layout(p *Program, t string) *layout {
	t = strings.TrimSuffix(t, "?")
	if l, ok := h.layouts[t]; ok {
		return l
	}
	var l *layout
	fields, isArchetype := p.types.Archetypes[t]
	switch {
	case isVec(t): // not a pointer
	case isArray(t):
		l = &layout{kind: kindArray, size: 12, each: uint32(elemSize(t))}
		if isGrid(t) {
			l.size = uint32(12+4*rank(t)+7) &^ 7
		}
	case isArchetype:
		l = &layout{kind: kindArchetype}
		for _, f := range fields {
			l.size += sizeOf(f[1])
		}
		l.size = max(l.size, 8)
		if slices.Contains(p.types.Kinds, t) {
			l.before = 8
		}
	case t == "string":
		l = &layout{kind: kindString}
	}
	h.layouts[t] = l // before looking at the parts, which may refer to it
	if isArray(t) && !isPacked(t) && !isVec(t) {
		l.elem = h.layout(p, elem(t))
	}
	at := uint32(0)
	for _, f := range fields {
		if part := h.layout(p, f[1]); part != nil {
			l.refs = append(l.refs, ref{at, part})
		}
		at += sizeOf(f[1])
	}
	return l
}

// pin keeps all that is there now when loops free memory, because others may
// refer to it.
func (p *Program) pin() {
	for r := p.u32(regionHead); r != 0; r = p.u32(r) {
		p.setU32(r+4, uint32(p.heap.top.Get()))
	}
}

func (p *Program) collect() {
	h := &p.heap
	if p.depth > 0 || p.unusable != nil {
		return
	}
	top := uint32(h.top.Get())
	if h.min > 0 && top < h.limit {
		return
	}
	if p.moved(h.start, 0) != nil { // lists are about to move
		return
	}
	p.setU32(regionHead, 0) // no loop is running
	p.setU32(regionHead+4, 0)
	mem := p.memory()
	old := mem[:top]
	start := h.start
	out := make([]byte, 0, max((top-start)/4, 4096)) // addresses in it are off by start
	moved := make([]bool, (top-start)/8)             // then the first word is the new address

	get := binary.LittleEndian.Uint32
	put := binary.LittleEndian.PutUint32
	type item struct {
		at     uint32
		layout *layout
	}
	var todo []item // objects in out whose pointers are still old

	// copy appends count bytes and makes room for more, which is zero.
	copy := func(from, count, room uint32) uint32 {
		to := uint32(len(out))
		out = append(out, old[from:from+count]...)
		for end := to + (room+7)&^7; uint32(len(out)) < end; {
			out = append(out, zeros[:min(end-uint32(len(out)), uint32(len(zeros)))]...)
		}
		return to
	}
	move := func(ptr uint32, l *layout) uint32 {
		if ptr < start { // null or a literal
			return ptr
		}
		if moved[(ptr-start)/8] {
			return get(old[ptr:])
		}
		if l.kind == kindSpirit {
			l = h.kinds[get(old[ptr-8:])]
		}
		var to uint32
		switch l.kind {
		case kindString:
			size := 4 + get(old[ptr:])*2
			to = copy(ptr, size, size)
		case kindArray:
			length := get(old[ptr:])
			room := min(get(old[ptr+4:]), max(length*2, 4))
			to = copy(ptr, l.size, l.size)
			data := copy(get(old[ptr+8:]), length*l.each, room*l.each)
			put(out[to+4:], room)
			put(out[to+8:], start+data)
			if p.cards.moves != nil {
				p.cards.moves[get(old[ptr+8:])] = start + data
			}
		case kindArchetype:
			to = copy(ptr-l.before, l.size+l.before, l.size+l.before) + l.before
		case kindFrame:
			size := uint32(frameVars) // nobody needs the variables of a ritual that has ended
			if get(old[ptr+frameStatus:]) == statusPending {
				size += p.types.Frames[int32(get(old[ptr:]))].Vars * 8
			}
			to = copy(ptr, size, size)
		}
		if l.elem != nil || l.refs != nil || l.kind == kindFrame {
			todo = append(todo, item{to, l})
		}
		moved[(ptr-start)/8] = true
		put(old[ptr:], start+to)
		return start + to
	}
	fix := func(at uint32, l *layout) {
		if l != nil {
			ptr := move(get(out[at:]), l) // may reallocate out
			put(out[at:], ptr)
		}
	}

	for _, g := range h.globals {
		g.global.Set(uint64(move(uint32(g.global.Get()), g.layout)))
	}
	roots := map[uint32]*root{}
	for frame, r := range p.roots {
		r.frame = move(frame, h.frame)
		roots[r.frame] = r
	}
	p.roots = roots
	for len(todo) > 0 {
		at, l := todo[len(todo)-1].at, todo[len(todo)-1].layout
		todo = todo[:len(todo)-1]
		switch l.kind {
		case kindArray:
			data := get(out[at+8:]) - start
			for i := range get(out[at:]) {
				fix(data+i*8, l.elem)
			}
		case kindArchetype:
			for _, r := range l.refs {
				fix(at+r.offset, r.layout)
			}
		case kindFrame:
			f := p.types.Frames[int32(get(out[at:]))]
			fix(at+frameParent, h.frame)
			switch get(out[at+frameStatus:]) {
			case statusPending:
				for _, r := range f.Refs {
					fix(at+frameVars+uint32(r.Index)*8, h.layout(p, r.Type))
				}
			case statusDone:
				fix(at+frameResult, h.layout(p, f.Result))
			case statusFaltered:
				fix(at+frameWhy, h.layout(p, f.Falters))
			}
		}
	}
	for l := range h.leaves {
		if moved[(l.ptr-start)/8] {
			l.ptr = get(old[l.ptr:])
		} else {
			delete(h.leaves, l) // its ritual is gone
		}
	}

	defer p.moveLists(start) // it writes into the memory
	live := uint32(len(out))
	n := uint32(copyBytes(old[start:], out))
	clear(old[start+n:])
	h.top.Set(uint64(start + live))
	h.limit = uint32(min(uint64(start)+uint64(live)+max(uint64(h.min), uint64(live)), math.MaxUint32))
}

var zeros [4096]byte

func copyBytes(dst, src []byte) int { return copy(dst, src) }
