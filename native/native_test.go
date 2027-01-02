//go:build llvm22 || packed

package native

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"ritual/compiler"
	"ritual/host"
	"ritual/realm"
)

// inHost runs a program as "ritual run" does: what it says, and its error.
func inHost(t *testing.T, wasm []byte, funcs map[string]any) (string, string) {
	t.Helper()
	var out bytes.Buffer
	p, err := host.Load(context.Background(), wasm, host.Options{Stdout: &out, Funcs: funcs})
	if err != nil {
		return out.String(), err.Error()
	}
	p.Close()
	return out.String(), ""
}

// natively does the same with a program for the processor.
func natively(t *testing.T, wasm []byte, opts Options, args ...string) (string, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "program.exe")
	if err := Build(wasm, exe, opts); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	var out, bad bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &bad
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		t.Fatalf("%v\n%s", err, bad.String())
	}
	if (err != nil) != (bad.Len() > 0) {
		t.Errorf("it ends with %v, but says %q", err, bad.String())
	}
	return out.String(), strings.TrimSpace(bad.String())
}

func same(t *testing.T, wasm []byte, opts Options) string {
	t.Helper()
	want, wantErr := inHost(t, wasm, nil)
	got, gotErr := natively(t, wasm, opts)
	compare(t, got, gotErr, want, wantErr)
	return got
}

func compare(t *testing.T, got, gotErr, want, wantErr string) {
	t.Helper()
	if gotErr != wantErr {
		t.Errorf("the error is %q instead of %q", gotErr, wantErr)
	}
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := range max(len(a), len(b)) {
		if i >= len(a) || i >= len(b) || a[i] != b[i] {
			t.Fatalf("line %d of %d and %d differs:\n  native: %q\n  host:   %q", i+1, len(a), len(b), a[min(i, len(a)-1)], b[min(i, len(b)-1)])
		}
	}
}

// Values as words, and JSON in both directions.
func TestValues(t *testing.T) {
	for _, name := range []string{"words", "json", "numbers", "mirror", "tensors"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wasm, _, err := compiler.CompileFile("testdata/" + name + ".rit")
			if err != nil {
				t.Fatal(err)
			}
			if out := same(t, wasm, Options{eager: true}); strings.Count(out, "\n") < 7 {
				t.Error("it says too little")
			}
		})
	}
}

// The sample of host/formats_test.go, and texts that are close to some limit.
const tomlSample = `# A comment
title = "TOML \u00e9 \U0001F608 \t\"x\"" # another
a.b."c d".'e.f' = 1_000
hex = 0xDEAD_beef
oct = 0o17
bin = 0b1_01
neg = -17
flt = [ 1.5, -0.0, 6.02e+2_3, inf, -inf, nan, # inside
  1e999, ]
yes = true
no = false
when = [1979-05-27T07:32:00.999-07:00, 1979-05-27 07:32:00Z, 1979-05-27, 07:32:00, 07:32]
multi = """
one \
   two
"quoted" ""three"""""
raw = '''
C:\no "escapes" 'here' '''
lit = 'a\b'
inline = { x = 1, y.z = [ { q = "}" }, {} ],
  last = "\e\x41", }

[table]
k = "v"
[table.sub.deep]
k = 1
[table.sub]
"" = "empty"

[[list]]
n = 1
[[list.inner]]
m = 2
[list.inner.t]
z = 3
[[list]]
n = 2
[[list.inner]]
[after]
fruit.apple.color = "red"
[after.fruit.apple.texture]
smooth = true
`

