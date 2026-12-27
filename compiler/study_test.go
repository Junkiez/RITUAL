package compiler

import (
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// studied checks what must be true of every study: it says what the compiler says.
func studied(file, src string) error {
	s := Examine(file, src, nil)
	if len(s.crashes) > 0 {
		return fmt.Errorf("crashed: %v", s.crashes)
	}
	_, err := build(file, src, "", true)
	got, want := "", ""
	if len(s.Mistakes)+len(s.Alone) > 0 {
		got = append(s.Mistakes, s.Alone...)[0].Error()
	}
	if err != nil {
		want = err.Error()
	}
	if got != want {
		return fmt.Errorf("the study says %q, the compiler %q", got, want)
	}
	lines := strings.Split(strings.TrimPrefix(src, "\uFEFF"), "\n")
	for _, n := range s.Names {
		if n.Pos.Line > len(lines) || n.Pos.Col-1+n.Len > len([]rune(lines[n.Pos.Line-1])) {
			return fmt.Errorf("%v is outside of the text", n)
		}
	}
	return nil
}

func TestStudySaysTheSame(t *testing.T) {
	filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".rit") {
			t.Run(filepath.ToSlash(path), func(t *testing.T) {
				t.Parallel()
				src, _ := os.ReadFile(path)
				if err := studied(path, string(src)); err != nil {
					t.Error(err)
				}
			})
		}
		return nil
	})
	programs := append(testPrograms(t), // the archetype of a spirit has a mistake
		"archetype A { m: number v: number } archetype B { m: number, v: number } spirit S { A, B } ritual f(s: S): number { give s.v; }",
		"archetype A { v: number } archetype B { v: . } spirit S { A, B } ritual f(s: S): number { give s.v; }")
	for _, src := range programs {
		if err := studied("", src); err != nil {
			t.Errorf("%.600q: %v", src, err)
		}
	}
	seed, n := uint64(1), 8000
	if s := os.Getenv("RITUAL_SEED"); s != "" {
		fmt.Sscan(s, &seed)
		n = 100000
	}
	const workers = 4
	var all sync.WaitGroup
	for w := range workers {
		all.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(w)))
			bad := 0
			for range n / workers {
				src := damaged(r, programs)
				if err := studied("", src); err != nil {
					t.Errorf("%.600q: %v", src, err)
					if bad++; bad > 5 {
						return
					}
				}
				at := r.IntN(len(src) + 1)
				for at > 0 && at < len(src) && src[at]&0xC0 == 0x80 {
					at--
				}
				Complete("", src, at, nil) // must not crash
			}
		})
	}
	all.Wait()
}

// One wrong statement anywhere is one mistake, and not a reason for others.
func TestStudyGoesOn(t *testing.T) {
	for _, file := range []string{"../playground/programs/omens.rit", "../examples/gpt/gpt.rit", "../self/lexer.rit", "../self/walk.rit", "../playground/programs/coven.rit"} {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
		step := 1 + len(lines)/80
		for i := 0; i < len(lines); i += step {
			if !strings.HasSuffix(lines[i], ";") || strings.Contains(lines[i], "//") {
				continue
			}
			if i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "else") {
				continue // it belongs to the line before
			}
			for _, wrong := range []string{"nowhere(1);", "immortal zz = nowhere; tell(zz + 1);", "immortal zz = (1 + ;", "tell(1 2);", "immortal zz = nowhere.;"} {
				text := strings.Join(lines[:i+1], "\n") + "\n" + wrong + "\n" + strings.Join(lines[i+1:], "\n")
				s := Examine(file, text, nil)
				if len(s.Mistakes) != 1 || s.Mistakes[0].Pos.Line != i+2 {
					t.Errorf("%s, %q after line %d: %v", file, wrong, i+1, s.Mistakes)
					break
				}
			}
		}
	}
}

