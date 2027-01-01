//go:build llvm22

package native

import (
	"fmt"
	"slices"
	"strings"
)

// The runtime frees memory, shows values and reads JSON, so it has to know what the
// types of a program look like in memory. tables writes that down in C, around the
// runtime itself; runtime/types.h explains it. host/memory.go and host/grids.go have
// the same rules.
type tables struct {
	p      *program
	ids    map[string]int
	types  []string // lines of C, by id
	fields []string
	names  []string // of glyphs
}

const mat4 = "float4x4"

var smallKinds = map[string]string{"number": "NUMBER", "float": "FLOAT", "half": "HALF", "int": "INT", "byte": "BYTE", "tiny": "TINY"}

func isVec(t string) bool { return t == "float2" || t == "float3" || t == "float4" }

// sizeOf is what a value takes in an archetype or list.
func sizeOf(t string) int {
	if t == "float3" || t == "float4" {
		return 16
	}
	return 8
}

// quoted makes a string of C, in which only ASCII stays as it is.
func quoted(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		if c < ' ' || c > '~' || c == '"' || c == '\\' || c == '?' {
			fmt.Fprintf(&b, "\\%03o", c)
		} else {
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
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
	t.types = append(t.types, "") // before its parts, which may refer to it
	plain, maybe := strings.CutSuffix(name, "?")
	about := t.p.about
	var s struct {
		kind, base             string
		rank, elem, each, head int
		first, count, size     int
		before, look           int
	}
	s.kind, s.base = "NOTHING", "NOTHING"
	fields, isArchetype := about.Archetypes[plain]
	glyphs, isGlyph := about.Glyphs[plain]
	small, list := "", strings.HasSuffix(plain, "]")
	if at := strings.IndexByte(plain, '['); list && strings.Count(plain, "[") == 1 && plain[:at] != "number" {
		small = smallKinds[plain[:at]]
	}
	switch {
	case smallKinds[plain] != "":
		s.kind = smallKinds[plain]
	case plain == "boolean":
		s.kind = "THUTH"
	case plain == "string":
		s.kind = "WORDS"
	case plain == "$frame":
		s.kind = "FRAME"
	case isGlyph:
		s.kind, s.first, s.count = "GLYPH", len(t.names), len(glyphs)
		for _, g := range glyphs {
			t.names = append(t.names, quoted(g))
		}
	case isVec(plain):
		s.kind, s.base, s.rank = "VEC", "FLOAT", int(plain[5]-'0')
	case small != "" || plain == mat4:
		s.kind, s.base, s.rank = "PACKED", small, 1+strings.Count(plain, ",")
		if plain == mat4 {
			s.base, s.rank = "FLOAT", 2
		}
		s.each = map[string]int{"FLOAT": 4, "INT": 4, "HALF": 2, "BYTE": 1, "TINY": 1}[s.base]
		s.head = 12
		if s.rank > 1 {
			s.head = (12 + 4*s.rank + 7) &^ 7
		}
	case list:
		elem := strings.TrimSuffix(plain, "[]")
		s.kind, s.elem, s.each, s.head = "LIST", t.id(elem), sizeOf(elem), 12
	case slices.Contains(about.Spirits, plain):
		s.kind = "SPIRIT"
	case isArchetype:
		s.kind = "ARCHETYPE"
		var lines []string
		for _, f := range fields {
			lines = append(lines, fmt.Sprintf("{%s, %d, %d}", quoted(f[0]), t.id(f[1]), s.size))
			s.size += sizeOf(f[1])
		}
		s.size = max(s.size, 8)
		s.first, s.count = len(t.fields), len(fields) // the parts have added theirs by now
		t.fields = append(t.fields, lines...)
		if slices.Contains(about.Kinds, plain) {
			s.before = 8
		}
		if plain == "artifact" {
			s.look = 2
		} else if strings.HasPrefix(plain, "tome<") {
			s.look = 1
		}
	}
	t.types[id] = fmt.Sprintf("{T_%s, T_%s, %d, %d, %d, %d, %d, %d, %d, %d, %d, %d, %s, %s}", s.kind, s.base, s.rank, toInt(maybe), s.look, s.before,
		s.head, s.each, s.elem, s.first, s.count, s.size, quoted(plain), quoted(spelled(name)))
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
	line := t.types[t.id(name)]
	for _, kind := range []string{"WORDS", "PACKED", "LIST", "ARCHETYPE", "SPIRIT", "FRAME"} {
		if strings.HasPrefix(line, "{T_"+kind+",") {
			return true
		}
	}
	return false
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

// array writes a table, with one more at the end, because C has no empty ones.
func array(b *strings.Builder, what string, lines []string, last string) {
	fmt.Fprintf(b, "static const %s[] = {\n  %s\n};\n", what, strings.Join(append(lines, last), ",\n  "))
}

// tables gives the whole C file of a program, and ritual.h.
func (p *program) tables(opts Options) (code, header string) {
	t := &tables{p: p, ids: map[string]int{}}
	t.id("") // nothing is 0
	frame := t.id("$frame")
	number := func(name string) string { return fmt.Sprint(t.id(name)) }
	var kinds, texts, roots, frames, refs []string
	for _, k := range p.about.Kinds {
		kinds = append(kinds, number(k))
	}
	for _, x := range p.about.Texts {
		texts = append(texts, number(x))
	}
	for _, g := range t.roots() {
		roots = append(roots, number(g.Type))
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
				refs = append(refs, fmt.Sprintf("{%d, %d}", r.Index, t.id(r.Type)))
			}
		}
		frames = append(frames, fmt.Sprintf("{%d, %d, %d, %d, %d}", f.Vars, first, len(refs)-first, t.id(f.Result), t.id(f.Falters)))
	}
	glue, usesFiles := t.files()
	byteList := t.id("byte[]")
	header, inC, _ := t.inC()
	if len(opts.With) > 0 {
		glue += "#include \"ritual.h\"\n" + inC
	}

	b := &strings.Builder{}
	b.WriteString("#include \"types.h\"\n")
	array(b, "field fields", t.fields, "{0}")
	array(b, "char *const names", t.names, "0")
	array(b, "type types", t.types, "{0}")
	array(b, "uint32_t kinds", kinds, "0")
	array(b, "uint32_t texts", texts, "0")
	array(b, "uint32_t root_types", roots, "0")
	array(b, "ref refs", refs, "{0}")
	array(b, "frame frames", frames, "{0}")
	fmt.Fprintf(b, "#define FRAME_TYPE %d\n#define ROOTS %d\n#define LAST_FRAME %d\n#define BYTE_LIST %d\n", frame, len(roots), last, byteList)
	fmt.Fprintf(b, "#define USES_FILES %d\n#define USES_PICTURES %d\n#define USES_CORES %d\n", toInt(usesFiles), toInt(p.imports("behold")), toInt(p.multiplies() >= 0))
	b.WriteString(t.cards(opts))
	b.WriteString("#include \"runtime.c\"\n")
	b.WriteString(glue)
	return b.String(), header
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

var fileRituals = []string{"read", "write", "erase", "list"}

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
func (t *tables) files() (string, bool) {
	b := &strings.Builder{}
	for _, name := range fileRituals {
		if !t.p.fits(name) {
			continue
		}
		s := t.p.about.Imports[name]
		data, kind := "0", 0
		params, what := "ptr path", strings.ToUpper(name)
		if name == "list" {
			what = "LISTING"
		}
		if name == "write" {
			data, kind = "data", t.id(s.Params[1])
			params += ", ptr data"
		}
		call := fmt.Sprintf("(%s, path, %s, %d, %d, %d", what, data, kind, t.id(s.Result), toInt(s.Falters == "string"))
		switch {
		case s.Waits:
			fmt.Fprintf(b, "void ritual_host_%s(%s, ptr leaf) { file_later%s, leaf); }\n", name, params, call)
		case s.Result == "void":
			fmt.Fprintf(b, "void ritual_host_%s(%s) { file_now%s); }\n", name, params, call)
		default:
			fmt.Fprintf(b, "ptr ritual_host_%s(%s) { return file_now%s); }\n", name, params, call)
		}
	}
	return b.String(), b.Len() > 0
}
