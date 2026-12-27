package compiler

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"ritual/host"
)

func node(t *testing.T, args ...string) string {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command("node", append([]string{"--no-warnings"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("node %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// run compiles and executes src, then evaluates a JS expression over the exports.
func run(t *testing.T, src, expr string) string {
	t.Helper()
	wasm, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "test.wasm")
	if err := os.WriteFile(file, wasm, 0o644); err != nil {
		t.Fatal(err)
	}
	if expr != "" {
		return node(t, "testdata/run.mjs", file, expr)
	}
	// Without JavaScript, the program must do the same in package host.
	inGo := make(chan string)
	go func() { inGo <- runInGo(wasm) }()
	js := node(t, "testdata/run.mjs", file)
	got := <-inGo
	if strings.Contains(js, "was not found") && strings.Contains(got, "was not given") {
		return js // Go notices this before the program starts
	}
	if got != js {
		t.Errorf("Go and JavaScript differ.\nGo:\n%s\nJavaScript:\n%s", got, js)
	}
	return js
}

// runInGo provides the same functions as testdata/run.mjs.
func runInGo(wasm []byte) string {
	var out strings.Builder
	program, err := host.Load(context.Background(), wasm, host.Options{Stdout: &out, MinHeap: -1, Funcs: map[string]any{
		"twice": func(s string) string { return s + s },
		"total": func(a []float64) (sum float64) {
			for _, x := range a {
				sum += x
			}
			return sum
		},
		"flag":   func(b bool) bool { return !b },
		"later":  func(s string, ms float64) string { time.Sleep(time.Duration(ms) * time.Millisecond); return s },
		"refuse": func(why string) (string, error) { return "", errors.New(why) },
		"wild":   func(why string) (string, error) { return "", &host.Falter{Reason: why} },
		"risky": func(n float64) (float64, error) {
			if n > 2 {
				return 0, errors.New("too much")
			}
			return n, nil
		},
	}})
	if err != nil {
		out.WriteString(err.Error())
	} else {
		program.Close()
	}
	return strings.TrimSpace(out.String())
}

// conformanceSource returns the shared test program in ritual spelling.
func conformanceSource(t testing.TB) string {
	src, err := os.ReadFile("testdata/conformance.ts")
	if err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`\b[a-z]+\b`).
		ReplaceAllStringFunc(string(src), func(w string) string {
			if now := renamed[w]; now != "" {
				return now
			}
			return w
		})
}

// The same program must print the same thing as wasm and as plain JS.
func TestConformance(t *testing.T) {
	src := conformanceSource(t)
	want := strings.Split(node(t, "--experimental-strip-types", "testdata/conformance.ts"), "\n")
	got := strings.Split(run(t, src, ""), "\n")
	for i := 0; i < len(want) || i < len(got); i++ {
		var w, g string
		if i < len(want) {
			w = want[i]
		}
		if i < len(got) {
			g = got[i]
		}
		if w != g {
			t.Errorf("line %d:\n  js:   %s\n  wasm: %s", i+1, w, g)
		}
	}
}

func TestInterop(t *testing.T) {
	tests := []struct{ name, src, expr, want string }{
		{"numbers", `reveal ritual add(a, b) { give a + b }`, `x.add(1.5, 2)`, `3.5`},
		{"strings", `reveal ritual hi(s: words): words { give "hi " + s }`, `x.hi("wörld 😀")`, `"hi wörld 😀"`},
		{"booleans", `reveal ritual not(b: thuth): thuth { give !b }`, `[x.not(true), x.not(false)]`, `[false,true]`},
		{"arrays", `reveal ritual add(a: number[][], n): number[][] { a[0].push(n); give a }`, `x.add([[1], []], 2)`, `[[1,2],[]]`},
		{"string arrays", `reveal ritual f(a: words[]): words { give a[1] }`, `x.f(["a", "b"])`, `"b"`},
		{"host", `summon ritual twice(s: words): words; summon ritual total(a: number[]); summon ritual flag(b: thuth): thuth
			console.log(twice("ab"), flag(yes))`, "", "abab false"},
		{"globals", `mortal n = 5; reveal ritual bump() { give ++n }`, `[x.bump(), x.bump()]`, `[6,7]`},
		{"keyword as property", `reveal ritual f(x) { give Math.sign(x) }`, `x.f(-3)`, `-1`},
		{"glyph", `mortal now = Phase.Night
			glyph Phase { Dawn, Dusk, Night, }
			ritual next(p: Phase): Phase { ask (p === Phase.Dawn) give Phase.Dusk; give p === Phase.Dusk ? Phase.Night : Phase.Dawn }
			ritual blessed(words: Phase): thuth { give words !== Phase.Night }
			immortal all: Phase[] = [Phase.Dawn, next(Phase.Dawn)]
			all.push(now)
			mortal seen = ""
			chant (immortal p of all) seen += p + (blessed(p) ? "+" : "-")
			console.log(now, ` + "`${next(now)}!`" + `, String(Phase.Dusk), all, [all, [now]], seen, all[1] === Phase.Dusk)`, "",
			"Night Dawn! Dusk Dawn,Dusk,Night Dawn,Dusk,Night,Night Dawn+Dusk+Night- true"},
		{"glyph interop", `glyph Phase { Dawn, Dusk }
			reveal ritual flip(p: Phase): Phase { give p === Phase.Dawn ? Phase.Dusk : Phase.Dawn }
			reveal ritual list(ps: Phase[]): Phase[] { ps.push(Phase.Dawn); give ps }`, `[x.flip("Dawn"), x.list(["Dusk"])]`, `["Dusk",["Dusk","Dawn"]]`},
		{"unknown value", `glyph Phase { Dawn, Dusk } reveal ritual f(p: Phase) {}`, `x.f("Noon")`, `TypeError: "Noon" is not one of the Phase values (Dawn, Dusk)`},
		{"missing summon", `summon ritual nowhere(); nowhere()`, "", "Error: summoned ritual 'nowhere' was not found"},
		{"type names inside names", `glyph swords { a } reveal ritual f(s: swords): swords { give s }`, `x.f("a")`, `"a"`},
		{"archetypes", `archetype Candle { x: number, y, color: words, lit: thuth, phase: Phase, }
			glyph Phase { Dawn, Dusk }
			immortal y = 5
			ritual light(c: Candle): Candle { c.lit = yes; give c }
			immortal c = evoke Candle { color: "red", x: 1, y, lit: no, phase: Phase.Dusk }
			immortal same = light(c)
			c.x += 2; c.y++; --c.y
			console.log(c.lit, c.x++, ++c.x, c.y = 7, c.color += "!", c.color.length, same === c, c.phase === Phase.Dusk)
			console.log(c, [c.x], evoke Candle { x: 0, y: 0, color: "", lit: no, phase: Phase.Dawn } === c)
			ask (c.lit && c.y > 6) console.log("lit")`, "",
			"true 3 5 7 red! 4 true true\nCandle { x: 5, y: 7, color: \"red!\", lit: true, phase: Dusk } 5 false\nlit"},
		{"archetypes inside archetypes", `archetype Point { x, y }
			archetype Line { from: Point, to: Point, PI: words }
			archetype Tree { name: words, kids: Tree[] }
			ritual point(x, y): Point { give evoke Point { x, y } }
			immortal l = evoke Line { from: point(1, 2), to: point(3, 4), PI: "pi" }
			l.to.x *= 10
			mortal i = 0
			ritual next(): Line { i++; give l }
			next().from.y += i
			immortal ps = [l.from, l.to]
			ps.push(evoke Point { x: evoke Point { x: 7, y: 8 }.y, y: 0 })
			ps[2].y--
			mortal sum = 0
			chant (immortal p of ps) sum += p.x
			console.log(l.PI, i, l.from.y, sum, ps[2].y)
			immortal t = evoke Tree { name: "a", kids: [evoke Tree { name: "b", kids: [] }] }
			t.kids.push(t)
			console.log(t, t.kids[1].kids[0].name)
			console.log(ps)`, "",
			"pi 1 3 39 -1\nTree { name: \"a\", kids: [Tree { name: \"b\", kids: [] }, Tree { ... }] } b\n" +
				"Point { x: 1, y: 3 },Point { x: 30, y: 4 },Point { x: 8, y: -1 }"},
		{"archetypes interop", `archetype Item { name: words, tags: words[], on: thuth, n }
			archetype Bag { items: Item[] }
			reveal ritual add(b: Bag, i: Item): Bag { b.items.push(i); i.n++; give b }
			reveal ritual same(a: Item, b: Item): thuth { give a === b }`,
			`(() => { const i = { name: "é", tags: ["t"], on: true, n: 1.5 }, b = x.add({ items: [i] }, i);
				return [b, b.items[0] === b.items[1], i.n, x.same(i, i), x.same(i, { ...i })]; })()`,
			`[{"items":[{"name":"é","tags":["t"],"on":true,"n":2.5},{"name":"é","tags":["t"],"on":true,"n":2.5}]},true,1.5,true,false]`},
		{"cyclic archetypes interop", `archetype Node { id, kids: Node[] } reveal ritual f(n: Node): Node { n.id++; give n.kids[0] }`,
			`(() => { const n = { id: 1, kids: [] }; n.kids.push(n); const r = x.f(n); return [r.id, r.kids[0] === r]; })()`, `[2,true]`},
		{"archetype missing field", `archetype P { x, y } reveal ritual f(p: P) {}`, `x.f({ x: 1 })`, "TypeError: this P is missing 'y'"},
		{"archetype wrong value", `archetype P { x, y } reveal ritual f(p: P) {}`, `x.f(5)`, "TypeError: expected a P archetype, got 5"},
		{"archetype too early", `archetype P { x } early(); immortal p = evoke P { x: 1 }; ritual early() { console.log(p.x) }`, "", "Error: this archetype was used before it was made"},
		{"awkward names", `archetype constructor { do, of: toString } glyph toString { a } reveal ritual f(c: constructor): constructor { c.do++; give c }`,
			`x.f({ do: 1, of: "a" })`, `{"do":2,"of":"a"}`},
		{"enchantments", `@logged("fib") @twice
			ritual fib(n) { give n < 2 ? n : fib(n - 1) + fib(n - 2) }
			enchantment logged(label: words) {
				console.log(label)
				immortal result = unleash()
				console.log(` + "`${label} gave ${result}`" + `)
				give result
			}
			enchantment twice { give unleash() * 2 }
			@logged(WORD) ritual quiet(label: words) { console.log("quiet", label); give 1 }
			enchantment around(a: words, b: words, p: Phase) { console.log(a, b, p); give unleash() }
			immortal WORD = "w", a = "global a"
			glyph Phase { Dawn, Dusk }
			@around("x", a, Phase.Dusk) @around("y", "z", Phase.Dawn) ritual hush() { console.log("hush") }
			console.log(fib(2)); hush(); quiet("L")`, "",
			"fib\nfib\nfib gave 2\nfib\nfib gave 0\nfib gave 4\n4\nx global a Dusk\ny z Dawn\nhush\nw\nquiet L\nw gave 1"},
		{"enchantment on other types", `archetype P { x } enchantment same { immortal r = unleash(); console.log(r); give r }
			@same ritual a(p: P, k: words): P { p.x++; give p }  @same ritual b(): words[] { give ["b"] }  @same ritual c(t: thuth): thuth { give !t }
			enchantment never { give 7 }  @never reveal ritual d() { console.log("not reached"); give 1 }
			enchantment again { unleash(); give unleash() }  @again ritual e(): void { console.log("e") }
			a(evoke P { x: 1 }, "k"); b(); c(no); e()`, `x.d()`, "P { x: 2 }\nb\ntrue\ne\ne\n7"},
		{"enchanted summon", `enchantment loud { give unleash() + "!" } @loud summon ritual twice(s: words): words
			console.log(twice("ab"))`, "", "abab!"},
		{"wards", `ward positive(n) { ask (n <= 0) doom ` + "`${n} is not positive`" + ` }
			ward silent { console.log("guarded"); give }
			@silent @positive reveal ritual f(s: words, n): words { give s + n }
			console.log(f("a", 1))`, `x.f("a", -2)`, "guarded\na1\nguarded\nDoom: -2 is not positive"},
		{"doom", `reveal ritual f(n): words { ask (n) give "ok"; doom [n, 1] }`, `[x.f(1), (() => { try { x.f(0) } catch (e) { return [e.name, e.message, e instanceof Error] } })()]`, `["ok",["Doom","0,1",true]]`},
		{"curse", `mortal souls = 0
			curse (souls > 13) { console.log("spirit", souls) }
			ritual offer(n) { souls += n }
			offer(10); offer(5); offer(1); souls = 0; souls++; console.log(souls = 20, "assigned"); souls = 30`, "",
			"spirit 15\nspirit 20\n20 assigned"},
		{"curse on what is already so", `mortal x = 5; curse (x > 1) console.log("at once"); x = 6`, "", "at once"},
		{"curse before it is cast", `mortal x = 0; ritual f() { x = 9 } f(); x = 0; curse (x) console.log("no"); console.log("quiet")`, "", "quiet"},
		{"lifted curse", `mortal x = 0
			curse (x > 0) { chant { banish } console.log("once"); ask (x) banish; console.log("not reached") }
			x = 1; x = 0; x = 1; console.log("end")`, "", "once\nend"},
		{"curse that undoes its cause", `mortal x = 0, n = 0; curse (x >= 3) { n++; x = 0 }
			chant (mortal i = 0; i < 10; i++) x++
			console.log(n, x)`, "", "3 1"},
		{"curses set off others", `mortal a = 0, b = 0
			curse (a > 0) { console.log("a"); b++; console.log("a ends") }
			curse (b > 0) { console.log("b"); a = 0; a = 1 }
			a = 1; console.log(a, b); a = 0; a = 2`, "", "a\nb\na ends\n1 1\na\na ends"},
		{"curse through rituals", `mortal hp = 10, armor = 2; immortal LOW = 5
			ritual health() { give hp + armor }  enchantment same { give unleash() }  @same ritual weak(): thuth { give health() < LOW }
			curse (weak()) console.log("weak at", hp, armor)
			hp = 4; armor = 0; hp = 9; hp--; hp -= 7`, "", "weak at 4 0\nweak at 1 0"},
		{"curse on archetypes and arrays", `archetype Mob { hp, tags: words[] } archetype Room { mobs: Mob[], boss: Mob }
			ritual total(r: Room) { mortal t = r.boss.hp; chant (immortal m of r.mobs) t += m.hp; give t }
			immortal boss = evoke Mob { hp: 5, tags: [] }
			immortal room = evoke Room { mobs: [], boss }
			curse (total(room) > 9) console.log("crowded", total(room))
			curse (room.boss.tags.length === 2) console.log("two tags")
			curse (` + "`${room}`" + `.length > 130) console.log("long")
			immortal other = boss
			other.hp++; other.hp += 1; room.mobs.push(evoke Mob { hp: 4, tags: [] })
			immortal gone = room.mobs.pop(); gone.hp = 100; room.mobs[0] = gone
			other.tags.push("a"); boss.tags[1] = "b"; boss.tags[1] = "a very long tag, long enough to make the whole room long, for sure"`, "",
			"crowded 11\ncrowded 107\ntwo tags\nlong"},
		{"curse on words and glyphs", `glyph Phase { Dawn, Night } mortal p = Phase.Dawn, name = ""
			curse (p === Phase.Night && name) console.log(name, p)
			p = Phase.Night; name = "x"; name = "y"`, "", "x Night"},
		{"doom in a curse", `mortal hp = 1; curse (hp <= 0) doom "dead"; reveal ritual hit(n) { hp -= n; give hp }`,
			`(() => { const t = (n) => { try { return x.hit(n) } catch (e) { return String(e) } }; return [t(1), t(1), t(-5), t(9)]; })()`,
			`["Doom: dead",-1,4,"Doom: dead"]`},
		{"endless chant", `reveal ritual f(n) { mortal i = 0; chant { ask (++i > n) banish; ask (i % 2) continue; ask (i === 6) give -i } give i }`,
			`[x.f(3), x.f(9)]`, `[4,-6]`},
		{"chant forms", `reveal ritual f(a: number[]) {
				mortal s = 0, i = 0
				chant (mortal x of a) s += x
				chant (mortal i = 0; i < 3; i++) s += 10
				chant (i = 0; i < 2;) { i++; s += 100 }
				chant (;;) { s += 1000; banish }
				chant (i-- > 0) s += 10000
				do s += 100000; chant (i++ < 0)
				give s }`, `x.f([1, 2])`, `221233`},
		{"void", `reveal ritual f() {}`, `[x.f()]`, `[null]`},
		{"index", `immortal a = [1]; console.log(a[3])`, "", "RangeError: index 3 is beyond the end (length 1)"},
		{"fractional index", `immortal a = [1]; console.log(a[0.5])`, "", "RangeError: index 0.5 is beyond the end (length 1)"},
		{"string index", `console.log("ab"[2])`, "", "RangeError: index 2 is beyond the end (length 2)"},
		{"pop", `immortal a: number[] = []; a.pop()`, "", "RangeError: cannot pop: the array is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := run(t, tt.src, tt.expr); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	tests := []struct{ src, want string }{
		{`mortal x = 1; x = "a"`, "1:19: cannot assign words to number"},
		{"mortal y = 1\nfoo(y)", "2:1: no ritual is named 'foo'"},
		{`y + 1`, "1:1: 'y' is not defined"},
		{`mirror()`, "1:1: mirror() takes exactly one argument"},
		{`mirror([1], [2])`, "1:1: mirror() takes exactly one argument"},
		{`immortal x = 1; x++`, "1:17: cannot change 'x': it is immortal"},
		{`mortal x = 1; mortal x = 2`, "1:22: 'x' is already declared in this scope"},
		{`mortal x`, "1:8: mortal 'x' needs a value"},
		{`ritual f(n) { give n > 1 }`, "annotate the result: ritual f(...): thuth"},
		{`ritual f(n) { ask (n) give 1 }`, "must give number on every path"},
		{`ritual f() {} mortal x = f()`, "gives nothing back"},
		{`ritual f(a) {} f()`, "expected 1, got 0"},
		{`ritual f(a) {} f("s")`, "1:18: expected number, got words"},
		{`yes + 1`, "operator '+' cannot be applied to thuth and number"},
		{`1 === "1"`, "cannot compare number with words"},
		{`[1, "a"]`, "expected number, got words"},
		{`banish`, "outside of a chant"},
		{`give`, "outside of a ritual"},
		{`"a"[0] = "b"`, "words cannot be changed"},
		{`-1 ** 2`, "parenthesize"},
		{`mortal s = "abc`, "1:12: these words never end"},
		{"mortal s = `abc${1", "these words never end"},
		{`/* x`, "this comment never ends"},
		{`mortal a = 1 mortal b = 2`, "1:14: expected ';', found 'mortal'"},
		{`ask (1) { `, "expected '}'"},
		{`mortal f = (x) => x`, "a function can only be given to"},
		{`{ ritual f() {} }`, "only be declared at the top level"},
		{`function f() {}`, "1:1: 'function' is spelled 'ritual' in ritual"},
		{`const x = 1`, "'const' is spelled 'immortal'"},
		{`mortal x: string`, "'string' is spelled 'words'"},
		{`mortal x: boolean[] = []`, "'boolean' is spelled 'thuth'"},
		{`mortal x = true`, "'true' is spelled 'yes'"},
		{`mortal x = false`, "'false' is spelled 'no'"},
		{`ritual f() { return }`, "'return' is spelled 'give'"},
		{`let x = 1`, "'let' is spelled 'mortal'"},
		{`var x = 1`, "'var' is spelled 'mortal'"},
		{`declare ritual f()`, "'declare' is spelled 'summon'"},
		{`export ritual f() {}`, "'export' is spelled 'reveal'"},
		{`break`, "'break' is spelled 'banish'"},
		{`while (yes) {}`, "'while' is spelled 'chant'"},
		{`for (;;) {}`, "'for' is spelled 'chant'"},
		{`chant (mortal i = 0) {}`, "expected ';'"},
		{`chant (mortal x of 5) {}`, "can only chant over an array"},
		{`ritual f(n) { chant { banish } }  ritual g(n) { chant { give n } }  ritual h(n): words { chant (n) { give "" } }`, "'h' must give"},
		{`if (yes) {}`, "'if' is spelled 'ask'"},
		{`enum Color { Red }`, "'enum' is spelled 'glyph'"},
		{`glyph Color {}`, "1:7: glyph 'Color' needs at least one name"},
		{`glyph Color { Red, Red }`, "1:20: 'Color' already has a value named 'Red'"},
		{`glyph A { X } glyph A { Y }`, "glyph 'A' is already declared"},
		{`glyph words { X }`, "1:7: glyph cannot be named 'words'"},
		{`glyph A { X } mortal A = 1`, "'A' is already declared as a glyph"},
		{`glyph A { X } ritual A() {}`, "'A' is already declared as a glyph"},
		{`{ glyph A { X } }`, "glyphs can only be declared at the top level"},
		{`glyph A { X } A.Y`, "'A' has no value named 'Y'"},
		{`glyph A { X } mortal a = A`, "pick one of its values, such as A.X"},
		{`glyph A { X } mortal a: A`, "needs a value"},
		{`glyph A { X } glyph B { X } A.X === B.X`, "cannot compare A with B"},
		{`glyph A { X } A.X < A.X`, "cannot compare A with A"},
		{`glyph A { X } A.X + 1`, "cannot be applied to A and number"},
		{`glyph A { X } mortal a = A.X; a = 0`, "cannot assign number to A"},
		{`glyph A { X } ask (A.X) {}`, "A is neither yes nor no"},
		{`glyph A { X } mortal a = A.X || A.X`, "A is neither yes nor no"},
		{`mortal a: Nope = 1`, "expected a type"},
		{`throw "x"`, "'throw' is spelled 'doom'"},
		{`ritual f() { doom }`, "doom needs a reason"},
		{`ritual f() {} doom f()`, "gives nothing back"},
		{`unleash()`, "unleash() only works inside an enchantment"},
		{`ward c { unleash() }`, "unleash() only works inside an enchantment"},
		{`enchantment e { unleash(1) }`, "unleash() takes no values"},
		{`enchantment e { ask }`, "expected '('"},
		{`{ enchantment e {} }`, "enchantments can only be declared at the top level"},
		{`{ ward c {} }`, "wards can only be declared at the top level"},
		{`enchantment e {} ward e {}`, "1:23: enchantment or ward 'e' is already declared"},
		{`@nope ritual f() {}`, "1:1: no enchantment or ward is named 'nope'"},
		{`enchantment e {} @e mortal x = 1`, "only a ritual or an archetype can be enchanted or warded"},
		{`enchantment e {} @e`, "only a ritual or an archetype can be enchanted or warded"},
		{`enchantment e(a) {} @e ritual f() {}`, "enchantment 'e' needs 1 value(s), got 0"},
		{`enchantment e(a) {} @e("x") ritual f() {}`, "1:24: expected number, got words"},
		{`enchantment e(a) {} @e(1 + 1) ritual f() {}`, "only takes fixed values"},
		{`mortal m = 1; enchantment e(a) {} @e(m) ritual f() {}`, "only takes fixed values"},
		{`enchantment e { give 1 } @e ritual f(): words { give "" }`, "1:22: ritual 'f' should give words, got number (in enchantment 'e' on ritual 'f')"},
		{`enchantment e { unleash() } @e ritual f(n) { give n }`, "must give number on every path (in enchantment 'e' on ritual 'f')"},
		{`enchantment e { mortal r = unleash() } @e ritual f() {}`, "gives nothing back (in enchantment"},
		{`enchantment e { tell(n) } summon ritual tell(n); @e ritual f(n) {}`, "'n' is not defined"},
		{`ward c(n) {} @c ritual f(m) {}`, "1:14: ward 'c' needs a parameter named 'n', which ritual 'f' does not have"},
		{`ward c(n) {} @c ritual f(n: words) {}`, "ward 'c' needs 'n' to be number, but in ritual 'f' it is words"},
		{`ward c(n) {} @c(1) ritual f(n) {}`, "ward 'c' takes no values"},
		{`ward c(n) { give n }`, "a ward gives nothing back"},
		{`ward c(n) { x }`, "'x' is not defined"},
		{`ward c(n) {} c(1)`, "no ritual is named 'c'"},
		{`curse c(n) {}`, "to guard a ritual, use ward"},
		{`mortal x = 0; { curse (x) {} }`, "curses can only be declared at the top level"},
		{`curse (x) {} mortal x = 0`, "'x' is not defined"},
		{`curse (1 > 0) {}`, "1:10: this curse can never change its mind"},
		{`immortal x = 0; curse (x) {}`, "can never change its mind"},
		{`mortal x = 0; curse (x++) {}`, "must not change anything"},
		{`mortal x = 0; ritual f() { x = 1; give 1 } curse (f()) {}`, "must not change anything"},
		{`immortal a = [1]; curse (a.pop()) {}`, "must not change anything"},
		{`summon ritual now(): number; ritual f() { give now() }; curse (f() > 1) {}`, "a curse cannot watch 'now'"},
		{`mortal x = 0; curse (x + Math.random()) {}`, "cannot watch Math.random()"},
		{`mortal x = 0; curse (x) { give 1 }`, "a curse gives nothing back"},
		{`mortal x = 0; curse (x) { continue }`, "outside of a chant"},
		{`enchantment e {} mortal x = 0; @e curse (x) {}`, "only a ritual or an archetype can be enchanted or warded"},
		{`sign x`, "'sign' is reserved, but has no power yet"},
		{`mortal x = new Thing()`, "'new' is spelled 'evoke'"},
		{`relic P { x }`, "'relic' is spelled 'archetype'"},
		{`essence P { x }`, "'essence' is spelled 'archetype'"},
		{`archetype P { x } mortal p = call P { x: 1 }`, "'call' is spelled 'evoke'"},
		{`reveal relic P { x }`, "'relic' is spelled 'archetype'"},
		{`archetype artifact { x }`, "the name 'artifact' is reserved for files"},
		{`mortal a = evoke artifact { name: "x" }`, "this artifact is missing 'bytes'"},
		{`mortal a = evoke artifact { name: "x", bytes: byte[1], size: 1 }`, "archetype 'artifact' has no field 'size'"},
		{`@relic(1) ritual f() {}`, "@relic is used like this"},
		{`@relic @relic ritual f() {}`, "is a relic already"},
		{`@relic archetype P { x }`, "@relic is only for rituals so far"},
		{`class A {}`, "'class' is spelled 'archetype'"},
		{`mortal x = evoke Thing {}`, "no archetype is named 'Thing'"},
		{`archetype P { x } evoke P()`, "expected '{'"},
		{`archetype P {}`, "archetype 'P' needs at least one field"},
		{`archetype P { x, x }`, "1:18: archetype 'P' already has a field named 'x'"},
		{`archetype P { x: Nope }`, "expected a type"},
		{`archetype P { __proto__ }`, "a field cannot be named"},
		{`archetype P { x } archetype P { x }`, "archetype 'P' is already declared"},
		{`archetype P { x } glyph P { X }`, "'P' is already declared as a glyph"},
		{`archetype P { x } ritual P() {}`, "'P' is already declared as an archetype"},
		{`archetype P { x } mortal P = 1`, "'P' is already declared as an archetype"},
		{`archetype any { x }`, "an archetype cannot be named 'any'"},
		{`{ archetype P { x } }`, "archetypes can only be declared at the top level"},
		{`archetype A { b: B } archetype B { a: A }`, "archetype 'A' can never be made"},
		{`archetype P { x, y } evoke P { x: 1 }`, "1:22: this P is missing 'y'"},
		{`archetype P { x } evoke P { x: 1, x: 2 }`, "'x' is given twice"},
		{`archetype P { x } evoke P { x: 1, z: 2 }`, "archetype 'P' has no field 'z'"},
		{`archetype P { x } evoke P { x: "1" }`, "expected number, got words"},
		{`archetype P { x } evoke P { x }`, "'x' is not defined"},
		{`archetype P { x } immortal p = evoke P { x: 1 }; p.z`, "archetype 'P' has no field 'z'"},
		{`archetype P { x } immortal p = evoke P { x: 1 }; p.x = "a"`, "cannot assign words to number"},
		{`archetype P { x } immortal p = evoke P { x: 1 }; p = evoke P { x: 2 }`, "it is immortal"},
		{`archetype P { x } immortal p = evoke P { x: 1 }; ask (p) {}`, "P is neither yes nor no; ask about"},
		{`archetype P { x } mortal p: P`, "needs a value"},
		{`archetype P { x } P.x`, "'P' is a kind of archetype; make one with"},
		{`archetype P { x } ritual f() { give evoke P { x: 1 } }`, "annotate the result: ritual f(...): P"},
		{`mortal a = [1]; a.length = 0`, "'length' cannot be changed"},
		{`Math.PI = 3`, "'PI' cannot be changed"},
		{`mortal n = 0x`, "malformed number"},
		{`mortal n = 3px`, "malformed number"},
		{`1 = 2`, "cannot assign to this expression"},
		{"summon ritual f() from g", "expected a module path in quotes"},
		{`§`, "unexpected character '§'"},
		{`reveal ritual memory() {}`, "reserved"},
	}
	for _, tt := range tests {
		_, err := Compile(tt.src)
		if err == nil {
			t.Errorf("%s: compiled, want error %q", tt.src, tt.want)
		} else if !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got error %q, want %q", tt.src, err, tt.want)
		}
	}
}

func FuzzCompile(f *testing.F) {
	f.Add(conformanceSource(f))
	f.Add("reveal ritual f(a: words[]): words { give `x${a[0]}` }")
	f.Add("immortal m = matrix[2, 2].map((_, i, j) => i * j).map(x => x / 2); chant (mortal i, x := range(1, 9, 2).filter((x, i) => x > i)) { ask (i) banish; console.log(`${x}`) } console.log(`${[\"a\"].map(s => s + s).reduce((a, s, i) => a + s + i, \"\")}${sum(range(3))}${m.some(x => x > 1)}`)")
	f.Add("archetype P { x, k: P[] } mortal p = evoke P { x: 1, k: [] }; p.x += p.k.length; console.log(`${evoke P { x: 2, k: [p] }.k}`)")
	f.Add("enchantment e(a: words) { console.log(`${a}`); give unleash() } ward c(n) { ask (n) doom \"x\" } @e(\"q\") @c reveal ritual f(n) { give n }")
	f.Add("archetype P { x } mortal n = 0, p = evoke P { x: 1 }; ritual f() { give n + p.x } curse (f() > 3) { n = 0; banish } ward w(a) { doom a } @w ritual g(a) { n++; p.x += a }")
	f.Add(vecSrc + "mortal p = v(1, 2); p += p * 2; console.log(`${p > -p} ${p @ p}`)")
	f.Add("ritual f<T>(x: T[], g: T): T { give x[0]; } mortal d: tome<words, tome<number, words>> = { \"a\": { 1: \"b\" } }; d[\"b\"] = {}; d[\"a\"][1] += f([\"c\"], \"d\"); chant (immortal k, v := d) tell(k, v.keys().sort(x => -x)); mortal v = transmute([1, 2] + 0, [3, 4] + 0, (a, b) => a * b); v = attention([[1, 2]], [[1, 2]], [[1, 2]], past(1)).row(0); tell(condense(v, (s, x) => s + x, 0), rotate([[1, 2]], 1))")
	f.Add(spiritSrc + "mortal e: Expr = num(1); ask (e is Num && e.at > 0) tell(e); divine (e) { Num n, Add => tell(n.at); else => {} } ask (immortal x := find([\"a\"], \"a\")) tell(x ?? \"\"); mortal l: Expr?[] = [void, e]; divine (l[0]) { void => {} Num, Add, Neg y => tell(y.at); } tell([\"a\"].join(), String.fromCharCode(65), fromUtf8(toUtf8(\"b\")))")
	f.Add(pipeSrc + "5 |> double |> (x => later(x) * 2) |> tell; [1] |> map(double) |> sum |> risky salvage 1 |> tell")
	f.Fuzz(func(t *testing.T, src string) {
		Compile(src) // must return an error rather than panic
	})
}

// The generated JS module must work with a plain import and no setup.
func TestJSModule(t *testing.T) {
	out, err := Build(`
		summon ritual shout(s: words): words from "./host.mjs"
		summon ritual parseFloat(s: words): number;
		summon ritual later();
		glyph Mood { Calm, Wild }
		archetype Point { x, y: number, tags: words[] }
		reveal ritual point(): Point { give evoke Point { x: 1, y: 2, tags: [] } }
		ward c(from) { ask (from > 9) doom "no" }
		reveal ritual mood(): Mood { give Mood.Wild }
		reveal ritual load(s: words): words { give shout(s) + parseFloat("1.5x") } // same name as the loader
		@c reveal ritual instance(a: number[], from): number[] { a.push(from); give a }
		reveal ritual callLater() { later() }
		console.log("started")`, "my app.wasm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string]string{
		"my app.wasm": string(out.Wasm),
		"app.mjs":     string(out.JS),
		"host.mjs":    `export const shout = (s) => s.toUpperCase() + "!";`,
		"main.mjs": `import { load, instance, callLater, mood } from "./app.mjs";
			globalThis.later = () => console.log("later");
			console.log(load("hey"), instance([1], 2), mood()); callLater();`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := "started\nHEY!1.5 [ 1, 2 ] Wild\nlater"
	if got := node(t, filepath.Join(dir, "main.mjs")); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	wantTypes := GeneratedHeader + `
export type Mood = "Calm" | "Wild";
export interface Point {
  x: number;
  y: number;
  tags: string[];
}
export declare function point(): Point;
export declare function mood(): Mood;
export declare function load(s: string): string;
export declare function instance(a: number[], from: number): number[];
export declare function callLater(): void;
export {};
`
	if string(out.Types) != wantTypes {
		t.Errorf("typings:\n%s", out.Types)
	}
}
