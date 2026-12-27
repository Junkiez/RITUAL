package compiler

import (
	"cmp"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// What an editor wants to know about a program, which is usually unfinished.
//
// This is the compiler itself, but it goes on after a mistake: with the next statement
// or declaration. On the way it notes what every name means. When it only compiles,
// Program.study is nil and the first mistake ends everything, as fail says.

// Study is what Examine finds out.
type Study struct {
	Mistakes []*Error // the first one is what the compiler says; File may be a summoned one
	Warnings []*Error
	Names    []Name   // in the order of the text
	Alone    []*Error // what only matters if this file is the program, and not summoned by one
	Outline  []Symbol
	Offers   []Offer

	prog    *Program
	c       *checker
	read    func(path string) ([]byte, error)
	texts   []string // of the files
	phase   int
	phases  []int               // of the mistakes
	trouble int                 // counts mistakes, also those that follow from others
	before  int                 // how many mistakes there were at the start of this declaration
	places  map[string]Pos      // of top-level names, by key
	tokens  map[Pos]token       // of the main file
	noted   map[Pos]func() Name // what is known about a place, worked out at the end
	fn      *Func               // that is being checked
	marked  bool                // whether the place for offers is part of the program
	seen    map[string]bool     // offers
	crashes []string            // for tests
}

// Name is a place in the main file where a name stands.
type Name struct {
	Pos  Pos
	Len  int    // in characters
	Code string // such as "immortal x: number"
	Doc  string
	File string // of the declaration
	Def  Pos    // Line is 0 if there is none
}

// Symbol is a declaration at the top level.
type Symbol struct {
	Name, Kind string // "ritual", "archetype", "field" and so on
	Pos        Pos    // of the name
	Start, End Pos
	Inside     []Symbol
}

// Offer is something that could be written at a place.
type Offer struct {
	Name, Kind, Code, Doc string
}

// The checker works in this order. Later mistakes may only follow from earlier ones, so
// they are left out.
const (
	readingFiles = iota
	parsing
	weaving
	declaring
	checking
	alone
)

// quiet ends a statement like a mistake, where the reason is known already.
type quiet struct{}

// cursor is a letter that stands where offers are wanted. No keyboard has it.
const cursor = "\u01C3"

// Examine studies the text of a file, which may be "" if it has no place yet. Files
// that it summons come from read, or from the disk if that is nil.
func Examine(file, src string, read func(path string) ([]byte, error)) *Study {
	s := &Study{read: read, places: map[string]Pos{}, tokens: map[Pos]token{}, noted: map[Pos]func() Name{}, seen: map[string]bool{}}
	if read == nil {
		s.read = os.ReadFile
	}
	s.prog = newProgram()
	s.prog.study = s
	s.prog.try(func() { s.prog.parseFiles(file, src) })
	s.stage(weaving)
	s.prog.try(s.prog.weave)
	s.prog.try(func() { check(s.prog) })
	s.finish()
	return s
}

// Complete returns what could be written at a byte of the text.
func Complete(file, src string, at int, read func(path string) ([]byte, error)) []Offer {
	line := strings.LastIndexByte(src[:at], '\n') + 1
	closers := ""
	for _, r := range src[line:at] { // what is still open in this line
		switch r {
		case '(':
			closers = ")" + closers
		case '[':
			closers = "]" + closers
		case '{':
			closers = "}" + closers
		case ')', ']', '}':
			if closers != "" {
				closers = closers[1:]
			}
		}
	}
	// If the statement is too unfinished to be understood, try to finish it.
	for i, end := range []string{"", closers, closers + " {}", ": 0" + closers} {
		if i == 1 && end == "" {
			continue
		}
		s := Examine(file, src[:at]+cursor+end+src[at:], read)
		if !s.marked { // in a comment or in words
			return nil
		}
		if len(s.Offers) > 0 {
			return s.Offers
		}
	}
	return nil
}

// ---- For the compiler, which has no study when it only compiles ----

func (s *Study) stage(phase int) {
	if s != nil {
		s.phase = phase
	}
}

func (s *Study) count() int {
	if s == nil {
		return 0
	}
	return s.trouble
}

// next says that another declaration starts.
func (s *Study) next() {
	if s != nil {
		s.before = len(s.Mistakes)
	}
}

func (s *Study) inside(f *Func) {
	if s != nil {
		s.fn = f
	}
}

func (s *Study) warn(e *Error) {
	if s != nil {
		s.Warnings = append(s.Warnings, e)
	}
}

func (s *Study) text(file int, src string) {
	if s == nil {
		return
	}
	for len(s.texts) <= file {
		s.texts = append(s.texts, "")
	}
	s.texts[file] = src
}

func (p *Program) read(path string) ([]byte, error) {
	if p.study != nil {
		return p.study.read(path)
	}
	return os.ReadFile(path)
}

// ---- Going on after a mistake ----

// try runs f and reports whether it got through. Without a study, a mistake goes on up.
func (p *Program) try(f func()) (ok bool) {
	s := p.study
	if s == nil {
		f()
		return true
	}
	before := s.trouble
	defer func() {
		switch r := recover().(type) {
		case nil:
			return
		case *Error:
			if s.trouble == before { // otherwise this may only follow from a mistake inside
				s.note(r)
			}
		case quiet:
		default:
			s.crashes = append(s.crashes, strings.TrimSpace(errorText(r)))
		}
		s.trouble++
		ok = false
	}()
	f()
	return true
}

func errorText(r any) string {
	if err, ok := r.(error); ok {
		return err.Error()
	}
	text, _ := r.(string)
	return text
}

func (s *Study) note(e *Error) {
	if s.fn != nil && s.fn.charm != "" {
		s.fn.blame(e)
	}
	if s.phase == parsing && len(s.Mistakes) > s.before {
		return // one for each declaration, because the parser may have lost its way
	}
	if e.Pos.File < len(s.prog.files) {
		e.File = s.prog.files[e.Pos.File].path
	}
	if s.phase == alone {
		s.Alone = append(s.Alone, e)
		return
	}
	if !slices.ContainsFunc(s.Mistakes, func(m *Error) bool { return m.Pos == e.Pos && m.Msg == e.Msg }) {
		s.Mistakes, s.phases = append(s.Mistakes, e), append(s.phases, s.phase)
	}
}

// tokens is tokenize, but it goes on after characters that mean nothing.
func (p *Program) tokens(src string, file int) []token {
	s := p.study
	if s == nil {
		return tokenize(src, file)
	}
	s.stage(readingFiles)
	s.text(file, src)
	lx := newLexer(src, file)
	var toks []token
	lost := false
	for {
		lx.started = false
		pos, off := lx.pos(), lx.off
		var t token
		ok := func() (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					e, isError := r.(*Error)
					if !isError {
						panic(r)
					}
					if !lost {
						s.note(e)
					}
					s.trouble++
					pos = e.Pos
				}
			}()
			t = lx.next()
			return true
		}()
		if !ok {
			word, first := "", byte(0)
			if lx.started {
				word = lx.src[lx.startAt:lx.off]
				if lx.startAt < len(lx.src) {
					first = lx.src[lx.startAt]
				}
			}
			if now := renamed[word]; now != "" { // it is clear what is meant
				t = token{kind: tIdent, text: now, pos: pos, nl: lx.nl}
				if keywords[now] {
					t.kind = tKeyword
				}
				toks = append(toks, t)
				continue
			}
			lost = true
			if first == '"' || first == '\'' || first == '`' {
				toks = append(toks, token{kind: tString, pos: pos, nl: lx.nl})
			}
			if lx.off == off || lx.started && lx.off == lx.startAt {
				_, n := utf8.DecodeRuneInString(lx.src[lx.off:])
				lx.off += n
			}
			continue
		}
		toks = append(toks, t)
		if t.kind == tEOF {
			break
		}
	}
	if file == 0 {
		s.collect(toks)
	}
	return toks
}