func TestStudyFindsSeveral(t *testing.T) {
	for src, want := range map[string]string{
		"immortal a = b;\ntell(a + 1);\nask (c) { d(); }\nimmortal e: words = 1;\ntell(e.length, f);":   "1:14 3:6 3:11 4:21 5:16",
		"ritual f() { give 1 +; }\nritual g() { tell(1 2); tell(3 4); }\ntell(x);":                      "1:22 2:21",
		"ritual f() {\n  tell(1\nritual g() { give 1; }\nimmortal x = ;":                                "3:1 4:14",
		"function f() { return 1; }\nconst x = f(); tell(y);":                                           "1:1 1:16 2:1",
		"chant (immortal x := nothing) { tell(x + 1); tell(y); }":                                       "1:22 1:51",
		"coven { immortal a = 1; b(); }\nimmortal n = coven { c(); 2; };\ntell(n);":                     "1:25 2:22",
		"archetype P { x: nope }\nmortal p = evoke P { x: 1 };\nspirit S { P, Q }":                      "1:18 3:15",
		"immortal t = \"never ends;\nimmortal u = 1;\ntell(u + w);":                                     "1:14",
		"ritual f(n): words { ask (n > q) { give \"a\"; } }\n@nope ritual g() { }\n@also ritual h() {}": "2:1 3:1",
	} {
		s := Examine("", src, nil)
		var at []string
		for _, m := range s.Mistakes {
			at = append(at, fmt.Sprintf("%d:%d", m.Pos.Line, m.Pos.Col))
		}
		if got := strings.Join(at, " "); got != want {
			t.Errorf("%s:\ngot %s, want %s: %v", src, got, want, s.Mistakes)
		}
	}
}

const studySrc = `// A soul with a name.
archetype Soul {
  name: words,
  age, // in years
}
glyph Moon { New, Full }
spirit Being { Soul, Ghost }
archetype Ghost { name: words }
immortal souls = [evoke Soul { name: "Ada", age: 36 }];
// Adds years.
// Twice.
@relic
ritual older(s: Soul, years): Soul {
  immortal sum = s.age + years;
  give evoke Soul { name: s.name, age: sum };
}
ritual first<T>(list: T[]): T { immortal one = list[0]; give one; }
immortal old = older(first(souls), 2);
mortal moon = Moon.Full;
chant (immortal i, soul := souls.filter(x => x.age > 1)) tell(i, soul.name.length, ` + "`${old.age}`" + `);
ritual is(b: Being) { divine (b) { Soul s => tell(s.age); Ghost => { } } }
`