var tomlTexts = []string{"", "\ufeffv = 1", "\ufeff\ufeffv = 1", "v = 1\r\n", "v = 1\r", "v = 1\x00", "v = 1 # \x7f", "v", "v =", "v = 1 2", "= 1", "'' = 1", "v = +1_0", "v = 01", "v = 1_", "v = 1__0",
	"v = _1", "v = 1.", "v = .5", "v = 1.5e", "v = 1e+5", "v = 1_0.2_5e1_0", "v = 0x", "v = 0xG", "v = 0XFF", "v = -0x1", "v = 0b102", "v = 0o8", "v = 0xFFFFFFFFFFFFFFFFFFFF", "v = nan", "v = -nan", "v = +inf", "v = -true",
	"v = True", "v = -0", "v = 9007199254740993", "v = 1979-13-01", "v = 1979-12-32", "v = 1979-05-27T24:00", "v = 1979-05-27T23:59:60", "v = 1979-05-27t01:02:03.", "v = 1979-05-27 x", "v = 1979-05-27T01:02+25:00",
	"v = 1979-05-27T01:02:61", "v = 23:59:60.123456", "v = 24:00", "v = 7:32", "v = 1979-05-27T01:02z", "v = '''''a'''''", "v = ''''''", "v = ''''x''''", "v = \"\"\"\"\"\"\"", "v = 'a\nb'", "v = \"\\q\"", "v = \"\\",
	"v = \"\\uD800\"", "v = \"\\u12\"", "v = \"\\U00110000\"", "v = \"\\UFFFFFFFF\"", "v = \"\\xé1\"", "v = \"\"\"\\  \n\n  a \\ b\"\"\"", "v = \"\"\"\\", "v = [1, 2,, 3]", "v = [1 2]", "v = [", "v = [1,", "v = {a = 1", "v = {a = 1, a = 2}",
	"v = {a = 1, a.b = 2}", "v = {a.b = 1, a.c = 2}\nv.a.d = 3", "v = [1]\n[[v]]", "[v]\n[v]", "[v.a]\n[v]\n[v]", "[[v]]\nc='Red'\nat=[1,2,3]\nok=true\n[v]", "[v]\n[[v]]", "[v]]", "[[v]", "[ v . a ]\n", "[v\n]", "[]", "[v.]", "v.v = 1\nv = 2",
	"v.a = 1\n[v]", "v.a = 1\n[v.b]", "[v.b]\nx = 1\n[v]\nb.y = 2", "v = 1\nv.a = 1", "\"v\" = 1", "\"\"\"v\"\"\" = 1", "'v' = 'x'", "\"\\u0076\" = 7", "v = 1 v = 2", "v = [[1, 2], [3, 4]]", "v = [[1, 2], [3]]", "v = [1, 2.5]", "v = [1, [2]]",
	"[[v]]\nc = 'Red'\nat = [1, 2, 3]\nok = true\n[[v]]\nc = 'Blue'", "[[v]]\nc = 'Green'\nat = [1, 2]", "v = [{c = 'Green', at = [nan, inf, 3], ok = false}]", "v = 1\n" + strings.Repeat("\n", 40) + "!", "é = 1", "v = é", "v = 1\f", "v\t=\t1\t#é",
	"v = " + strings.Repeat("[", 999) + strings.Repeat("]", 999), "v = " + strings.Repeat("[", 1000) + strings.Repeat("]", 1000), "v" + strings.Repeat(".v", 999) + " = 1", "v" + strings.Repeat(".v", 1000) + " = 1",
	"[v" + strings.Repeat(".v", 999) + "]", "v = '" + strings.Repeat("long ", 5000) + "'"}

const csvSample = "name,note,n\n\"Mira\",\"says \"\"hi\"\", twice\",3\r\nTom,\"two\nlines\",\n,,\n\n\"\"\nlast,é,😈"

var csvTexts = []string{"", "\n", "\ufeff1,2\n3,4", "1,2\n3", "1,2\r\n3,4\r\n", "1,2\r3", "a\"b", "\"a\"b", "\"a", "\"\"\"\"", "1,", ",", "n;c;ok;b;f\n1.5;Red;TRUE;255;0.1\nNaN;Green;False;0;-Infinity", "n;c;ok;b;f\n1;Blue;true;1;1", "n;c;ok;b;f\n1;Red;yes;1;1",
	"n;c;ok;b;f\n1;Red;true;256;1", "n;c;ok;b;f\n ;Red;true;1;1", "n;c;ok;b;f\n0x10; Red;true;1;1", "n;c;ok;b\n", "n;n;c;ok;b;f", "f;b;ok;c;n;more\n1;2;true;Red;3;x", "f;b;ok;c;n\n1;2;true;Red", "name,note,n", "n,name,note\n1,\" a\",\"b \"", "1,2.5", "1, 2 ,3", "1,x",
	"70000,1e-9\n0.1,-0", "true:false\nFALSE", "true:maybe", "\ud7ff,\x00,\x7f", "a\tb,c|d,e;f", "\"\ufeff\"", "\"\n\n\"x", "\"1\n\n\",2\n3,x"}

// mutate damages a text a little, mostly with characters that mean something.
func mutate(r *rand.Rand, s, alphabet string) string {
	runes, extra := []rune(s), []rune(alphabet)
	for range 1 + r.IntN(3) {
		if len(runes) == 0 {
			break
		}
		at := r.IntN(len(runes))
		switch r.IntN(4) {
		case 0:
			runes = slices.Delete(runes, at, at+1)
		case 1:
			runes[at] = extra[r.IntN(len(extra))]
		case 2:
			runes = slices.Insert(runes, at, extra[r.IntN(len(extra))])
		case 3: // repeat a part
			runes = slices.Insert(runes, at, slices.Clone(runes[at:min(len(runes), at+r.IntN(30))])...)
		}
	}
	return string(runes)
}