func (s *Study) collect(toks []token) {
	for _, t := range toks {
		s.tokens[t.pos] = t
		s.marked = s.marked || strings.Contains(t.text, cursor)
		for _, part := range t.parts {
			s.collect(part.toks)
		}
	}
}

// attempt parses a statement or declaration. After a mistake, it goes to where the next
// one seems to start, and reports whether that is still in the same block.
func (p *parser) attempt(inBlock bool, f func()) bool {
	if p.prog.study == nil {
		f()
		return true
	}
	saved := *p
	if p.prog.try(f) {
		return true
	}
	at := saved.i
	if len(p.toks) > 0 && len(saved.toks) > 0 && &p.toks[0] == &saved.toks[0] {
		at = p.i
	}
	*p = saved
	return p.resume(at, inBlock)
}

// opens reports whether a token at the start of a line begins a declaration.
func (t token) opens() bool {
	return t.kind == tKeyword && t.nl && t.pos.Col == 1 && slices.Contains([]string{"ritual", "reveal", "archetype", "glyph", "runes", "spirit", "sigil", "curse", "enchantment", "ward", "summon"}, t.text)
}

func (p *parser) resume(at int, inBlock bool) bool {
	var open []string
	start := p.i
	for ; p.cur().kind != tEOF; p.i++ {
		t := p.cur()
		if p.i > start {
			if t.opens() {
				return !inBlock
			}
			brace := slices.Contains(open, "{")
			begins := t.kind == tKeyword && slices.Contains([]string{"mortal", "immortal", "give", "ask", "chant", "doom", "falter"}, t.text)
			if p.i >= at && t.nl && !brace && (len(open) == 0 || begins) && t.text != "}" {
				return true
			}
		}
		if t.kind != tPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			open = append(open, t.text)
		case ")", "]":
			if n := len(open); n > 0 && open[n-1] != "{" {
				open = open[:n-1]
			}
		case "}":
			i := len(open) - 1
			for i >= 0 && open[i] != "{" {
				i--
			}
			if i < 0 {
				if inBlock {
					return true // the end of the block
				}
				p.i++
				return true
			}
			open = open[:i]
			if i == 0 && p.i >= at {
				p.i++
				return true
			}
		case ";":
			if len(open) == 0 && p.i >= at {
				p.i++
				return true
			}
		}
	}
	return true
}

