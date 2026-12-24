package compiler

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	goparser "go/parser"
	gotoken "go/token"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"ritual/host"
)

// shower prints a tree like self/show.rit does.
type shower struct{ strings.Builder }

func (o *shower) put(s string)  { o.WriteString(" " + s) }
func (o *shower) word(s string) { o.put(itoa(len(utf16.Encode([]rune(s)))) + ":" + s) }
func (o *shower) place(p Pos)   { o.put(fmt.Sprintf("%d:%d:%d", p.File, p.Line, p.Col)) }
func (o *shower) open(s string) { o.put("(" + s) }
func (o *shower) close()        { o.WriteString(")") }
func (o *shower) int(ns ...int) { o.put(strings.Trim(fmt.Sprint(ns), "[]")) }
func (o *shower) node(s string, p Pos) {
	o.open(s)
	o.place(p)
}

func (o *shower) flag(b bool) {
	if b {
		o.put("yes")
	} else {
		o.put("no")
	}
}

func (o *shower) words(all []string) {
	o.open("words")
	for _, s := range all {
		o.word(s)
	}
	o.close()
}

func (o *shower) params(all []Param) {
	o.open("params")
	for _, p := range all {
		o.word(p.Name)
		o.word(string(p.Type))
		o.place(p.Pos)
	}
	o.close()
}

func (o *shower) exprs(all []Expr) {
	o.open("list")
	for _, e := range all {
		o.expr(e)
	}
	o.close()
}

func (o *shower) stmts(all []Stmt) {
	o.open("body")
	for _, s := range all {
		o.stmt(s)
	}
	o.close()
}

func (o *shower) decl(d *Declarator) {
	if d == nil {
		o.put("-")
		return
	}
	o.node("decl", d.Pos)
	o.word(d.Name)
	o.word(string(d.Type))
	o.expr(d.Init)
	o.close()
}