func TestStudyNames(t *testing.T) {
	s := Examine("", studySrc, nil)
	if len(s.Mistakes) > 0 {
		t.Fatal(s.Mistakes)
	}
	for _, tt := range []struct{ at, code, doc, def string }{
		{"Soul { name: \"Ada", "archetype Soul {\n  name: words,\n  age: number\n}", "A soul with a name.", "2:11"},
		{"age: 36", "age: number", "in years", "4:3"},
		{"older(first", "ritual older(s: Soul, years: number): Soul", "Adds years.\nTwice.", "13:8"},
		{"older(s", "ritual older(s: Soul, years: number): Soul", "Adds years.\nTwice.", "13:8"},
		{"years;", "years: number", "", "13:23"},
		{"sum }", "immortal sum: number", "", "14:12"},
		{"first(souls)", "ritual first<T>(list: T[]): T", "", "17:8"},
		{"one;", "immortal one: Soul", "", "17:42"},
		{"souls)", "immortal souls: Soul[]", "", "9:10"},
		{"Moon.Full", "glyph Moon {\n  New,\n  Full\n}", "", "6:7"},
		{"Full;", "Moon.Full", "", "6:19"},
		{"filter", "filter(x => ...)", "Keeps those for which this is yes.", "0:0"},
		{"x.age", "immortal x: Soul", "", "20:41"},
		{"soul.name", "immortal soul: Soul", "", "20:20"},
		{"length", "length: number", "How many characters there are.", "0:0"},
		{"old.age", "immortal old: Soul", "", "18:10"},
		{"age}", "age: number", "in years", "4:3"},
		{"tell(i", "ritual tell(...values)", "Prints values. An archetype is printed as TOML.", "0:0"},
		{"Being)", "spirit Being {\n  Soul,\n  Ghost\n}", "", "7:8"},
		{"Ghost =>", "archetype Ghost {\n  name: words\n}", "", "8:11"},
		{"relic", "@relic(advice: words)", "Warns everyone who still uses the ritual, and says what to do instead. The advice may be left out.", "0:0"},
	} {
		n := nameAt(s, studySrc, strings.LastIndex(studySrc, tt.at))
		if n == nil {
			t.Errorf("%s: nothing is known", tt.at)
		} else if def := fmt.Sprintf("%d:%d", n.Def.Line, n.Def.Col); n.Code != tt.code || n.Doc != tt.doc || def != tt.def {
			t.Errorf("%s: got %q, %q, %s", tt.at, n.Code, n.Doc, def)
		}
	}
	var outline []string
	for _, sym := range s.Outline {
		outline = append(outline, fmt.Sprintf("%s %s %d-%d %d", sym.Kind, sym.Name, sym.Start.Line, sym.End.Line, len(sym.Inside)))
	}
	want := "archetype Soul 2-5 2; glyph Moon 6-6 2; spirit Being 7-7 0; archetype Ghost 8-8 1; immortal souls 9-9 0; ritual older 12-16 0; ritual first 17-17 0; immortal old 18-18 0; mortal moon 19-19 0; ritual is 21-21 0"
	if got := strings.Join(outline, "; "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if len(s.Warnings) != 1 || s.Warnings[0].Pos.Line != 18 {
		t.Errorf("warnings: %v", s.Warnings)
	}
}

func nameAt(s *Study, src string, at int) *Name {
	before := src[:at]
	line, col := 1+strings.Count(before, "\n"), 1+len([]rune(before[strings.LastIndexByte(before, '\n')+1:]))
	for _, n := range s.Names {
		if n.Pos.Line == line && n.Pos.Col == col {
			return &n
		}
	}
	return nil
}

func TestStudyOffers(t *testing.T) {
	for _, tt := range []struct{ src, some, none string }{
		{"tell(souls[0].|);", "name age", "push tell"},
		{"souls[0].|\ntell(1);", "name age", "tell"},
		{"tell(souls.|", "push map filter length", "join name"},
		{"ask (old.|", "name age", "tell"},
		{"immortal q = [\"a\"].|;", "join push", "row"},
		{"tell(\"a\".|)", "split length", "push"},
		{"tell(old.na|me)", "name age", ""},
		{"tell(souls.map(x => x.|))", "name age", "push"},
		{"tell(souls.map(x => x.name).|)", "join", "age"},
		{"moon = Moon.|", "New Full", "length"},
		{"tell(Math.|)", "sqrt PI atan2", "tell"},
		{"|", "souls old older first moon ask immortal tell softmax rotate layerNorm", "name Full x relic number"},
		{"ritual z(a, b: Soul) { immortal c = 1; ask (a) { mortal d = 2; tell(|) } }", "a b c d souls", "i soul"},
		{"immortal z: |", "Soul Moon Being number words tome", "souls tell"},
		{"ritual z(a: |) { }", "Soul number", "souls"},
		{"immortal z = evoke |", "Soul Ghost artifact", "Moon number"},
		{"immortal z = evoke Soul { | }", "name age", "tell"},
		{"immortal z = evoke Soul { name: \"a\", | }", "age", "name"},
		{"@| ritual z() { }", "retry timeout relic", "older"},
		{"ritual z(b: Being) { ask (b is |) tell(1); }", "Soul Ghost", "Moon"},
		{"ritual z(b: Being) { tell(b.|); }", "name", "age"},
		{"tell(`${old.|}`)", "name age", ""},
		{"immortal d: tome<words, number> = {}; d.|", "has keys length", "values2 push"},
		{"immortal m = matrix[2, 3]; m.|", "rows map row", "push"},
		{"tell(float3(1).|)", "x y z", "w push"},
		{"immortal m = scaling(float3(1)); m.|", "row copy", "fill x"},
		{"immortal z: float|", "float2 float3 float4 float4x4", "tell"},
		{"tell(nowhere.|)", "", "name"},
		{"// old.|", "", "name tell"},
		{"tell(\"old.|\")", "", "name tell"},
		{"ritual z() { tell(old.|", "name", ""},
	} {
		text := studySrc + tt.src
		at := strings.LastIndexByte(text, '|')
		got := map[string]bool{}
		for _, o := range Complete("", text[:at]+text[at+1:], at, nil) {
			got[o.Name] = true
		}
		for _, name := range strings.Fields(tt.some) {
			if !got[name] {
				t.Errorf("%s: %s is missing in %v", tt.src, name, sortedKeys(got))
			}
		}
		for _, name := range strings.Fields(tt.none) {
			if got[name] {
				t.Errorf("%s: %s does not fit", tt.src, name)
			}
		}
	}
}

// What is told about built-in names has to exist.
func TestBuiltinsExist(t *testing.T) {
	values := map[string]string{"list": "[yes]", "words[]": `["a"]`, "numbers": "[1]", "vector": "floats([1])", "words": `"a"`, "grid": "matrix[2, 2]", "tome": "d", "float4x4": "scaling(float3(1))", "vision": "vision(2, 2)"}
	for _, name := range sortedKeys(builtins) {
		var src string
		of, method, isMethod := strings.Cut(name, ".")
		switch b := builtins[name]; {
		case isMethod && b.kind == "field":
			src = "tell(" + values[of] + "." + method + ")"
		case isMethod:
			src = values[of] + "." + method + "()"
		case b.kind == "ritual":
			src = name + "()"
		case b.kind == "charm":
			src = name + "(1) ritual f() falters words { }"
			if name == "@gpu" {
				src = "@gpu chant (immortal i := range(1)) { }"
			}
		default:
			continue
		}
		_, err := Compile("immortal d: tome<words, number> = {};\n" + src)
		if err != nil && (strings.Contains(err.Error(), "no ritual is named") || strings.Contains(err.Error(), "has no") || strings.Contains(err.Error(), "no enchantment")) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestStudyFiles(t *testing.T) {
	texts := map[string]string{
		"net.rit":   "// How deep.\nreveal immortal depth = 2;\nreveal archetype Net { size }\nritual hidden() { }\nreveal ritual grow(n: Net) { n.size++; }",
		"wrong.rit": "reveal ritual bad() { give nowhere; }",
	}
	read := func(path string) ([]byte, error) {
		if s, ok := texts[filepath.Base(path)]; ok {
			return []byte(s), nil
		}
		return nil, os.ErrNotExist
	}
	src := "summon { depth, Net as Mesh, grow } from \"./net.rit\"\nimmortal m = evoke Mesh { size: depth };\ngrow(m);"
	s := Examine("main.rit", src, read)
	if len(s.Mistakes) > 0 {
		t.Fatal(s.Mistakes)
	}
	for at, want := range map[string]string{
		"depth }":       "immortal depth: number|How deep.|net.rit|2:17",
		"depth, ":       "immortal depth: number|How deep.|net.rit|2:17",
		"Mesh {":        "archetype Net {\n  size: number\n}||net.rit|3:18",
		"grow(m)":       "reveal ritual grow(n: Net)||net.rit|5:15",
		"\"./net.rit\"": "|How deep.|net.rit|1:1",
	} {
		n := nameAt(s, src, strings.Index(src, at))
		if n == nil {
			t.Errorf("%s: nothing is known", at)
			continue
		}
		got := fmt.Sprintf("%s|%s|%s|%d:%d", n.Code, n.Doc, n.File, n.Def.Line, n.Def.Col)
		if strings.HasPrefix(at, "\"") {
			want = strings.Replace(want, "How deep.", n.Doc, 1)
		}
		if strings.Replace(got, "reveal ", "", 1) != strings.Replace(want, "reveal ", "", 1) {
			t.Errorf("%s: got %s, want %s", at, got, want)
		}
	}
	offers := map[string]bool{}
	for _, o := range Complete("main.rit", "summon {  } from \"./net.rit\"", 9, read) {
		offers[o.Name] = true
	}
	if !offers["depth"] || !offers["Net"] || !offers["grow"] || offers["hidden"] {
		t.Errorf("offers: %v", offers)
	}
	s = Examine("main.rit", "summon { bad } from \"./wrong.rit\"\ntell(1);", read)
	if len(s.Mistakes) != 1 || s.Mistakes[0].File != "wrong.rit" {
		t.Errorf("%v", s.Mistakes)
	}
	s = Examine("main.rit", "summon { depth } from \"./gone.rit\"\ntell(depth + 1);", read)
	if len(s.Mistakes) != 1 {
		t.Errorf("%v", s.Mistakes)
	}
}