// unfinished notes that a block has no end, and reports whether to go on without it.
func (p *parser) unfinished() bool {
	s := p.prog.study
	if s == nil {
		return false
	}
	return !p.prog.try(func() { fail(p.cur().pos, "expected '}', found end of file") })
}

// tried checks a statement or a part of one. After a mistake, the checker is as before.
func (c *checker) tried(f func()) bool {
	if c.prog.study == nil {
		f()
		return true
	}
	fn, scope, loops, caught, burying, known, changes := c.fn, c.scope, c.loops, c.catch, c.burying, c.known, c.changes
	if c.prog.try(f) {
		return true
	}
	c.fn, c.scope, c.loops, c.catch, c.burying, c.known, c.changes = fn, scope, loops, caught, burying, known, changes
	return false
}

// checked is stmt, but it goes on after a mistake: variables that should be there now
// are, and what a chant repeats is checked.
func (c *checker) checked(s Stmt) {
	if c.tried(func() { c.stmt(s) }) {
		return
	}
	declare := func(d *Declarator, isConst bool) {
		if d != nil && d.Var == nil {
			c.tried(func() {
				d.Var = c.declare(d.Name, d.Pos, d.Type, isConst)
				d.Var.broken = d.Type == ""
			})
		}
	}
	switch s := s.(type) {
	case *VarDecl:
		for _, d := range s.Decls {
			declare(d, s.Const)
		}
	case *ForOf:
		if s.Decl.Var == nil {
			c.push()
			declare(s.Index, s.Cons)
			declare(s.Decl, s.Cons)
			c.loopBody(s.Body)
			c.pop()
		}
	case *ExprStmt:
		if co, ok := s.X.(*Coven); ok {
			for _, a := range co.Arms {
				declare(a.Decl, a.Const)
			}
		}
	}
}

// ---- What names mean ----

// at notes what stands at a place. The first one wins, because later ones may come from
// a copy of the code, such as a ritual for another type.
func (s *Study) at(pos Pos, name string, what func() Name) {
	if s == nil || pos.File != 0 || s.noted[pos] != nil {
		return
	}
	if t, ok := s.tokens[pos]; !ok || t.text != name { // made by the compiler
		return
	}
	s.noted[pos] = what
}

func (s *Study) variable(pos Pos, v *Var, known Type) {
	s.at(pos, v.Name, func() Name {
		return s.found(v.pos, v.code(known))
	})
}

func (v *Var) code(known Type) string {
	code := "mortal " + v.Name
	if v.Const {
		code = "immortal " + v.Name
	}
	if v.param {
		code = v.Name
	}
	if t := cmp.Or(known, v.Type); t != "" {
		code += ": " + shown(t)
	}
	return code
}

