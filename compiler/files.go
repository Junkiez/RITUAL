package compiler

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Programs of several files: summon { Net, scores as rate } from "./net.rit"
//
// All files become one program. Every position knows its file, and names are looked
// up in the file where they are written. So each file only sees its own top-level names
// and those that it summons, and an enchantment means the same wherever it is used.

type sourceFile struct {
	path     string // as shown in errors; "" if there is only a text
	toks     []token
	types    map[string]Type // names of its archetypes and glyphs -> their names in the whole program
	declared map[string]bool // its top-level names -> whether they are revealed
	links    map[string]link // what it summons from other files, by its name here
	summons  map[int]summons // by index of the token after "summon"
	parsed   bool
}

type link struct {
	file int
	name string
}

type summons struct {
	file, end int // end is the index of the token after it
	names     []importedName
}

type importedName struct{ name, here token }

// CompileFile is like Compile, for a file that may summon from others. It also
// returns the warnings.
func CompileFile(file string) ([]byte, []string, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, err
	}
	out, err := build(file, string(src), "", true)
	return out.Wasm, out.Warnings, err
}

// BuildFile is like Build, for a file that may summon from others.
func BuildFile(file, wasmFile string) (Output, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return Output{}, err
	}
	return build(file, string(src), wasmFile, false)
}

// parseFiles parses a file and all that it needs. The ones that it summons from go
// first, so that their top-level statements have run before its own.
func (p *Program) parseFiles(file, src string) {
	byPath := map[string]int{}
	taken := map[Type]bool{}
	var load func(file, src string) int
	load = func(file, src string) int {
		i := len(p.files)
		f := &sourceFile{path: file, types: map[string]Type{}, declared: map[string]bool{}, links: map[string]link{}, summons: map[int]summons{}}
		p.files = append(p.files, f)
		if file != "" {
			byPath[sameFile(file)] = i
		}
		f.toks = p.tokens(src, i)
		name := func(k int, t token) {
			if t.kind != tKeyword || t.text != "glyph" && t.text != "archetype" && t.text != "spirit" || f.toks[k+1].kind != tIdent {
				return
			}
			name := f.toks[k+1]
			if Type(name.text).isSmall() {
				fail(name.pos, "the name '%s' is reserved for a type of numbers", name.text)
			}
			if name.text == artifact {
				fail(name.pos, "the name 'artifact' is reserved for files")
			}
			if name.text == vision {
				fail(name.pos, "the name 'vision' is reserved for pictures")
			}
			if name.text == packed {
				fail(name.pos, "the name 'packed' is reserved for matrices in few bits")
			}
			if name.text == nearby || name.text == scene {
				fail(name.pos, "the name '%s' is reserved for a ready-made type", name.text)
			}
			if i > 0 && f.types[name.text] != "" {
				fail(name.pos, "'%s' is already declared", name.text)
			}
			unique := Type(name.text)
			for n := 2; i > 0 && taken[unique]; n++ {
				unique = Type(name.text + "$" + strconv.Itoa(n))
			}
			taken[unique] = true
			f.types[name.text] = unique
			if t.text == "glyph" {
				if p.glyphNames == nil {
					p.glyphNames = map[Type]bool{}
				}
				p.glyphNames[unique] = true
			}
		}
		for k, t := range f.toks {
			p.try(func() { name(k, t) })
		}
		ps := &parser{toks: f.toks, prog: p, fn: p.Main}
		for k, t := range f.toks {
			if t.kind != tKeyword || t.text != "summon" || f.toks[k+1].kind != tPunct || f.toks[k+1].text != "{" {
				continue
			}
			p.study.stage(readingFiles)
			ps.i = k + 1
			p.try(func() {
				names, from := ps.importList()
				s := summons{end: ps.i, names: names}
				next := p.beside(i, from)
				known := false
				if s.file, known = byPath[sameFile(next)]; !known {
					text, err := p.read(next)
					if err != nil {
						fail(from.pos, "cannot read %s", next)
					}
					s.file = load(next, string(text))
				} else if !p.files[s.file].parsed {
					if s.file == i {
						fail(from.pos, "a file cannot summon from itself")
					}
					fail(from.pos, "%s and this file need each other; move what both need to a third one", next)
				}
				f.summons[k+1] = s
				p.study.stage(readingFiles)
				p.study.summoned(from, s)
				p.link(i, s)
			})
		}
		ps.i = 0
		p.study.stage(parsing)
		ps.file()
		f.parsed = true
		return i
	}
	load(file, src)
}