// TOML and CSV, as they should be and damaged.
func TestFormats(t *testing.T) {
	t.Parallel()
	seed := uint64(time.Now().UnixNano())
	r := rand.New(rand.NewPCG(seed, 1))
	tomls, values, csvs := []string{tomlSample}, slices.Clone(tomlTexts), append([]string{csvSample}, csvTexts...)
	for range 1500 {
		tomls = append(tomls, mutate(r, tomlSample, "[]{}=.,\"'\\#\n\r\t _-+:019aexuTZ\x00é\ufeff"))
		csvs = append(csvs, mutate(r, csvSample, "\",;\n\r :\t09é\x00\ufeff"))
	}
	for range 3000 {
		if s := tomlTexts[r.IntN(len(tomlTexts))]; s != "" && len(s) < 500 {
			values = append(values, mutate(r, s, "[]{}=.,\"'\\#\n\r\t _-+:019aexuTZ"))
		}
		if s := csvTexts[r.IntN(len(csvTexts))]; s != "" {
			csvs = append(csvs, mutate(r, s, "\",;\n\r :\t09tTx"))
		}
	}
	dir := t.TempDir()
	for name, texts := range map[string][]string{"toml.json": tomls, "values.json": values, "csv.json": csvs} {
		data, _ := json.Marshal(texts) // cannot fail for words
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wasm, _, err := compiler.CompileFile("testdata/formats.rit")
	if err != nil {
		t.Fatal(err)
	}
	files, err := realm.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := inHost(t, wasm, realm.FileRituals(files))
	got, gotErr := natively(t, wasm, Options{}, "-files", dir)
	compare(t, got, gotErr, want, wantErr)
	if t.Failed() {
		t.Log("seed", seed)
	}
	if !strings.Contains(want, "smooth = true") || !strings.Contains(want, "two\nlines") || wantErr != "" {
		t.Errorf("not even the samples work: %s", wantErr)
	}
}

// folder makes one with files of all kinds, and a link that leads out of it.
func folder(t *testing.T) string {
	t.Helper()
	top := t.TempDir()
	in, out := filepath.Join(top, "in"), filepath.Join(top, "out")
	if err := errors.Join(os.MkdirAll(filepath.Join(in, "sub"), 0o755), os.Mkdir(out, 0o755)); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"a.txt": "hello\nthere", "sub/b.txt": "b", "latin.txt": "caf\xe9", "empty.txt": "", "half.txt": "\xed\xa0\xbd",
		"bom.txt": "\ufeffbom", "pic.JPG": "jpg", "Привіт ☕.txt": "hi", "large.bin": string(make([]byte, realm.MaxFile+1)), "../out/secret.txt": "secret"} {
		if err := os.WriteFile(filepath.Join(in, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(in, "link")
	err := os.Symlink(out, link)
	if err != nil && runtime.GOOS == "windows" { // a junction, which everybody may make
		var said []byte
		if said, err = exec.Command("cmd", "/c", "mklink", "/J", link, out).CombinedOutput(); err != nil {
			t.Log(string(said))
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// contents returns all files of a folder.
func contents(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		name, _ := filepath.Rel(dir, path)
		out[name] = "" // also folders and links
		if err == nil && d.Type().IsRegular() {
			var data []byte
			data, err = os.ReadFile(path)
			out[name] = string(data)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFiles(t *testing.T) {
	for _, tt := range []struct {
		name     string
		readOnly bool
	}{{"files", false}, {"files", true}, {"bytes", false}} {
		t.Run(fmt.Sprint(tt.name, " ", tt.readOnly), func(t *testing.T) {
			t.Parallel()
			wasm, _, err := compiler.CompileFile("testdata/" + tt.name + ".rit")
			if err != nil {
				t.Fatal(err)
			}
			one, two := folder(t), folder(t)
			files, err := realm.Dir(two)
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-files", one}
			if tt.readOnly {
				files, args = realm.ReadOnly(files), append(args, "-readonly")
			}
			want, wantErr := inHost(t, wasm, realm.FileRituals(files))
			got, gotErr := natively(t, wasm, Options{eager: true}, args...)
			if tt.name == "bytes" { // it does several things at once, in any order
				sorted := func(s string) string {
					lines := strings.Split(s, "\n")
					slices.Sort(lines)
					return strings.Join(lines, "\n")
				}
				want, got = sorted(want), sorted(got)
			}
			compare(t, got, gotErr, want, wantErr)
			a, b := contents(t, one), contents(t, two)
			if !maps.Equal(a, b) {
				t.Errorf("the folders differ: %d and %d files", len(a), len(b))
			}
		})
	}
	wasm, err := compiler.Compile(`summon ritual read(s: words): words; tell(read("a.txt")); tell(read("none"));`)
	if err != nil {
		t.Fatal(err)
	}
	dir := folder(t)
	files, err := realm.Dir(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := inHost(t, wasm, realm.FileRituals(files))
	got, gotErr := natively(t, wasm, Options{}, "-files", dir)
	compare(t, got, gotErr, want, wantErr)
	for want, args := range map[string][]string{"it has to know where": nil, "a folder that exists": {"-files", dir + "x"}, "this program takes": {"files"}} {
		if out, err := natively(t, wasm, Options{}, args...); out != "" || !strings.Contains(err, want) {
			t.Errorf("%q: %q, %q", args, out, err)
		}
	}
}

func TestPrograms(t *testing.T) {
	for _, tt := range []struct{ name, src string }{
		{"words", `tell("Привіт ☕ 🔥"); tell(""); tell("a" + "b" > "aa" ? "more" : "less");
			chant (immortal s := ["", " 12 ", "1e3", ".5", "5.", ".", "-7.25e-3", "0x1F", "0b101", "0o17", "0b2", "0x", "abc", "1e", "+3", "-Infinity", "Infinity", "--1",
				"0x20000000000001", "0x20000000000003", "0xFFFFFFFFFFFFFFFFFFFFFFFFFF", "1e400", "4.9e-324", "0.1e", "1 2", "é"]) tell("[" + s + "] " + Number(s));
			chant (immortal p := ["a,b,,c", ",", "", "abc", "x--y-----z"]) chant (immortal by := [",", "", "--", "abcd"]) { immortal l = p.split(by); tell(l.length + ": " + l.join("|")); }`},
		{"numbers", `chant (immortal x := [1/3, 1e21, 123456789012345680000, 0.1+0.2, 1e-7, 0.000001, 0.00001234, 5e-324, 1.7976931348623157e308, -5.5, 100, 0, -0, 0/0, -1/0, 2 ** 0.5, 2 ** 53]) tell(x);
			immortal f: float[] = [0.1, 16777217, 1e-20, 3.3333333, 1e21, 0]; chant (immortal x: float := f) tell(x);
			chant (immortal a := [7, -7, 5.5, 0, 1e300]) chant (immortal b := [3, -3, 0.7, 0]) tell(a % b);
			chant (immortal a := [-2.5, 2.5, 0.49999999999999994, -0.2]) tell(Math.round(a));`},
		{"doom", `tell("before"); doom "no ☕";`},
		{"range", `immortal a = [1, 2]; mortal i = 5; tell(a[i]);`},
		{"json circle", `archetype A { x: A[] } immortal a = evoke A { x: [] }; a.x.push(a); tell("before"); tell(imprint(json, a));`},
		{"toml circle", `archetype A { x: A[] } immortal a = evoke A { x: [] }; a.x.push(a); tell("before"); tell(a);`},
		{"deep", `archetype A { x: A[] } mortal a = evoke A { x: [] }; chant (immortal i := range(20000)) a = evoke A { x: [a] }; tell("before"); tell(imprint(json, a));`},
		{"small halves", `immortal h: half[] = [0.1, 1/3, 5e-8, 65504, 1e9]; chant (immortal x: half := h) tell(x);`},
		{"pop", `immortal a: number[] = []; tell(a.pop());`},
		{"random", `mortal s = 0; chant (immortal _ := range(1000)) { immortal x = Math.random(); ask (x < 0 || x >= 1) doom "outside"; s += x; } tell(s > 400 && s < 600);`},
		{"matrices", `immortal a = normal(1, 40, 30); immortal b = uniform(2, 30, 50); immortal c = a @ b; mortal s = 0;
			chant (mortal i = 0; i < 40; i++) chant (mortal j = 0; j < 50; j++) s += c[i, j]; tell(s);`},
		{"memory", `mortal l: words[] = []; chant (immortal i := range(300000)) l.push("number " + i); tell(l[299999], l.length);
			mortal big = float[50000000]; big[49999999] = 7; tell(big[49999999] + big[0]);`},
		{"waiting", `ritual later(name: words, ms): number { slumber(ms); tell(name); give ms; }
			tell("start"); tell(later("one", 30)); mortal done = 0;
			coven { { chant (immortal i := range(5)) { slumber(40); tell("tick " + i); } }
				{ slumber(20); tell("between"); slumber(0); }
				{ later("late", 1500); } }
			clash { { slumber(20); tell("first"); } { slumber(2000); tell("never"); } }
			tell("end");`},
		{"turns", `mortal ticks = 0; mortal x = 0; mortal done = no;
			ritual count() { chant (!done) { ticks++; slumber(5); } }
			coven { count(); { chant (ticks < 10) x++; done = yes; } }
			tell(ticks >= 10, x > 0);`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wasm, err := compiler.Compile(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			if out := same(t, wasm, Options{}); out == "" && tt.name != "range" && tt.name != "pop" {
				t.Error("it says nothing")
			}
		})
	}
}

// What a program still needs must survive, however often memory is freed.
func TestCollecting(t *testing.T) {
	for _, tt := range []struct{ name, src string }{
		{"everything", `archetype Circle { r: number, name: words } archetype Box { w: number, inside: Shape? } spirit Shape { Circle, Box }
			archetype Node { name: words, at: float3, next: Node?, all: words[][], g: float[,], s: Shape[] }
			mortal kept: Node[] = []; immortal t: tome<words, Node> = {}; immortal shared = [1, 2, 3];
			ritual node(i): Node { give evoke Node { name: "n" + i, at: float3(i, 2, 3), next: kept.length > 0 ? kept[0] : void, all: [["a" + i], []], g: float[2, 2],
				s: [evoke Circle { r: i, name: "c" + i }, evoke Box { w: i, inside: evoke Circle { r: 1, name: "in" + i } }] }; }
			ritual work(name: words, ms): words { mortal mine: words[] = []; immortal at = float4(1, 2, 3, ms);
				chant (immortal i := range(20)) { mine.push(name + i); slumber(ms); immortal waste = [name + "x" + i, name]; }
				give mine.join(",") + at.w; }
			ritual bad(ms): number falters words { slumber(ms); falter "because " + ms; }
			coven { { chant (immortal i := range(30)) { kept.push(node(i)); t["k" + i] = kept[i]; slumber(1); ask (i > 3) kept[i].next = kept[i - 2]; } }
				{ tell(work("one", 2)); } { tell(work("two", 3)); } }
			clash { { slumber(5); tell("first"); } { tell(work("never", 50)); } }
			tell(bad(3) salvage (why) { doom why; } );`},
		{"regions", `mortal l: words[] = []; ritual tick() { chant (immortal i := range(50)) { l.push("t" + i); slumber(1); } }
			coven { tick(); { mortal s = 0; chant (immortal i := range(300000)) { immortal w = "w" + i; s += w.length; }
				tell(s); } }
			tell(l.join(" "));`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			wasm, err := compiler.Compile(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			same(t, wasm, Options{eager: true})
			same(t, wasm, Options{})
		})
	}
}

// Big programs of ours: a game, a database and a simulation.
func TestExamples(t *testing.T) {
	for _, file := range []string{"hearthwood/tests/day", "grimoire/tests/sql", "grimoire/tests/parser", "grimoire/tests/fuzz2", "grimoire/tests/storage", "neurons"} {
		t.Run(filepath.Base(file), func(t *testing.T) {
			t.Parallel()
			wasm, _, err := compiler.CompileFile("../examples/" + file + ".rit")
			if err != nil {
				t.Fatal(err)
			}
			same(t, wasm, Options{})
		})
	}
	t.Run("liquid", func(t *testing.T) {
		t.Parallel()
		src, err := os.ReadFile("../examples/liquid/liquid.rit")
		if err != nil {
			t.Fatal(err)
		}
		wasm, err := compiler.Compile(string(src) + "\npour(2000); flow(0.5); chant (immortal x := state()) tell(x);")
		if err != nil {
			t.Fatal(err)
		}
		same(t, wasm, Options{})
		cpu := ""
		if runtime.GOARCH == "amd64" {
			cpu = "x86-64-v3"
		}
		same(t, wasm, Options{CPU: cpu})
	})
}

// What stops a program must not look like a success.
func TestStops(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"stack", `ritual deep(n): number { give n < 0 ? 0 : 1 + deep(n + 1); } tell(deep(1));`, "RuntimeError: stack overflow"},
		{"memory", `mortal l: number[] = [1]; chant (yes) { chant (immortal i := range(100000000)) l.push(i); }`, "RuntimeError: unreachable, or a number that does not fit"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wasm, err := compiler.Compile(tt.src)
			if err != nil {
				t.Fatal(err)
			}
			if _, got := natively(t, wasm, Options{}); got != tt.want {
				t.Errorf("%q instead of %q", got, tt.want)
			}
		})
	}
}

// A program that needs more than there is has to be refused, not to run wrong.
func TestMissing(t *testing.T) {
	for src, want := range map[string]string{
		`summon ritual read(s: words): words; summon ritual fetch(s: words): words; tell(fetch("a"));`: "const char *summoned_fetch(const char *);",
		`summon ritual read(s: words): number; tell(read("a"));`:                                       "double summoned_read(const char *);",
	} {
		wasm, err := compiler.Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := Build(wasm, filepath.Join(t.TempDir(), "x.exe"), Options{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
	for _, bad := range []string{"", "\x00asm\x01\x00\x00\x00", "\x00asm\x01\x00\x00\x00\x01\x05\x01", "\x00asm\x01\x00\x00\x00\x0a\x02\x01\x00"} {
		if err := Build([]byte(bad), filepath.Join(t.TempDir(), "x.exe"), Options{}); err == nil {
			t.Errorf("%q is taken for a program", bad)
		}
	}
}

// Large matrices are multiplied by several cores, and every digit stays the same.
func TestCores(t *testing.T) {
	t.Parallel()
	wasm, err := compiler.Compile(`
ritual digits(m: matrix): number { mortal s = 0; chant (immortal x of m.reshape(m.length)) s = (s * 31 + x * 1000) % 1000003; give s; }
chant (immortal n := [7, 200, 333, 600, 901]) { immortal a = normal(1, n, n + 3); immortal b = normal(2, n + 3, n - 1); tell(n, digits(a @ b)); }
`)
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := inHost(t, wasm, nil)
	for _, cores := range []string{"1", "2", "5"} {
		got, gotErr := natively(t, wasm, Options{}, "-cores", cores)
		compare(t, got, gotErr, want, wantErr)
	}
}

// ---- Every instruction ----

// Numbers that are at some edge.
var (
	edgeInts   = []uint32{0, 1, 0xffffffff, 7, 0xfffffff3, 255, 32768, 65536, 0x7fffffff, 0x80000000, 33}
	edgeLongs  = []uint64{0, 1, math.MaxUint64, 7, 1 << 31, 1<<53 + 1, math.MaxInt64, 1 << 63, 65}
	edgeFloats = []float32{0, float32(math.Copysign(0, -1)), 1, 1.5, 2.5, -2.5, 0.49999997, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1)),
		1e20, -1e20, 3e9, -3e9, 2147483648, 16777216, 1e-40}
	edgeDoubles = []float64{0, math.Copysign(0, -1), 1, 1.5, 2.5, -2.5, 0.49999999999999994, math.NaN(), math.Inf(1), math.Inf(-1),
		1e20, -1e20, 3e9, -3e9, 2147483647.5, 9007199254740993, 1e300, 1e-310}
)

// assembler writes a program that does instructions with all combinations of edgy
// numbers, which it reads from memory, so that LLVM cannot work them out itself.
type assembler struct {
	code, data []byte
	done       [][]byte          // functions before the one at hand; big ones take LLVM very long
	at         map[byte][]uint32 // addresses of the numbers of each type
}

const firstData = 1024

func newAssembler() *assembler {
	a := &assembler{data: make([]byte, firstData), at: map[byte][]uint32{}}
	add := func(kind byte, b []byte) {
		for len(a.data)%16 != 0 {
			a.data = append(a.data, 0)
		}
		a.at[kind] = append(a.at[kind], uint32(len(a.data)))
		a.data = append(a.data, b...)
	}
	le := binary.LittleEndian
	for _, v := range edgeInts {
		add(i32, le.AppendUint32(nil, v))
	}
	for _, v := range edgeLongs {
		add(i64, le.AppendUint64(nil, v))
	}
	for _, v := range edgeFloats {
		add(f32, le.AppendUint32(nil, math.Float32bits(v)))
	}
	for _, v := range edgeDoubles {
		add(f64, le.AppendUint64(nil, math.Float64bits(v)))
	}
	for i := range edgeFloats {
		var b []byte
		for k := range 4 {
			b = le.AppendUint32(b, math.Float32bits(edgeFloats[(i+k*5)%len(edgeFloats)]))
		}
		add(v128, b)
	}
	for i := range edgeInts {
		var b []byte
		for k := range 4 {
			b = le.AppendUint32(b, edgeInts[(i+k*3)%len(edgeInts)])
		}
		add(v128, b)
	}
	add(v128, bytes.Repeat([]byte{255}, 16))
	add(v128, make([]byte, 16))
	return a
}

func (a *assembler) emit(b ...byte) { a.code = append(a.code, b...) }

// cut starts another function, if this one is long enough.
func (a *assembler) cut(size int) {
	if len(a.code) > size {
		a.done, a.code = append(a.done, a.code), nil
	}
}

func (a *assembler) number(v uint32) { a.code = binary.AppendUvarint(a.code, uint64(v)) }

func (a *assembler) load(kind byte, at uint32) {
	a.emit(0x41, 0)
	a.emit(map[byte][]byte{i32: {0x28}, i64: {0x29}, f32: {0x2a}, f64: {0x2b}, v128: {0xfd, 0}}[kind]...)
	a.emit(0)
	a.number(at)
}

const callPrint = 6 // the function of the program that prints an i32

// show prints what is on the stack, bit by bit. The locals are one of each type.
func (a *assembler) show(kind byte) {
	show := func() { a.emit(0x10, callPrint) }
	local := map[byte]byte{i32: 0, i64: 1, f32: 2, f64: 3, v128: 4}[kind]
	get := func() { a.emit(0x20, local) }
	a.emit(0x21, local)
	// any NaN will do
	number := func(equal byte, bits func()) {
		get()
		get()
		a.emit(equal, 0x04, 0x40)
		bits()
		a.emit(0x05, 0x41, 77)
		show()
		a.emit(0x0b)
	}
	halves := func(toLong ...byte) {
		get()
		a.emit(toLong...)
		a.emit(0xa7)
		show()
		get()
		a.emit(toLong...)
		a.emit(0x42, 32, 0x88, 0xa7)
		show()
	}
	switch kind {
	case i32:
		get()
		show()
	case i64:
		halves()
	case f32:
		number(0x5b, func() { get(); a.emit(0xbc); show() })
	case f64:
		number(0x61, func() { halves(0xbd) })
	case v128:
		for lane := range byte(4) {
			get()
			a.emit(0xfd, 0x1b, lane)
			show()
		}
	}
}

func (a *assembler) program() []byte {
	a.cut(0)
	out := []byte("\x00asm\x01\x00\x00\x00")
	str := func(s string) []byte { return append(binary.AppendUvarint(nil, uint64(len(s))), s...) }
	section := func(id byte, n int, parts ...[]byte) {
		body := binary.AppendUvarint(nil, uint64(n))
		for _, p := range parts {
			body = append(body, p...)
		}
		out = append(append(out, id), str(string(body))...)
	}
	section(1, 5, []byte{0x60, 1, f64, 1, i32}, []byte{0x60, 1, i32, 0}, []byte{0x60, 0, 0}, []byte{0x60, 1, i32, 1, i32}, []byte{0x60, 1, f64, 1, f64})
	section(2, 2, str("env"), str("num_to_str"), []byte{0, 0}, str("env"), str("log"), []byte{0, 1})
	section(3, 5+len(a.done), []byte{2, 3, 4, 1, 1}, bytes.Repeat([]byte{2}, len(a.done))) // $main, $alloc, $deadline, and one for $run and $cancel
	section(5, 1, []byte{0, 2})                                                            // memory
	section(6, 1, []byte{i32, 1, 0x41}, leb(65536), []byte{0x0b})                          // the heap
	section(7, 8, str("memory"), []byte{2, 0}, str("$main"), []byte{0, 2}, str("$alloc"), []byte{0, 3}, str("$deadline"), []byte{0, 4},
		str("$run"), []byte{0, 5}, str("$cancel"), []byte{0, 5}, str("$calm"), []byte{0, 2}, str("$.0"), []byte{3, 0})
	body := func(locals []byte, code []byte) []byte { return str(string(append(append(locals, code...), 0x0b))) }
	var main, rest []byte
	for i, code := range a.done {
		main = binary.AppendUvarint(append(main, 0x10), uint64(7+i))
		rest = append(rest, body([]byte{5, 1, i32, 1, i64, 1, f32, 1, f64, 1, v128}, code)...)
	}
	section(10, 5+len(a.done),
		body([]byte{0}, main),
		body([]byte{0}, []byte{0x41, 0xc0, 0}), // always the same place: the words are printed at once
		body([]byte{0}, []byte{0x20, 0}),
		body([]byte{0}, nil),
		body([]byte{0}, []byte{0x20, 0, 0xb7, 0x10, 0, 0x10, 1}), // f64.convert_i32_s, and the two imports
		rest)
	section(11, 1, []byte{0, 0x41, 0, 0x0b}, str(string(a.data)))
	out = append(append(out, 0), str(string(str("ritual"))+`{"killable":true}`)...)
	return out
}

func leb(v int64) []byte { // signed
	var out []byte
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
			return append(out, c)
		}
		out = append(out, c|0x80)
	}
}

func TestInstructions(t *testing.T) {
	type group struct {
		from, to byte // instructions
		sig      string
	}
	kinds := map[byte]byte{'i': i32, 'l': i64, 'f': f32, 'd': f64, 'v': v128}
	plain := []group{
		{0x45, 0x45, "i>i"}, {0x46, 0x4f, "ii>i"}, {0x50, 0x50, "l>i"}, {0x51, 0x5a, "ll>i"}, {0x5b, 0x60, "ff>i"}, {0x61, 0x66, "dd>i"},
		{0x67, 0x69, "i>i"}, {0x6a, 0x78, "ii>i"}, {0x79, 0x7b, "l>l"}, {0x7c, 0x8a, "ll>l"}, {0x8b, 0x91, "f>f"}, {0x92, 0x98, "ff>f"},
		{0x99, 0x9f, "d>d"}, {0xa0, 0xa6, "dd>d"}, {0xa7, 0xa7, "l>i"}, {0xac, 0xad, "i>l"}, {0xb2, 0xb3, "i>f"}, {0xb4, 0xb5, "l>f"}, {0xb6, 0xb6, "d>f"},
		{0xb7, 0xb8, "i>d"}, {0xb9, 0xba, "l>d"}, {0xbb, 0xbb, "f>d"}, {0xbc, 0xbc, "f>i"}, {0xbd, 0xbd, "d>l"}, {0xbe, 0xbe, "i>f"}, {0xbf, 0xbf, "l>d"},
		{0xc0, 0xc1, "i>i"},
	}
	saturating := []group{{0, 1, "f>i"}, {2, 3, "d>i"}, {4, 5, "f>l"}, {6, 7, "d>l"}}
	vectors := []group{ // a result "w" is four floats
		{0x11, 0x11, "i>v"}, {0x13, 0x13, "f>w"}, {0x14, 0x14, "d>v"}, {0x37, 0x3f, "vv>v"}, {0x41, 0x46, "vv>v"}, {0x4d, 0x4d, "v>v"}, {0x4e, 0x51, "vv>v"},
		{0x52, 0x52, "vvv>v"}, {0x53, 0x53, "v>i"}, {0x67, 0x6a, "v>w"}, {0x86, 0x86, "vv>v"}, {0x87, 0x87, "v>v"}, {0x89, 0x89, "v>v"},
		{0xa0, 0xa1, "v>v"}, {0xa3, 0xa4, "v>i"}, {0xa7, 0xa7, "v>v"}, {0xa9, 0xa9, "v>v"}, {0xab, 0xad, "vi>v"}, {0xae, 0xae, "vv>v"}, {0xb1, 0xb1, "vv>v"},
		{0xb5, 0xb9, "vv>v"}, {0xe0, 0xe1, "v>v"}, {0xe3, 0xe3, "v>w"}, {0xe4, 0xe9, "vv>w"}, {0xea, 0xeb, "vv>v"}, {0xf8, 0xf9, "v>v"}, {0xfa, 0xfb, "v>v"},
	}
	// Each of these programs has a part of them, so that they can be built side by side.
	var parts []*assembler
	var counts []int
	start := func() *assembler {
		parts = append(parts, newAssembler())
		counts = append(counts, 0)
		return parts[len(parts)-1]
	}
	lanes := func(a *assembler) { // show four floats, where any NaN will do
		a.emit(0x21, 4)
		for lane := range byte(4) {
			a.emit(0x20, 4, 0xfd, 0x1f, lane)
			a.show(f32)
		}
	}
	each := func(a *assembler, prefix []byte, groups []group) {
		for _, g := range groups {
			in, out, _ := strings.Cut(g.sig, ">")
			for op := int(g.from); op <= int(g.to); op++ {
				var combine func(chosen []uint32)
				combine = func(chosen []uint32) {
					if k := len(chosen); k < len(in) {
						from := a.at[kinds[in[k]]]
						first, step := 0, 1
						if k > 0 { // not all pairs of so many; which ones depends on what is chosen already
							first, step = int(chosen[k-1]/16)%3, 3
							if in[0] == 'v' {
								first, step = int(chosen[k-1]/16)%7, 7
							}
						}
						for i := first; i < len(from); i += step {
							combine(append(slices.Clone(chosen), from[i]))
						}
						return
					}
					if prefix == nil && (op >= 0x6d && op <= 0x70 || op >= 0x7f && op <= 0x82) { // those that stop the program
						zero, all, least := a.at[i32][0], a.at[i32][2], a.at[i32][9]
						if in == "ll" {
							zero, all, least = a.at[i64][0], a.at[i64][2], a.at[i64][7]
						}
						if chosen[1] == zero || (op == 0x6d || op == 0x7f) && chosen[0] == least && chosen[1] == all {
							return
						}
					}
					for k, at := range chosen {
						a.load(kinds[in[k]], at)
					}
					a.emit(prefix...)
					if prefix != nil {
						a.number(uint32(op))
					} else {
						a.emit(byte(op))
					}
					if out == "w" {
						lanes(a)
					} else {
						a.show(kinds[out[0]])
					}
					a.cut(1000)
					counts[len(counts)-1]++
				}
				combine(nil)
			}
		}
	}
	each(start(), nil, plain[:8])
	each(start(), nil, plain[8:12])
	each(start(), nil, plain[12:])
	each(parts[2], []byte{0xfc}, saturating)
	each(start(), []byte{0xfd}, vectors[:6])
	each(start(), []byte{0xfd}, vectors[6:17])
	each(start(), []byte{0xfd}, vectors[17:23])
	each(start(), []byte{0xfd}, vectors[23:])

	// Those with a lane, a shuffle or an address of their own.
	a := start()
	for i, at := range a.at[v128] {
		other := a.at[v128][(i+7)%len(a.at[v128])]
		for lane := range byte(4) {
			for _, op := range [][3]byte{{0x1b, 0, i32}, {0x1f, 0, f32}, {0x21, 0, f64}, {0x1c, i32, v128}, {0x20, f32, v128}, {0x22, f64, v128}} {
				if lane >= 2 && (op[0] == 0x21 || op[0] == 0x22) {
					continue
				}
				a.load(v128, at)
				if op[1] != 0 {
					a.load(op[1], a.at[op[1]][(i+int(lane))%7]) // no NaN
				}
				a.emit(0xfd, op[0], lane)
				a.show(op[2])
			}
			for _, op := range []byte{0x5a, 0x5b} { // stores of one lane, over something
				if op == 0x5b && lane >= 2 {
					continue
				}
				a.emit(0x41, 0)
				a.load(v128, other)
				a.emit(0xfd, 11, 0)
				a.number(512)
				a.emit(0x41, 0)
				a.load(v128, at)
				a.emit(0xfd, op, 0)
				a.number(516)
				a.emit(lane)
				a.load(v128, 512)
				a.show(v128)
			}
		}
		a.load(v128, at)
		a.load(v128, other)
		a.emit(0xfd, 0x0d, 0, 17, 2, 19, 31, 30, 1, 0, 8, 8, 24, 5, 15, 16, 9, 12)
		a.show(v128)
		a.load(v128, at)
		a.emit(0xfd, 0x5f) // f64x2.promote_low_f32x4
		a.emit(0x21, 4)
		for lane := range byte(2) {
			a.emit(0x20, 4, 0xfd, 0x21, lane)
			a.show(f64)
		}
		for _, op := range []byte{4, 9, 0x5c, 0x5d} {
			a.emit(0x41, 0, 0xfd, op, 0)
			a.number(at + 3) // not aligned
			a.show(v128)
		}
		for _, op := range []byte{0x2c, 0x2d, 0x2e, 0x2f} {
			a.emit(0x41, 0, op, 0)
			a.number(at + 1)
			a.show(i32)
		}
		a.emit(0x41, 0)
		a.load(i32, at)
		a.emit(0x3a, 0)
		a.number(513)
		a.emit(0x41, 0)
		a.load(i32, other)
		a.emit(0x3b, 0)
		a.number(518)
		// pieces that lie on top of each other
		a.emit(0x41, 0x80, 4, 0x41, 0x83, 4, 0x41, 9, 0xfc, 10, 0, 0) // memory.copy 512, 515, 9
		a.emit(0x41, 0x8a, 4, 0x41, 0xab, 1, 0x41, 3, 0xfc, 11, 0)    // memory.fill 522, 171, 3
		a.load(v128, 512)
		a.show(v128)
		a.cut(1000)
	}
	for i, a := range parts {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			out := same(t, a.program(), Options{})
			if n := strings.Count(out, "\n"); n < 500 || n < counts[i] {
				t.Errorf("only %d numbers", n)
			}
		})
	}
}