func (s *Study) ritual(pos Pos, name string, f *Func) {
	s.at(pos, name, func() Name { return s.found(f.Pos, f.header(nil)) })
}

func (s *Study) generic(pos Pos, name string, tm *template) {
	s.at(pos, name, func() Name {
		if tm.ready {
			return Name{Code: tm.sketch.header(tm.names), Doc: s.comment(tm.name.pos)}
		}
		return s.found(tm.name.pos, tm.sketch.header(tm.names))
	})
}

func (s *Study) builtin(pos Pos, name, key string) {
	if s == nil {
		return
	}
	if b, ok := builtins[key]; ok {
		s.at(pos, name, func() Name { return Name{Code: b.code, Doc: b.doc} })
	}
}

func (s *Study) field(pos Pos, f Param) {
	s.at(pos, f.Name, func() Name { return s.found(f.Pos, f.Name+": "+shown(f.Type)) })
}

func (s *Study) rune(e *Member, r *Glyph) {
	name := e.Name
	if id, ok := e.X.(*Ident); ok {
		s.top(id.Pos, id.Name)
	}
	s.at(e.At, name, func() Name {
		n := Name{Code: shown(Type(r.Name)) + "." + name}
		if i := slices.Index(r.Names, name); i >= 0 {
			n = s.found(r.at[i], n.Code)
		}
		return n
	})
}

// top notes a top-level name, of any kind.
func (s *Study) top(pos Pos, name string) {
	s.at(pos, name, func() Name { n, _ := s.meaning(name, pos); return n })
}

// charm notes the name after an @.
func (s *Study) charm(p *Program, t token) {
	if s.here(t.text) {
		s.offerCharms(t.pos)
	}
	s.at(t.pos, t.text, func() Name {
		if n, ok := s.meaning(t.text, t.pos); ok {
			return n
		}
		b := builtins["@"+t.text]
		return Name{Code: b.code, Doc: b.doc}
	})
}

// declared notes a top-level declaration.
func (s *Study) declared(p *Program, name token) {
	if s != nil {
		s.places[p.key(name.text, name.pos)] = name.pos
		s.top(name.pos, name.text)
	}
}

// typeName notes a type.
func (s *Study) typeName(p *parser, t token) {
	if s == nil {
		return
	}
	if s.here(t.text) {
		s.offerTypes(p, t.pos, true)
	}
	if p.types[t.text] != "" || t.kind != tIdent {
		return
	}
	if p.prog.typeName(t.text, t.pos) != "" {
		s.top(t.pos, t.text)
	} else if builtins[t.text].kind == "type" {
		s.builtin(t.pos, t.text, t.text)
	}
}

// evoked notes the name of an archetype after "evoke" or in a spirit.
func (s *Study) evoked(p *parser, t token) {
	if s.here(t.text) {
		s.offerTypes(p, t.pos, false)
	}
	s.top(t.pos, t.text)
}

// kind notes the archetype that a spirit may be.
func (s *Study) kind(sp *Spirit, e *Is) {
	if s == nil {
		return
	}
	if s.here(e.Name) && sp != nil {
		for _, o := range sp.Of {
			s.offer(o.Name, "archetype", s.typeCode(o.Type), "")
		}
		panic(quiet{})
	}
	s.at(e.At, e.Name, func() Name {
		if n, ok := s.meaning(e.Name, e.At); ok {
			return n
		}
		if sp != nil { // of another file
			for _, o := range sp.Of {
				if o.Name == e.Name {
					return s.found(o.Pos, s.typeCode(o.Type))
				}
			}
		}
		return Name{}
	})
}

// summoned notes the path of a file.
func (s *Study) summoned(from token, file summons) {
	s.at(from.pos, "", func() Name {
		return Name{File: s.prog.files[file.file].path, Def: Pos{1, 1, file.file}}
	})
}

func (s *Study) linked(n importedName) {
	for _, t := range []token{n.name, n.here} {
		s.at(t.pos, t.text, func() Name { n, _ := s.meaning(n.here.text, n.here.pos); return n })
	}
}

// lane notes v.x or v.zyx, which is a t.
func (s *Study) lane(m *Member, t Type) {
	s.at(m.At, m.Name, func() Name { return Name{Code: m.Name + ": " + shown(t)} })
}