// sameFile gives the same text for every way to write a path.
func sameFile(file string) string {
	if abs, err := filepath.Abs(file); err == nil {
		file = abs
	}
	if runtime.GOOS == "windows" {
		file = strings.ToLower(file)
	}
	return file
}

// importList parses: { name, name as other } from "./file.rit"
func (p *parser) importList() (names []importedName, from token) {
	p.expect("{")
	for !p.at("}") {
		n := importedName{name: p.ident()}
		n.here = n.name
		if t := p.cur(); t.kind == tIdent && t.text == "as" {
			p.advance()
			n.here = p.ident()
		}
		names = append(names, n)
		if !p.accept(",") {
			break
		}
	}
	p.expect("}")
	if t := p.advance(); t.kind != tIdent || t.text != "from" {
		fail(t.pos, `expected 'from "./file.rit"', found %s`, t.describe())
	}
	if from = p.advance(); from.kind != tString {
		fail(from.pos, "expected the path of a file in quotes after 'from'")
	}
	p.semicolon()
	return names, from
}

// beside resolves a path, which is relative to the file that has it.
func (p *Program) beside(file int, from token) string {
	name := string(utf16.Decode(from.str))
	if p.files[0].path == "" {
		fail(from.pos, "only a program in a file can summon from others")
	}
	if strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".mjs") {
		fail(from.pos, `from JavaScript, summon one ritual at a time: summon ritual name() from "%s"`, name)
	}
	if !strings.HasSuffix(name, ".rit") || !strings.HasPrefix(name, "./") && !strings.HasPrefix(name, "../") {
		fail(from.pos, `the path has to look like "./file.rit" or "../folder/file.rit"`)
	}
	return filepath.Join(filepath.Dir(p.files[file].path), filepath.FromSlash(name))
}

func (p *Program) link(file int, s summons) {
	f, other := p.files[file], p.files[s.file]
	one := func(n importedName) {
		if p.study.here(n.name.text) {
			p.study.offerRevealed(s.file)
		}
		revealed, ok := other.declared[n.name.text]
		if !ok {
			fail(n.name.pos, "%s has no '%s'", other.path, n.name.text)
		}
		if !revealed {
			fail(n.name.pos, "%s does not reveal '%s'; write 'reveal' in front of it there", other.path, n.name.text)
		}
		if f.links[n.here.text].name != "" {
			fail(n.here.pos, "'%s' is already summoned", n.here.text)
		}
		f.links[n.here.text] = link{s.file, n.name.text}
		p.study.linked(n)
	}
	for _, n := range s.names {
		p.try(func() { one(n) })
	}
}

// find returns the file that a top-level name belongs to, and its name there.
func (p *Program) find(name string, pos Pos) (int, string) {
	if p == nil || pos.File >= len(p.files) {
		return 0, name
	}
	if l := p.files[pos.File].links[name]; l.name != "" {
		return l.file, l.name
	}
	return pos.File, name
}

// key identifies a top-level name of a file among those of all files.
func (p *Program) key(name string, pos Pos) string {
	file, name := p.find(name, pos)
	if file == 0 {
		return name
	}
	return name + "\x00" + strconv.Itoa(file)
}

// typeName returns the archetype or glyph that a name stands for, or "".
func (p *Program) typeName(name string, pos Pos) string {
	file, name := p.find(name, pos)
	if p == nil || file >= len(p.files) {
		return ""
	}
	if t := p.files[file].types[name]; t != "" || name != artifact && readyTypes[name] == nil {
		return string(t)
	}
	if !slices.ContainsFunc(p.Archetypes, func(r *Archetype) bool { return r.Name == name }) && !(name != artifact && p.isReady(pos)) {
		return ""
	}
	return name
}

// isReady reports whether something is in the ready-made rituals.
func (p *Program) isReady(pos Pos) bool { return p.ready > 0 && pos.File == p.ready }

// artifact is the type of files. It is an archetype that a program has if it uses it.
const artifact = "artifact"

func (p *Program) useArtifact() {
	if len(p.files) > 0 && p.typeName(artifact, Pos{}) == "" {
		p.Archetypes = append(p.Archetypes, &Archetype{Name: artifact, Fields: []Param{{Name: "name", Type: String}, {Name: "type", Type: String}, {Name: "bytes", Type: "byte[]"}}})
	}
}

