//go:build llvm22

package native

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
)

// The value types of wasm.
const (
	i32  = 0x7f
	i64  = 0x7e
	f32  = 0x7d
	f64  = 0x7c
	v128 = 0x7b
	none = 0x40 // the type of a block without a result
)

type signature struct{ params, results []byte }

type function struct {
	module, name string // module is empty if the function is in this program
	sig          signature
	locals       []byte // without the parameters
	body         []byte
}

// program is a wasm module, as far as our compiler makes use of them.
type program struct {
	funcs   []function // imports first
	globals []global
	exports map[string]int  // functions
	shown   map[string]int  // global variables that are exported
	data    []byte          // at address 0
	pages   uint32          // how much memory there is at first
	used    map[string]bool // what it really needs from "env", once LLVM has gone over it

	about struct { // what the compiler tells the host; see metadata in host/memory.go
		Main       bool // whether the top level waits
		Archetypes map[string][][2]string
		Glyphs     map[string][]string
		Kinds      []string // archetypes of spirits, by tag
		Spirits    []string
		Texts      []string // types, for what becomes words or JSON
		Globals    []slot
		Imports    map[string]struct {
			Params          []string
			Result, Falters string
			Waits           bool
		}
		Cards *struct { // see cards.go
			At    uint32
			Kinds []string
		}
		Chants []chantInfo
		Works  []workInfo
		Frames map[int]struct { // what rituals that wait keep
			Vars            int
			Refs            []slot
			Result, Falters string
		}
	}
}

// slot is a variable and its type, stored as [index, type].
type slot struct {
	Index int
	Type  string
}

func (s *slot) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &[]any{&s.Index, &s.Type})
}

type global struct {
	kind byte
	init uint32 // only the heap top starts with something other than zero
}

// reader goes through bytes. A mistake in them panics with errBad.
type reader struct{ b []byte }

var errBad = errors.New("this is not a wasm file of this compiler")

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		panic(errBad)
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) byte() byte { return r.take(1)[0] }

func (r *reader) u32() uint32 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 || v > 1<<32-1 {
		panic(errBad)
	}
	r.b = r.b[n:]
	return uint32(v)
}

func (r *reader) signed() int64 {
	var v int64
	for shift := 0; shift < 70; shift += 7 {
		c := r.byte()
		v |= int64(c&0x7f) << shift
		if c&0x80 == 0 {
			if c&0x40 != 0 && shift < 57 {
				v |= -1 << (shift + 7)
			}
			return v
		}
	}
	panic(errBad)
}

func (r *reader) bytes() []byte { return r.take(int(r.u32())) }

func read(wasm []byte) (p *program, err error) {
	defer func() {
		if e := recover(); e != nil {
			if e != errBad {
				panic(e)
			}
			err = errBad
		}
	}()
	r := &reader{wasm}
	if string(r.take(8)) != "\x00asm\x01\x00\x00\x00" {
		panic(errBad)
	}
	p = &program{exports: map[string]int{}, shown: map[string]int{}}
	var types []signature
	var own []uint32 // the type of each function
	imported := 0
	for len(r.b) > 0 {
		id := r.byte()
		s := &reader{r.bytes()}
		if id == 0 {
			switch string(s.bytes()) {
			case "name":
				p.readNames(s)
			case "ritual":
				if json.Unmarshal(s.b, &p.about) != nil {
					panic(errBad)
				}
			}
			continue
		}
		n := int(s.u32())
		for i := range n {
			switch id {
			case 1:
				if s.byte() != 0x60 {
					panic(errBad)
				}
				types = append(types, signature{s.bytes(), s.bytes()})
			case 2:
				module, name := string(s.bytes()), string(s.bytes())
				if s.byte() != 0 {
					panic(errBad)
				}
				p.funcs = append(p.funcs, function{module: module, name: name, sig: at(types, s.u32())})
				imported++
			case 3:
				own = append(own, s.u32())
			case 5:
				if s.byte() != 0 {
					panic(errBad)
				}
				p.pages = s.u32()
			case 6:
				g := global{kind: s.byte()}
				s.byte() // whether it can change
				switch code := s.byte(); code {
				case 0x41:
					g.init = uint32(s.signed())
				case 0x44:
					s.take(8)
				case 0xfd:
					s.take(17)
				default:
					panic(errBad)
				}
				s.byte() // end
				p.globals = append(p.globals, g)
			case 7:
				name, kind, index := string(s.bytes()), s.byte(), s.u32()
				switch kind {
				case 0:
					p.exports[name] = int(index)
				case 3:
					p.shown[name] = int(index)
				}
			case 10:
				b := &reader{s.bytes()}
				f := function{sig: at(types, at(own, uint32(i))), name: fmt.Sprint("f", i)}
				for range b.u32() {
					count, kind := b.u32(), b.byte()
					for range count {
						f.locals = append(f.locals, kind)
					}
				}
				f.body = b.b
				p.funcs = append(p.funcs, f)
			case 11:
				if s.byte() != 0 || s.byte() != 0x41 || s.signed() != 0 {
					panic(errBad)
				}
				s.byte() // end
				p.data = s.bytes()
			default:
				panic(errBad)
			}
		}
	}
	if len(p.funcs) != imported+len(own) {
		panic(errBad)
	}
	return p, nil
}

func (p *program) readNames(s *reader) {
	for len(s.b) > 0 {
		id := s.byte()
		part := &reader{s.bytes()}
		if id != 1 {
			continue
		}
		for range part.u32() {
			i, name := part.u32(), string(part.bytes())
			if int(i) >= len(p.funcs) {
				panic(errBad)
			}
			if f := &p.funcs[i]; f.module == "" {
				f.name = name
			}
		}
	}
}

func at[T any](list []T, i uint32) T {
	if int(i) >= len(list) {
		panic(errBad)
	}
	return list[i]
}