// method notes the steps and ends of a flow, and methodOf any method.
func (s *Study) method(m *Member) {
	if s != nil && (flowEnds[m.Name] != "" || m.Name == "map" || m.Name == "filter") {
		s.builtin(m.At, m.Name, "list."+m.Name)
	}
}

func (s *Study) methodOf(m *Member, t Type) {
	if s == nil {
		return
	}
	for _, of := range methodsOf(t) {
		s.builtin(m.At, m.Name, of+"."+m.Name)
	}
}

// methodsOf returns what a type is, as in builtins, for the methods it has.
func methodsOf(t Type) []string {
	switch {
	case t.isTome():
		return []string{"tome"}
	case t == String:
		return []string{"words"}
	case t == "words[]":
		return []string{"words[]", "list"}
	case t.isArray() && t.elem() == Number:
		return []string{"numbers", "list"}
	case t.isArray() && t.elem().isSmall():
		return []string{"vector", "numbers", "list"}
	case t.isArray() && t.elem().isVec():
		return []string{"float3[]", "list"}
	case t.isArray():
		return []string{"list"}
	case t.isGrid():
		return []string{"grid"}
	case t == Mat4:
		return []string{"float4x4"}
	case t == vision:
		return []string{vision}
	case t == nearby, t == scene:
		return []string{string(t)}
	}
	return nil
}

// meaning says what a top-level name stands for where it is used.
func (s *Study) meaning(name string, pos Pos) (Name, bool) {
	p := s.prog
	key := p.key(name, pos)
	at := s.places[key]
	if t := Type(p.typeName(name, pos)); t != "" {
		if t == artifact {
			b := builtins[artifact]
			return Name{Code: b.code, Doc: b.doc}, true
		}
		if readyTypes[string(t)] != nil {
			b := builtins[string(t)]
			return Name{Code: b.code, Doc: b.doc}, true
		}
		return s.found(at, s.typeCode(t)), true
	}
	if e := p.Enchantments[key]; e != nil {
		f := &Func{Params: e.Params, Result: Void}
		return s.found(at, "enchantment "+name+strings.TrimPrefix(f.header(nil), "ritual ")), true
	}
	if f := p.Wards[key]; f != nil {
		return s.found(at, strings.Replace(f.header(nil), "ritual", "ward", 1)), true
	}
	if list := p.templates[key]; len(list) > 0 {
		return s.found(at, list[0].sketch.header(list[0].names)), true
	}
	for _, f := range p.Funcs {
		if f.op == "" && !f.hidden && f.Name == name && p.key(f.Name, f.Pos) == key {
			return s.found(at, f.header(nil)), true
		}
	}
	if s.c != nil {
		if v := s.c.top.vars[key]; v != nil {
			return s.found(at, v.code("")), true
		}
	}
	return Name{}, false
}

func (s *Study) typeCode(t Type) string {
	block := func(word string, lines []string) string {
		return word + " " + shown(t) + " {\n  " + strings.Join(lines, ",\n  ") + "\n}"
	}
	var lines []string
	for _, r := range s.prog.Archetypes {
		if r.Name == string(t) {
			for _, f := range r.Fields {
				lines = append(lines, f.Name+": "+shown(f.Type))
			}
			return block("archetype", lines)
		}
	}
	for _, r := range s.prog.Glyphs {
		if r.Name == string(t) {
			return block("glyph", r.Names)
		}
	}
	for _, r := range s.prog.Spirits {
		if r.Name == string(t) {
			for _, o := range r.Of {
				lines = append(lines, o.Name)
			}
			return block("spirit", lines)
		}
	}
	return shown(t)
}

// found makes a Name with a declaration.
func (s *Study) found(def Pos, code string) Name {
	n := Name{Code: code, Def: def, Doc: s.comment(def)}
	if def.File < len(s.prog.files) {
		n.File = s.prog.files[def.File].path
	}
	if s.prog.ready > 0 && def.File == s.prog.ready {
		n.File, n.Def = "", Pos{}
	}
	return n
}