// vision is the type of pictures, and packed that of matrices in few bits. They are
// archetypes as well; see "Pictures" and "Small weights" in ready.rit. The rituals there
// mention them even if the program has none.
const (
	vision = "vision"
	packed = "packed"
	nearby = "neighbours"
	scene  = "scene"
)

var readyTypes = map[string][]Param{
	vision: {{Name: "wide", Type: Int}, {Name: "high", Type: Int}, {Name: "pixels", Type: "float4[]"}},
	nearby: {{Name: "places", Type: "float3[]"}, {Name: "heads", Type: "int[]"}, {Name: "next", Type: "int[]"}, {Name: "reach", Type: Number}, {Name: "scale", Type: Number}, {Name: "side", Type: Int}, {Name: "around", Type: Int}, {Name: "turn", Type: Int}},
	scene:  {{Name: "boxes", Type: "float4[]"}, {Name: "ways", Type: "int[]"}, {Name: "triangles", Type: "float4[]"}},
	packed: {{Name: "rows", Type: Int}, {Name: "columns", Type: Int}, {Name: "bits", Type: Int}, {Name: "places", Type: "int[]"}, {Name: "scales", Type: "float[]"}},
}

// useReady adds a ready-made type to the program, if name is one.
func (p *Program) useReady(name string, pos Pos) {
	if fields := readyTypes[name]; fields != nil && !p.isReady(pos) && len(p.files) > 0 && p.typeName(name, Pos{}) == "" {
		p.Archetypes = append(p.Archetypes, &Archetype{Name: name, Fields: fields})
	}
}

// holdsArtifacts reports whether values of type t can refer to artifacts.
func (p *Program) holdsArtifacts(t Type, seen map[Type]bool) bool {
	for t.isArray() {
		t = t.elem()
	}
	if t == artifact || seen[t] {
		return t == artifact
	}
	seen[t] = true
	for _, r := range p.Archetypes {
		if Type(r.Name) == t {
			return slices.ContainsFunc(r.Fields, func(f Param) bool { return p.holdsArtifacts(f.Type, seen) })
		}
	}
	return false
}

// readsFiles reports whether JavaScript has to wait for the files given to f.
func (p *Program) readsFiles(f *Func) bool {
	return slices.ContainsFunc(f.Params, func(prm Param) bool { return p.holdsArtifacts(prm.Type, map[Type]bool{}) })
}

// declare notes a top-level name, so that other files can summon it.
func (p *parser) declare(name token) {
	if name.pos.File >= len(p.prog.files) { // a ready-made enchantment
		return
	}
	f := p.prog.files[name.pos.File]
	if f.links[name.text].name != "" {
		fail(name.pos, "'%s' is already summoned from another file", name.text)
	}
	f.declared[name.text] = p.revealing
	p.prog.study.declared(p.prog, name)
}

// modulePath makes the path of a JavaScript module relative to the main file, next
// to which the generated module usually is.
func (p *Program) modulePath(from string, pos Pos) string {
	if pos.File == 0 || !strings.HasPrefix(from, "./") && !strings.HasPrefix(from, "../") {
		return from
	}
	dir, err := filepath.Rel(filepath.Dir(p.files[0].path), filepath.Dir(p.files[pos.File].path))
	if err != nil {
		return from
	}
	from = path.Join(filepath.ToSlash(dir), from)
	if !strings.HasPrefix(from, "../") {
		from = "./" + from
	}
	return from
}

// uniteSummoned makes one ritual of those that several files summon from outside
// under the same name, because the outside only has one.
func (c *checker) uniteSummoned(p *Program) {
	first := map[string]*Func{}
	kept := p.Funcs[:0:0]
	for _, f := range p.Funcs {
		same := first[f.Name]
		if !f.Declared || same == nil || same.Pos.File == f.Pos.File {
			if f.Declared && same == nil {
				first[f.Name] = f
			}
			kept = append(kept, f)
			continue
		}
		equal := len(f.Params) == len(same.Params) && f.Result == same.Result && f.Falters == same.Falters && f.Distant == same.Distant && f.From == same.From
		for i := range f.Params {
			equal = equal && f.Params[i].Type == same.Params[i].Type
		}
		if !equal {
			fail(f.Pos, "ritual '%s' is summoned differently in %s", f.Name, p.files[same.Pos.File].path)
		}
		c.funcs[p.key(f.Name, f.Pos)] = same
	}
	p.Funcs = kept
}
