//go:build llvm22

package native

import (
	"slices"
	"strings"

	"ritual/native/kit"
)

// The runtime frees memory, shows values and reads JSON, so it has to know what the
// types of a program look like in memory. tables writes that down, as data for LLVM;
// runtime/types.h says what it is for the runtime. host/memory.go and host/grids.go
// have the same rules.
type tables struct {
	p      *program
	ids    map[string]int
	types  []row // by id
	fields []row
	names  []row // of glyphs
}

// Kinds of types, as in runtime/types.h.
const (
	isNothing uint8 = iota
	isNumber
	isFloat
	isHalf
	isInt
	isByte
	isTiny
	isThuth
	isGlyph
	isSmallVec
	isWords // from here on, a value is an address
	isPacked
	isList
	isArchetype
	isSpirit
	isFrame
)

const mat4 = "float4x4"

var smallKinds = map[string]uint8{"number": isNumber, "float": isFloat, "half": isHalf, "int": isInt, "byte": isByte, "tiny": isTiny}

func isVec(t string) bool { return t == "float2" || t == "float3" || t == "float4" }

// sizeOf is what a value takes in an archetype or list.
func sizeOf(t string) int {
	if t == "float3" || t == "float4" {
		return 16
	}
	return 8
}

// spelled gives a type the way programs do.
func spelled(t string) string {
	return strings.NewReplacer("string", "words", "boolean", "thuth").Replace(t)
}

// id returns the place of a type in the table, and puts it there if need be.
func (t *tables) id(name string) int {
	if id, ok := t.ids[name]; ok {
		return id
	}
	id := len(t.types)
	t.ids[name] = id
	t.types = append(t.types, nil) // before its parts, which may refer to it
	plain, maybe := strings.CutSuffix(name, "?")
	about := t.p.about
	var s struct {
		kind, base             uint8
		rank, elem, each, head int
		first, count, size     int
		before, look           int
	}
	fields, hasFields := about.Archetypes[plain]
	glyphs, hasGlyphs := about.Glyphs[plain]
	small, list := uint8(0), strings.HasSuffix(plain, "]")
	if at := strings.IndexByte(plain, '['); list && strings.Count(plain, "[") == 1 && plain[:at] != "number" {
		small = smallKinds[plain[:at]]
	}
	switch {
	case smallKinds[plain] != 0:
		s.kind = smallKinds[plain]
	case plain == "boolean":
		s.kind = isThuth
	case plain == "string":
		s.kind = isWords
	case plain == "$frame":
		s.kind = isFrame
	case hasGlyphs:
		s.kind, s.first, s.count = isGlyph, len(t.names), len(glyphs)
		for _, g := range glyphs {
			t.names = append(t.names, row{g})
		}
	case isVec(plain):
		s.kind, s.base, s.rank = isSmallVec, isFloat, int(plain[5]-'0')
	case small != 0 || plain == mat4:
		s.kind, s.base, s.rank = isPacked, small, 1+strings.Count(plain, ",")
		if plain == mat4 {
			s.base, s.rank = isFloat, 2
		}
		s.each = map[uint8]int{isFloat: 4, isInt: 4, isHalf: 2, isByte: 1, isTiny: 1}[s.base]
		s.head = 12
		if s.rank > 1 {
			s.head = (12 + 4*s.rank + 7) &^ 7
		}
	case list:
		elem := strings.TrimSuffix(plain, "[]")
		s.kind, s.elem, s.each, s.head = isList, t.id(elem), sizeOf(elem), 12
	case slices.Contains(about.Spirits, plain):
		s.kind = isSpirit
	case hasFields:
		s.kind = isArchetype
		var rows []row
		for _, f := range fields {
			rows = append(rows, row{f[0], t.id(f[1]), s.size})
			s.size += sizeOf(f[1])
		}
		s.size = max(s.size, 8)
		s.first, s.count = len(t.fields), len(fields) // the parts have added theirs by now
		t.fields = append(t.fields, rows...)
		if slices.Contains(about.Kinds, plain) {
			s.before = 8
		}
		if plain == "artifact" {
			s.look = 2
		} else if strings.HasPrefix(plain, "tome<") {
			s.look = 1
		}
	}
	t.types[id] = row{s.kind, s.base, uint8(s.rank), uint8(toInt(maybe)), uint8(s.look), uint8(s.before),
		s.head, s.each, s.elem, s.first, s.count, s.size, plain, spelled(name)}
	return id
}

func toInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// isPointer reports whether values of a type are addresses of something to keep.
func (t *tables) isPointer(name string) bool {
	return t.types[t.id(name)][0].(uint8) >= isWords
}

// roots returns the global variables that hold addresses.
func (t *tables) roots() (out []slot) {
	for _, g := range t.p.about.Globals {
		if t.isPointer(g.Type) {
			out = append(out, g)
		}
	}
	return out
}

// tables writes everything that the runtime has to know about a program, and returns what
// part of the runtime that needs, and ritual.h with the code for rituals in C.
func (p *program) tables(d *data, opts Options) (uses kit.Uses, header, inC string) {
	t := &tables{p: p, ids: map[string]int{}}
	t.id("") // nothing is 0
	frame := t.id("$frame")
	var kinds, texts, roots, frames, refs []row
	for _, k := range p.about.Kinds {
		kinds = append(kinds, row{t.id(k)})
	}
	for _, x := range p.about.Texts {
		texts = append(texts, row{t.id(x)})
	}
	for _, g := range t.roots() {
		roots = append(roots, row{t.id(g.Type)})
	}
	last := 0
	for id := range p.about.Frames {
		last = max(last, id)
	}
	for id := range last + 1 {
		f := p.about.Frames[id]
		first := len(refs)
		for _, r := range f.Refs {
			if t.isPointer(r.Type) {
				refs = append(refs, row{r.Index, t.id(r.Type)})
			}
		}
		frames = append(frames, row{f.Vars, first, len(refs) - first, t.id(f.Result), t.id(f.Falters)})
	}
	uses = kit.Uses{Files: t.files(d), Pictures: p.imports("behold"), Cores: p.multiplies() >= 0, Card: p.needsCard(opts)}
	byteList := t.id("byte[]")
	header, inC, _ = t.inC()

	least, at := 1<<20, 0
	if opts.eager {
		least = 0
	}
	if uses.Card {
		at = t.cards(d)
	}
	d.array("types", t.types)
	d.array("fields", t.fields)
	d.array("names", t.names)
	d.array("kinds", kinds)
	d.array("texts", texts)
	d.array("root_types", roots)
	d.array("refs", refs)
	d.array("frames", frames)
	d.array("facts", []row{{frame, len(roots), last, byteList, len(kinds), least, toInt(opts.GPU == "on"), at, len(p.about.Chants), len(p.about.Works), toInt(opts.count)}})
	return uses, header, inC
}

// imports reports whether a program needs something from "env".
func (p *program) imports(name string) bool {
	if p.used != nil {
		return p.used[name]
	}
	return slices.ContainsFunc(p.funcs, func(f function) bool { return f.module == "env" && f.name == name })
}

// multiplies returns the function that multiplies some rows of a big matrix, which several
// cores can do at once, or -1.
func (p *program) multiplies() int {
	if !p.imports("cores") {
		return -1
	}
	return slices.IndexFunc(p.funcs, func(f function) bool { return f.module == "" && strings.TrimPrefix(f.name, "$") == "mm" })
}

// ---- Files ----

var fileRituals = []string{"read", "write", "erase", "list"} // in the order of runtime/files.c

// fits reports whether the runtime has this ritual with these types.
func (p *program) fits(name string) bool {
	s, ok := p.about.Imports[name]
	if !ok || !slices.Contains(fileRituals, name) || len(s.Params) == 0 || s.Params[0] != "string" {
		return false
	}
	isContent := func(t string) bool { return t == "string" || t == "byte[]" || t == "artifact" || t == "vision" }
	switch name {
	case "read":
		return len(s.Params) == 1 && isContent(s.Result)
	case "write":
		return len(s.Params) == 2 && isContent(s.Params[1]) && s.Result == "void"
	case "erase":
		return len(s.Params) == 1 && s.Result == "void"
	}
	return len(s.Params) == 1 && s.Result == "string[]"
}

// files connects what the program summons to runtime/files.c, which gets the types.
func (t *tables) files(d *data) bool {
	uses := false
	for what, name := range fileRituals {
		if !t.p.fits(name) {
			continue
		}
		uses = true
		s := t.p.about.Imports[name]
		params, kind := 1, 0
		if name == "write" {
			params, kind = 2, t.id(s.Params[1])
		}
		d.forward("ritual_host_"+name, params, s.Waits, s.Waits || s.Result == "void", what, kind, t.id(s.Result), toInt(s.Falters == "string"))
	}
	return uses
}