// comment returns the comment above a declaration, or behind it in the same line.
func (s *Study) comment(def Pos) string {
	if def.Line == 0 || def.File >= len(s.texts) {
		return ""
	}
	lines := strings.Split(s.texts[def.File], "\n")
	if def.Line > len(lines) {
		return ""
	}
	before := string([]rune(lines[def.Line-1])[:min(def.Col-1, utf8.RuneCountInString(lines[def.Line-1]))])
	if strings.ContainsAny(before, "({,;=") { // it shares its line, so the comment is about something else
		return ""
	}
	var out []string
	for i := def.Line - 2; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if strings.HasPrefix(line, "@") && len(out) == 0 {
			continue
		}
		text, ok := strings.CutPrefix(line, "//")
		if !ok {
			break
		}
		out = append(out, strings.TrimSpace(text))
	}
	slices.Reverse(out)
	if len(out) == 0 {
		line := lines[def.Line-1]
		if i := strings.LastIndex(line, " // "); i >= 0 && !strings.ContainsAny(line[i:], "\"`'") {
			return strings.TrimSpace(line[i+4:])
		}
	}
	return strings.Join(out, "\n")
}

// shown is a type as the program writes it.
func shown(t Type) string {
	var out strings.Builder
	parts := strings.Split(string(t), "$")
	for i, part := range parts {
		if i > 0 { // Name$2 is a Name of another file; $T$ is any type
			part = strings.TrimLeft(part, "0123456789")
		}
		out.WriteString(part)
	}
	return out.String()
}

func (f *Func) header(names []string) string {
	var out strings.Builder
	if f.Exported {
		out.WriteString("reveal ")
	}
	if f.Declared {
		out.WriteString("summon ")
	}
	if f.Distant {
		out.WriteString("distant ")
	}
	word := "ritual "
	if f.op != "" {
		word = "sigil "
	} else if f.kind == "runes" {
		word = "runes "
	}
	out.WriteString(word + f.Name)
	if len(names) > 0 {
		out.WriteString("<" + strings.Join(names, ", ") + ">")
	}
	out.WriteString("(")
	for i, prm := range f.Params {
		if i > 0 {
			out.WriteString(", ")
		}
		out.WriteString(prm.Name + ": " + shown(prm.Type))
	}
	out.WriteString(")")
	if f.Result != Void && f.Result != "" {
		out.WriteString(": " + shown(f.Result))
	}
	if f.Falters != "" {
		out.WriteString(" falters " + shown(f.Falters))
	}
	return out.String()
}

// finish sorts out what was noted.
func (s *Study) finish() {
	if len(s.Mistakes) > 0 {
		last := s.phases[0]
		kept := s.Mistakes[:0:0]
		for i, m := range s.Mistakes {
			if s.phases[i] <= last {
				kept = append(kept, m)
			}
		}
		s.Mistakes = kept
	}
	for pos, what := range s.noted {
		s.prog.try(func() {
			n := what()
			if n.Code == "" && n.Def.Line == 0 {
				return
			}
			t := s.tokens[pos]
			n.Pos, n.Len = pos, utf8.RuneCountInString(t.text)
			if t.kind == tString {
				n.Len = len(t.str) + 2
			}
			s.Names = append(s.Names, n)
		})
	}
	slices.SortFunc(s.Names, func(a, b Name) int { return a.Pos.compare(b.Pos) })
}

func (p Pos) compare(q Pos) int {
	return cmp.Or(cmp.Compare(p.Line, q.Line), cmp.Compare(p.Col, q.Col))
}

// ---- Outline ----