// jsNumber writes a number like JavaScript.
func jsNumber(x float64) string {
	switch a := math.Abs(x); {
	case x == 0:
		return "0"
	case math.IsInf(x, 0):
		return strings.Replace(strconv.FormatFloat(x, 'g', -1, 64), "Inf", "Infinity", 1)[btoi(x > 0):]
	case a >= 1e21 || a < 1e-6:
		return strings.NewReplacer("e+0", "e+", "e-0", "e-").Replace(strconv.FormatFloat(x, 'e', -1, 64))
	}
	return strconv.FormatFloat(x, 'f', -1, 64)
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (o *shower) expr(e Expr) {
	if e == nil {
		o.put("-")
		return
	}
	o.node(strings.TrimPrefix(fmt.Sprintf("%T", e), "*compiler."), e.position())
	switch x := e.(type) {
	case *NumLit:
		o.put(jsNumber(x.Val))
	case *StrLit:
		o.put(itoa(len(x.Val)) + ":" + string(utf16.Decode(x.Val)))
	case *BoolLit:
		o.flag(x.Val)
	case *VoidLit:
	case *TemplateLit:
		o.exprs(x.Parts)
	case *ArrayLit:
		o.exprs(x.Elems)
	case *ArchetypeLit:
		o.word(x.Name)
		for _, f := range x.Fields {
			o.word(f.Name)
			o.place(f.Pos)
			o.expr(f.Value)
		}
	case *Ident:
		o.word(x.Name)
	case *Unary:
		o.put(x.Op)
		o.expr(x.X)
	case *Binary:
		o.put(x.Op)
		o.expr(x.L)
		o.expr(x.R)
	case *Logical:
		o.put(x.Op)
		o.expr(x.L)
		o.expr(x.R)
	case *Ternary:
		o.expr(x.Cond)
		o.expr(x.Then)
		o.expr(x.Else)
	case *Assign:
		o.word(x.Op)
		o.expr(x.Target)
		o.expr(x.Value)
	case *Update:
		o.put(x.Op)
		o.flag(x.Prefix)
		o.expr(x.Target)
	case *Call:
		o.flag(x.Piped)
		o.expr(x.Callee)
		o.exprs(x.Args)
	case *Member:
		o.word(x.Name)
		o.int(x.Rune, x.Field)
		o.expr(x.X)
	case *Index:
		o.expr(x.X)
		o.expr(x.I)
		o.exprs(x.More)
	case *Is:
		o.word(x.Name)
		o.expr(x.X)
	case *Lambda:
		for _, d := range x.Params {
			o.decl(d)
		}
		o.expr(x.Body)
		o.int(len(x.toks))
	case *Pass:
		o.word(x.Fn.Name)
		o.word(x.Fn.charm)
		o.put(strings.Join(strings.Fields(strings.Trim(fmt.Sprint(x.Args), "[]")), ","))
	case *Salvage:
		o.expr(x.X)
		o.expr(x.Else)
		o.decl(x.Why)
		o.flag(x.Stmt)
		if x.Body != nil {
			o.stmts(x.Body.Body)
		}
	case *Coven:
		o.flag(x.Clash)
		o.flag(x.First)
		o.expr(x.Limit)
		o.decl(x.Loop)
		o.flag(x.LoopConst)
		o.expr(x.Over)
		o.flag(x.Stmt)
		for _, a := range x.Arms {
			o.decl(a.Decl)
			o.flag(a.Const)
			o.ritual(a.Fn)
		}
	case *CharmArg:
		o.expr(x.X)
	default:
		panic(fmt.Sprintf("unexpected %T", e))
	}
	o.close()
}

func (o *shower) stmt(s Stmt) {
	if s == nil {
		o.put("-")
		return
	}
	name := strings.TrimPrefix(fmt.Sprintf("%T", s), "*compiler.")
	switch x := s.(type) {
	case *VarDecl:
		o.open(name)
		o.flag(x.Const)
		for _, d := range x.Decls {
			o.decl(d)
		}
	case *ExprStmt:
		o.open(name)
		o.expr(x.X)
	case *Block:
		o.open(name)
		o.stmts(x.Body)
	case *If:
		o.open(name)
		o.expr(x.Cond)
		o.stmt(x.Then)
		o.stmt(x.Else)
		if d := x.Divine; d != nil {
			o.node("divine", d.Pos)
			o.expr(d.X)
			o.params(d.Kinds)
			o.exprs(d.Values)
			o.flag(d.Void)
			o.flag(d.last != nil)
			o.close()
		}
	case *While:
		o.open(name)
		o.expr(x.Cond)
		o.stmt(x.Body)
	case *DoWhile:
		o.open(name)
		o.stmt(x.Body)
		o.expr(x.Cond)
	case *For:
		o.open(name)
		o.stmt(x.Init)
		o.expr(x.Cond)
		o.expr(x.Post)
		o.stmt(x.Body)
	case *ForOf:
		o.open(name)
		o.decl(x.Index)
		o.decl(x.Decl)
		o.flag(x.Cons)
		o.expr(x.X)
		o.stmt(x.Body)
	case *Return:
		o.node(name, x.Pos)
		o.expr(x.X)
	case *Doom:
		o.open(name)
		o.expr(x.X)
	case *Falter:
		o.node(name, x.Pos)
		o.expr(x.X)
	case *Bury:
		o.node(name, x.Pos)
		o.stmt(x.Body)
	case *Curse:
		o.open(name)
		o.expr(x.Cond)
	case *Branch:
		o.node(name, x.Pos)
		o.flag(x.Continue)
	default:
		panic(fmt.Sprintf("unexpected %T", s))
	}
	o.close()
}

func (o *shower) ritual(f *Func) {
	o.node("Func", f.Pos)
	o.word(f.Name)
	o.params(f.Params)
	o.word(string(f.Result))
	o.flag(f.Exported)
	o.flag(f.Declared)
	o.word(f.From)
	o.word(string(f.Falters))
	o.flag(f.Distant)
	o.flag(f.waits)
	o.flag(f.explicitResult)
	if f.relic != nil {
		o.word(*f.relic)
	}
	if f.inner != nil {
		o.word(f.inner.Name + " " + f.inner.charm)
	}
	if f.charmPos != nil {
		o.place(*f.charmPos)
	}
	o.flag(f.hidden)
	o.word(f.charm)
	o.word(f.op)
	o.word(f.kind)
	for _, c := range f.charms {
		o.word(c.name)
		o.place(c.pos)
		o.exprs(c.args)
	}
	o.stmts(f.Body)
	o.close()
}

func sortedKeys[K ~string, V any](m map[K]V) []string {
	var out []string
	for k := range m {
		out = append(out, string(k))
	}
	slices.Sort(out)
	return out
}

func (o *shower) program(p *Program) {
	for _, r := range p.Runes {
		o.open("runes")
		o.word(r.Name)
		o.words(r.Names)
		o.close()
	}
	for _, r := range p.Archetypes {
		o.node("archetype", r.Pos)
		o.word(r.Name)
		o.params(r.Fields)
		o.close()
	}
	for _, s := range p.Spirits {
		o.node("spirit", s.Pos)
		o.word(s.Name)
		o.params(s.Of)
		o.close()
	}
	for _, f := range p.Funcs {
		o.ritual(f)
	}
	o.ritual(p.Main)
	o.int(len(p.Curses))
	o.words(sortedKeys(p.Enchantments))
	o.words(sortedKeys(p.Wards))
	o.words(sortedKeys(p.runeNames))
	for _, k := range sortedKeys(p.templates) {
		o.word(k)
		for _, t := range p.templates[k] {
			o.words(t.names)
			o.flag(t.ready)
			o.ritual(t.sketch)
		}
	}
	for _, f := range p.files {
		o.open("file")
		o.word(filepath.ToSlash(f.path))
		for _, k := range sortedKeys(f.types) {
			o.word(k)
			o.word(string(f.types[k]))
		}
		for _, k := range sortedKeys(f.declared) {
			o.word(k)
			o.flag(f.declared[k])
		}
		for _, k := range sortedKeys(f.links) {
			o.word(k)
			o.word(f.links[k].name)
			o.int(f.links[k].file)
		}
		o.close()
	}
}

type selfFile struct{ Path, Text string }

// compareTrees parses a program with both compilers. The first file is the main one.
func compareTrees(p *host.Program, files []selfFile, ready bool) error {
	want := ""
	func() {
		prog := newProgram()
		defer func() {
			if r := recover(); r != nil {
				e, ok := r.(*Error)
				if !ok {
					panic(r)
				}
				want = fmt.Sprintf("falter %d:%d:%d %s", e.Pos.File, e.Pos.Line, e.Pos.Col, filepath.ToSlash(e.Msg))
			}
		}()
		prog.parseFiles(filepath.FromSlash(files[0].Path), files[0].Text)
		prog.weave()
		if ready {
			(&checker{prog: prog}).readyMade("")
		}
		var o shower
		o.program(prog)
		want = o.String()
	}()
	var given []any
	for _, f := range files {
		given = append(given, map[string]any{"path": f.Path, "text": f.Text})
	}
	text := ""
	if ready {
		text = readySource
	}
	res, err := p.Call(context.Background(), "show", given, text)
	got, _ := res.(string)
	var f *host.Falter
	if errors.As(err, &f) {
		got = "falter " + strings.ReplaceAll(f.Reason.(string), "\\", "/")
		want = strings.ReplaceAll(want, "\\", "/")
	} else if err != nil {
		return err
	}
	if want != got {
		at := 0
		for at < len(got) && at < len(want) && got[at] == want[at] {
			at++
		}
		from := max(0, at-120)
		return fmt.Errorf("after %d bytes\ngot  …%.300s\nwant …%.300s", at, got[min(from, len(got)):], want[min(from, len(want)):])
	}
	return nil
}

// testPrograms returns all texts in the tests of this folder: nearly every feature and
// mistake is in one of them.
func testPrograms(t *testing.T) []string {
	files, _ := filepath.Glob("*_test.go")
	seen := map[string]bool{}
	var out []string
	for _, file := range files {
		tree, err := goparser.ParseFile(gotoken.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(n ast.Node) bool {
			if l, ok := n.(*ast.BasicLit); ok && l.Kind == gotoken.STRING {
				if s, err := strconv.Unquote(l.Value); err == nil && len(s) > 3 && !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
			return true
		})
	}
	if len(out) < 1000 {
		t.Fatalf("only %d texts", len(out))
	}
	return out
}

func TestSelfParser(t *testing.T) {
	p := loadSelf(t, "../self/show.rit")
	bad := 0
	check := func(name string, files []selfFile, ready bool) {
		if err := compareTrees(p, files, ready); err != nil {
			t.Errorf("%s: %v", name, err)
			if bad++; bad > 8 {
				t.FailNow()
			}
		}
	}
	check("ready.rit", []selfFile{{"", "tell(1);"}}, true)
	programs := testPrograms(t)
	for path, src := range ritualFiles(t) {
		programs = append(programs, src)
		path = filepath.ToSlash(path)
		files := []selfFile{{path, src}} // with all that are near it
		near, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.rit"))
		for _, other := range near {
			text, err := os.ReadFile(other)
			if err != nil {
				t.Fatal(err)
			}
			if other = filepath.ToSlash(other); other != path {
				files = append(files, selfFile{other, string(text)})
			}
		}
		check(path, files, false)
	}
	r := rand.New(rand.NewPCG(3, 4))
	for _, src := range programs {
		check(fmt.Sprintf("%.200q", src), []selfFile{{"", src}}, false)
	}
	// The same with a token missing, doubled, or replaced by one from elsewhere.
	pieces := func(src string) (out []string) {
		word := ""
		for _, c := range src {
			if isIdentStart(c) || c >= '0' && c <= '9' {
				word += string(c)
				continue
			}
			if word != "" {
				out, word = append(out, word), ""
			}
			out = append(out, string(c))
		}
		return append(out, word)
	}
	for range 6000 {
		src := programs[r.IntN(len(programs))]
		if len(src) > 3000 {
			continue
		}
		parts := pieces(src)
		at := r.IntN(len(parts))
		switch r.IntN(3) {
		case 0:
			parts[at] = ""
		case 1:
			parts[at] += " " + parts[at]
		default:
			from := pieces(programs[r.IntN(len(programs))])
			parts[at] = " " + from[r.IntN(len(from))] + " "
		}
		check("broken", []selfFile{{"", strings.Join(parts, "")}}, false)
	}
}
