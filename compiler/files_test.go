package compiler

import (
	"bytes"
	"compress/gzip"
	"context"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ritual/host"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const library = `archetype Layer { w: vector }
reveal archetype Net { layers: Layer[], kind: Kind }
reveal runes Kind { Small, Large }
immortal secret = 5;
reveal mortal count = 1;
ritual helper(x): number { count++; give x * secret; }
reveal ritual net(k: Kind): Net { give evoke Net { layers: [evoke Layer { w: [helper(1), 2] }], kind: k }; }
reveal enchantment loud { tell("before", secret); give unleash(); }
reveal ward positive(x) { ask (x < 0) doom "x is negative"; }
summon ritual twice(s: words): words;
reveal ritual far(s: words): words { give twice(s) + secret; }
tell("library first");`

// A file knows the archetypes of a spirit that it summons by their names.
func TestImportedSpirit(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"tree.rit": `reveal archetype Leaf { v } reveal archetype Pair { l: Tree, r: Tree } reveal spirit Tree { Leaf, Pair } reveal ritual leaf(v): Tree { give evoke Leaf { v }; } reveal ritual pair(l: Tree, r: Tree): Tree { give evoke Pair { l, r }; }`,
		"main.rit": `summon { Tree, leaf, pair } from "./tree.rit"; archetype Leaf { other: words }
ritual sum(t: Tree): number { divine (t) { Leaf l => give l.v; Pair p => give sum(p.l) + sum(p.r); } }
tell(sum(pair(leaf(1), pair(leaf(2), leaf(3)))), leaf(1) is Pair, evoke Leaf { other: "x" }.other);`,
	})
	wasm, _, err := CompileFile(filepath.Join(dir, "main.rit"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(runInGo(wasm)); got != "6 false x" {
		t.Error(got)
	}
}

func TestImports(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"lib/net.rit":  library,
		"lib/more.rit": `summon { Net, net as make, Kind } from "./net.rit"; reveal ritual big(): Net { give make(Kind.Large); }`,
		"main.rit": `summon { big } from "./lib/more.rit";
archetype Layer { other: words }
immortal secret = "mine";
ritual helper(): words { give secret; }
immortal n = big();
tell(n.kind === Kind.Large, imprint(json, n), helper(), evoke Layer { other: "x" });
@loud @positive ritual f(x): number { give x + count; }
tell(f(3)); count = 10; tell(f(1), far("a"), twice("b"));
curse (count > 10) { tell("cursed"); } count++;
ritual shadow(count: words): words { immortal net = count; give net; } tell(shadow("own"));
summon ritual twice(s: words): words;
reveal ritual out(): Net { give n; }
summon { Kind, count, loud, positive, far, Net } from "./lib/../lib/net.rit";`,
	})
	want := `library first
true {"layers":[{"w":[5,2]}],"kind":"Large"} mine
other = "x"
before 5
5
before 5
11 aa5 bb
cursed
own`
	main := filepath.Join(dir, "main.rit")
	wasm, _, err := CompileFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if got := runInGo(wasm); got != want {
		t.Errorf("got:\n%s", got)
	}
	file := filepath.Join(dir, "main.wasm")
	if err := os.WriteFile(file, wasm, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := node(t, "testdata/run.mjs", file); got != want {
		t.Errorf("in JavaScript:\n%s", got)
	}
	out, err := BuildFile(main, "main.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if types := string(out.Types); !strings.Contains(types, "export interface Layer$2 {") || !strings.Contains(types, "export interface Net {") || strings.Contains(types, "function big") {
		t.Errorf("typings:\n%s", types)
	}
}

// A JavaScript module is found from the file that names it.
func TestImportedModulePath(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"app/main.rit":   `summon { f, g } from "../lib/a.rit"; summon { h } from "./sub/b.rit"; f(); g(); h();`,
		"lib/a.rit":      `summon ritual x() from "./x.js"; summon ritual y() from "node:y"; reveal ritual f() { x(); } reveal ritual g() { y(); }`,
		"app/sub/b.rit":  `summon ritual z() from "../z.js"; summon ritual u() from "./u.js"; reveal ritual h() { z(); u(); }`,
		"app/unused.rit": `this is not even a program`,
	})
	out, err := BuildFile(filepath.Join(dir, "app", "main.rit"), "main.wasm")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`from "../lib/x.js"`, `from "node:y"`, `from "./z.js"`, `from "./sub/u.js"`} {
		if !strings.Contains(string(out.JS), want) {
			t.Errorf("no %s", want)
		}
	}
}

func TestImportErrors(t *testing.T) {
	files := map[string]string{
		"lib/net.rit": library, "broken.rit": "reveal ritual x() {\n  give 1 + yes; }", "text.rit": `mortal a = "`,
		"a.rit": `summon { b } from "./b.rit"; reveal immortal a = 1;`, "b.rit": `summon { a } from "./a.rit"; reveal immortal b = 1;`,
		"again.rit": `summon { net } from "./lib/net.rit";`,
	}
	for _, tt := range []struct{ src, want string }{
		{`summon { secret } from "./lib/net.rit";`, "main.rit:1:10: lib/net.rit does not reveal 'secret'"},
		{`summon { nope } from "./lib/net.rit";`, "lib/net.rit has no 'nope'"},
		{`summon { net } from "./again.rit";`, "again.rit has no 'net'"},
		{`summon { net } from "./nope.rit";`, "main.rit:1:21: cannot read nope.rit"},
		{`summon { net } from "net.rit";`, "the path has to look like"},
		{`summon { net } from "./x.js";`, `summon ritual name() from "./x.js"`},
		{`summon { net } "./x.rit";`, `expected 'from "./file.rit"'`},
		{`summon { net } from "./main.rit";`, "cannot summon from itself"},
		{`summon { a } from "./a.rit";`, "b.rit:1:19: a.rit and this file need each other"},
		{`summon { net } from "./lib/net.rit"; ritual net() {}`, "'net' is already summoned from another file"},
		{`summon { count } from "./lib/net.rit"; mortal count = 1;`, "'count' is already summoned from another file"},
		{`archetype Net { a: number } summon { Net } from "./lib/net.rit";`, "'Net' is already summoned from another file"},
		{`summon { net, net } from "./lib/net.rit";`, "'net' is already summoned"},
		{`summon { net } from "./lib/net.rit"; tell(count);`, "'count' is not defined"},
		{`summon { net } from "./lib/net.rit"; helper(1);`, "helper"},
		{`summon { net } from "./lib/net.rit"; ritual f(x: Net) {}`, "expected a type"},
		{`summon { net } from "./lib/net.rit"; tell(evoke Layer { w: [1] });`, "no archetype is named 'Layer'"},
		{`summon { net } from "./lib/net.rit"; tell(Kind.Small);`, "'Kind' is not defined"},
		{`summon { net } from "./lib/net.rit"; @loud ritual f() {}`, "no enchantment or ward is named 'loud'"},
		{`summon { far } from "./lib/net.rit"; summon ritual twice(s: words): number;`, "ritual 'twice' is summoned differently in lib/net.rit"},
		{`reveal tell(1);`, "'reveal' goes in front of a declaration"},
		{`@loud reveal runes R { a }`, "only a ritual or an archetype can be enchanted"},
		{`summon { x } from "./broken.rit";`, "broken.rit:2:10: operator '+' cannot be applied"},
		{`summon { x } from "./text.rit";`, "text.rit:1:"},
		{`{ summon { net } from "./lib/net.rit"; }`, "main.rit:1:3"},
	} {
		files["main.rit"] = tt.src
		dir := writeFiles(t, files)
		_, _, err := CompileFile(filepath.Join(dir, "main.rit"))
		if err == nil {
			t.Errorf("%s\ncompiles", tt.src)
			continue
		}
		got := strings.ReplaceAll(strings.ReplaceAll(err.Error(), dir+string(filepath.Separator), ""), `\`, "/")
		if !strings.Contains(got, tt.want) {
			t.Errorf("%s\ngot  %s\nwant %s", tt.src, got, tt.want)
		}
	}
	if _, err := Compile(`summon { a } from "./a.rit";`); err == nil || !strings.Contains(err.Error(), "only a program in a file") {
		t.Error(err)
	}
}

// The unpacker of the MNIST example is a good test for loops and bits.
func TestGunzip(t *testing.T) {
	lib, err := os.ReadFile("../examples/mnist/gunzip.rit")
	if err != nil {
		t.Fatal(err)
	}
	dir := writeFiles(t, map[string]string{"gunzip.rit": string(lib), "main.rit": `summon { gunzip } from "./gunzip.rit"; reveal ritual go(b: byte[]): byte[] { give gunzip(b); }`})
	wasm, _, err := CompileFile(filepath.Join(dir, "main.rit"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	noise := make([]byte, 100000)
	for i := range noise {
		noise[i] = byte(rand.IntN(256))
	}
	for _, data := range [][]byte{{}, []byte("a"), noise, make([]byte, 100000), bytes.Repeat([]byte("ritual "), 9000), lib} {
		for _, level := range []int{gzip.NoCompression, gzip.BestSpeed, gzip.BestCompression, gzip.HuffmanOnly} {
			var packed bytes.Buffer
			w, _ := gzip.NewWriterLevel(&packed, level)
			w.Name = "some name"
			w.Write(data)
			w.Close()
			out, err := p.Call(context.Background(), "go", packed.Bytes())
			if err != nil || !bytes.Equal(out.([]byte), data) && !(len(data) == 0 && reflect.ValueOf(out).Len() == 0) {
				t.Fatalf("%d bytes, level %d: %v", len(data), level, err)
			}
		}
	}
}