// outline notes a declaration that goes from token start to the current one.
func (p *parser) outline(start int) {
	s := p.prog.study
	if s == nil || p.cur().pos.File != 0 || start >= p.i {
		return
	}
	toks := p.toks[start:p.i]
	last := toks[len(toks)-1]
	end := last.pos
	end.Col += max(utf8.RuneCountInString(last.text), len(last.str)+2*b2i(last.kind == tString))
	i := 0
	for i < len(toks) && toks[i].text == "@" { // what it is enchanted with
		for i++; i < len(toks) && !toks[i].nl && toks[i].text != "@" && toks[i].text != "ritual" && toks[i].text != "reveal" && toks[i].text != "summon"; i++ {
		}
	}
	for i < len(toks) && (toks[i].text == "reveal" || toks[i].text == "summon" || toks[i].text == "distant") {
		i++
	}
	if i+1 >= len(toks) || toks[i].kind != tKeyword {
		return
	}
	kind, name := toks[i].text, toks[i+1]
	switch kind {
	case "ritual", "archetype", "glyph", "runes", "spirit", "enchantment", "ward", "sigil", "mortal", "immortal":
	case "curse":
		name = toks[i]
	default:
		return
	}
	if name.text == "" || kind != "sigil" && kind != "curse" && name.kind != tIdent {
		return
	}
	sym := Symbol{Name: name.text, Kind: kind, Pos: name.pos, Start: toks[0].pos, End: end}
	if kind == "sigil" {
		sym.Name = "sigil " + name.text
	}
	if kind == "archetype" || kind == "glyph" {
		for j := i + 2; j+1 < len(toks); j++ {
			if (toks[j].text == "{" || toks[j].text == ",") && toks[j+1].text != "" && toks[j+1].kind != tPunct {
				t := toks[j+1]
				to := t.pos
				to.Col += utf8.RuneCountInString(t.text)
				inside := "field"
				if kind == "glyph" {
					inside = "value"
				}
				sym.Inside = append(sym.Inside, Symbol{Name: t.text, Kind: inside, Pos: t.pos, Start: t.pos, End: to})
			}
		}
	}
	s.Outline = append(s.Outline, sym)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ---- Offers ----

// here reports whether offers are wanted for a name. Only the first place that
// knows what fits there makes some.
func (s *Study) here(name string) bool {
	return s != nil && len(s.Offers) == 0 && strings.Contains(name, cursor)
}

func (s *Study) offer(name, kind, code, doc string) {
	if name == "" || s.seen[name] || !isIdentStart([]rune(name)[0]) || strings.ContainsAny(name, cursor+" $") {
		return
	}
	s.seen[name] = true
	s.Offers = append(s.Offers, Offer{name, kind, code, doc})
}

// offerNames offers everything that can be used at this place.
func (s *Study) offerNames(c *checker, pos Pos) {
	defer panic(quiet{})
	for sc := c.scope; sc != nil; sc = sc.parent {
		names := make([]string, 0, len(sc.vars))
		for name := range sc.vars {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			v := sc.vars[name]
			if v.pos.File != pos.File && sc.parent == nil {
				continue // summoned ones come below
			}
			s.offer(v.Name, "variable", shown(v.Type), "")
		}
	}
	s.offerTop(pos, false)
	for _, name := range sortedKeys(builtins) {
		if b := builtins[name]; b.kind == "ritual" || b.kind == "namespace" {
			s.offer(name, b.kind, b.code, b.doc)
		}
	}
	c.readyMade("")
	for _, key := range sortedKeys(c.prog.templates) {
		name, file, _ := strings.Cut(key, "\x00")
		if file == strconv.Itoa(c.prog.ready) && c.prog.ready > 0 {
			tm := c.prog.templates[key][0]
			s.offer(name, "ritual", tm.sketch.header(tm.names), s.comment(tm.name.pos))
		}
	}
	for _, k := range strings.Fields(`mortal immortal give ask else chant do of banish continue yes no void evoke divine is
		doom falter salvage bury coven clash ritual reveal summon distant glyph runes archetype spirit sigil enchantment ward curse unleash falters`) {
		s.offer(k, "keyword", "", "")
	}
}

// offerTop offers the top-level names that a file knows: charms, or everything else.
func (s *Study) offerTop(pos Pos, charms bool) {
	f := s.prog.files[pos.File]
	for _, name := range append(sortedKeys(f.declared), sortedKeys(f.links)...) {
		if n, ok := s.meaning(name, pos); ok {
			if kind := kindOf(n.Code); charms == (kind == "enchantment" || kind == "ward") {
				s.offer(name, kind, n.Code, n.Doc)
			}
		}
	}
}

// offerRevealed offers what can be summoned from a file.
func (s *Study) offerRevealed(file int) {
	defer panic(quiet{})
	f := s.prog.files[file]
	for _, name := range sortedKeys(f.declared) {
		if n, ok := s.meaning(name, Pos{File: file}); f.declared[name] {
			if !ok {
				n.Code = "immortal" // a variable has no type yet
			}
			s.offer(name, kindOf(n.Code), n.Code, n.Doc)
		}
	}
}

func (s *Study) offerFields(r *Archetype, e *ArchetypeLit) {
	defer panic(quiet{})
	for _, f := range r.Fields {
		if !slices.ContainsFunc(e.Fields, func(given *FieldInit) bool { return given.Name == f.Name }) {
			s.offer(f.Name, "field", shown(f.Type), s.comment(f.Pos))
		}
	}
}

// kindOf returns the word that says what a declaration is.
func kindOf(code string) string {
	for _, word := range strings.Fields(code) {
		if word != "reveal" && word != "summon" && word != "distant" {
			return word
		}
	}
	return ""
}

func (s *Study) offerTypes(p *parser, pos Pos, plain bool) {
	defer panic(quiet{})
	if plain {
		for _, name := range sortedKeys(builtins) {
			if b := builtins[name]; b.kind == "type" {
				s.offer(name, "type", b.code, b.doc)
			}
		}
		for _, name := range sortedKeys(p.types) {
			s.offer(name, "type", "any type", "")
		}
	}
	// Declarations may still follow, so look at the names of the types themselves.
	f := p.prog.files[pos.File]
	for _, name := range sortedKeys(f.types) {
		if plain || !p.prog.glyphNames[f.types[name]] {
			s.offer(name, "archetype", "", "")
		}
	}
	for _, name := range sortedKeys(f.links) {
		if t := Type(p.prog.typeName(name, pos)); t != "" && (plain || !p.prog.glyphNames[t]) {
			s.offer(name, "archetype", "", "")
		}
	}
	if !plain {
		s.offer(artifact, "type", builtins[artifact].code, builtins[artifact].doc)
		s.offer(vision, "type", builtins[vision].code, builtins[vision].doc)
		s.offer(packed, "type", builtins[packed].code, builtins[packed].doc)
	}
}

func (s *Study) offerCharms(pos Pos) {
	defer panic(quiet{})
	s.offerTop(pos, true)
	for _, name := range sortedKeys(builtins) {
		if b := builtins[name]; b.kind == "charm" {
			s.offer(name[1:], "enchantment", b.code, b.doc)
		}
	}
}

// offerMembers offers what can follow after x and a dot.
func (s *Study) offerMembers(c *checker, x Expr) {
	defer func() {
		if r := recover(); r != nil {
			panic(r)
		}
		panic(quiet{})
	}()
	for _, space := range []string{"Math", "String", "console"} {
		if c.isNamespace(x, space) {
			for _, name := range sortedKeys(mathHost) {
				if space == "Math" {
					s.offer(name, "ritual", "Math."+name, "")
				}
			}
			for _, name := range sortedKeys(mathNative) {
				if space == "Math" {
					s.offer(name, "ritual", "Math."+name, "")
				}
			}
			for _, name := range sortedKeys(mathConst) {
				if space == "Math" {
					s.offer(name, "immortal", strconv.FormatFloat(mathConst[name], 'g', -1, 64), "")
				}
			}
			if space == "String" {
				s.offer("fromCharCode", "ritual", "String.fromCharCode(...codes): words", "")
			}
			if space == "console" {
				s.offer("log", "ritual", "console.log(...values)", "")
			}
			return
		}
	}
	if r := c.glyphNamed(x); r != nil {
		for _, name := range r.Names {
			s.offer(name, "value", shown(Type(r.Name))+"."+name, "")
		}
		return
	}
	var t Type
	if c.isFlow(x) {
		t = c.collect(x.(*Call), "")
	} else {
		t = c.expr(x, "")
	}
	t = t.base()
	if sp := c.spirits[t]; sp != nil {
		first := c.archetypes[string(sp.Of[0].Type)]
		if first == nil { // it has a mistake
			return
		}
		for _, f := range first.Fields {
			c.prog.try(func() {
				c.shared(sp, &Member{Name: f.Name})
				s.offer(f.Name, "field", shown(f.Type), s.comment(f.Pos))
			})
		}
		return
	}
	for i := range t.lanes() {
		s.offer("xyzw"[i:i+1], "field", "float", "")
	}
	for _, kind := range methodsOf(t) {
		for _, name := range sortedKeys(builtins) {
			if of, method, ok := strings.Cut(name, "."); ok && of == kind {
				b := builtins[name]
				s.offer(method, b.kind, b.code, b.doc)
			}
		}
	}
	if r := c.archetypes[string(t)]; r != nil && !t.isTome() {
		for _, f := range r.Fields {
			s.offer(f.Name, "field", shown(f.Type), s.comment(f.Pos))
		}
	}
}

func sortedKeys[K ~string, V any](m map[K]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, string(k))
	}
	slices.Sort(keys)
	return keys
}
