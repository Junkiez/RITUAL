package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// expect runs programs, and compares what they print or a part of the error.
func expect(t *testing.T, head string, tests []struct{ src, want string }) {
	t.Helper()
	for _, tt := range tests {
		wasm, err := Compile(head + tt.src)
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = runInGo(wasm)
			file := filepath.Join(t.TempDir(), "a.wasm")
			os.WriteFile(file, wasm, 0o644)
			if js := node(t, "testdata/run.mjs", file); strings.TrimSpace(js) != strings.TrimSpace(got) {
				t.Errorf("%s\nJavaScript %s\nGo %s", tt.src, js, got)
			}
		}
		if err != nil && !strings.Contains(got, tt.want) || err == nil && strings.TrimSpace(got) != tt.want {
			t.Errorf("%s\ngot  %s\nwant %s", tt.src, got, tt.want)
		}
	}
}

const netSrc = `archetype Part { w: matrix, b: vector }
archetype Net { parts: Part[], f: float, n: number, name: words, c: cube }
ritual net(k): Net { give evoke Net { parts: [evoke Part { w: float[2, 3] + k, b: [k, 2 * k] }], f: k, n: 7, name: "x", c: cube[1, 2, 2] + k }; }
`

func TestAnyType(t *testing.T) {
	expect(t, netSrc, []struct{ src, want string }{
		{`ritual first<T>(list: T[]): T { give list[0]; } tell(first([1, 2]), first(["a"]), first([[3], [4]]), first([[0.1, 2]]));`, "1 a 3 0.1,2"},
		{`ritual pick<T, U>(a: T, b: U, left: thuth): words { give left ? "" + a : "" + b; } tell(pick(1, "b", yes), pick([1], no, no));`, "1 false"},
		{`ritual twice<T>(x: T): T { give x + x; } tell(twice(2), twice("a"), twice([1.5] + 0), 3 |> twice |> twice, [1, 2] |> map(twice));`, "4 aa 3 12 2,4"},
		{`ritual same<T>(x: T): T { give x; } immortal n = 3; tell(same(["a"]), same([n]), same([[1]]) @ [[2]]);`, "a 3 2"},
		{`ritual count<T>(d: tome<words, T>): number { give d.length; } tell(count({ "a": 1 }), count({ "a": "b", "c": "d" }));`, "1 2"},
		{`ritual depth<T>(x: T, n): number { give n === 0 ? 0 : 1 + depth(x, n - 1); } tell(depth("a", 5));`, "5"},
		{`ritual late<T>(x: T): T { slumber(1); give x; } tell(late("a"), late(1));`, "a 1"},
		{`ritual risky<T>(x: T): T falters words { falter "no " + x; } tell(risky(1) salvage 5);`, "5"},
		{`immortal k = 3; ritual loss<T>(x: T): number { give sum(x * x) * k; } tell(gradient(loss([1, 2] + 0)));`, "6,12"},
		{`ritual f<T>(x: T): T { immortal y: T[] = [x, x]; give y[1]; } tell(f(1), f(yes), f(0xff));`, "1 true 255"},

		{`ritual f<T>(x: T): T { give x * 2; } tell(f(1)); tell(f("a"));`, "operator '*' cannot be applied to words and number (in ritual 'f' for words)"},
		{`ritual f<T>(a: T, b: T) { } f(1, "a");`, "f() needs number here, got words"},
		{`ritual f<T>(a: T[]) { } f(1);`, "f() cannot work with number here"},
		{`ritual f<T>(a: T) { } f();`, "wrong number of arguments for f(): expected 1, got 0"},
		{`ritual f<T>(): T { }`, "'T' has to be in the type of a parameter"},
		{`ritual f<Net>(x: Net) { }`, "'Net' is a type already"},
		{`ritual f<T>(x: T) { } ritual f(x) { }`, "'f' is already declared"},
		{`ritual f<T>(x: T) { immortal y = [x]; f(y); } f(1);`, "needs itself for more and more types"},
		{`@repeat(2) ritual f<T>(x: T) { }`, "cannot be enchanted or warded yet"},
		{`ritual f<T>(x: T) { immortal y = f; } f(1);`, "rituals are not values"},
	})
}

func TestFormulas(t *testing.T) {
	expect(t, netSrc, []struct{ src, want string }{
		{"immortal a = net(1); transmute(a, net(2), (x, y) => x + y * 10); tell(`${[a]}`);",
			`Net { parts: [Part { w: [[21, 21, 21], [21, 21, 21]], b: [21, 42] }], f: 21, n: 7, name: "x", c: [[[21, 21], [21, 21]]] }`},
		{`tell(condense(net(1), (s, x) => s + x, 0), condense(net(1), net(2), (s, x, y) => Math.max(s, x * y), 0));`, "14 8"},
		{`ritual half(x): number { give x / 2; } tell(transmute([2, 4], half), transmute([[2, 4]], Math.sqrt), [9] |> transmute(x => x + 1));`, "1,2 1.4142135,2 10"},
		{`mortal n = 0; transmute([1, 2] + 0, x => { });`, "after => comes one expression"},
		{`mortal n = 0; transmute([1, 2] + 0, x => n += x); tell(n);`, "3"},
		{`mortal v: vector = [1, 2]; curse (v[1] > 5) { tell("struck"); } transmute(v, x => x * 3);`, "struck"},
		{`ritual go() { immortal v = float[2] + 1; chant (immortal i := range(3)) { transmute(v, x => x * 2); slumber(1); } tell(v); } go();`, "8,8"},
		{`ritual go(): number { slumber(1); give 3; } tell(transmute(float[2] + 1, x => x * go()));`, "3,3"},
		{`tell(clip([3, 4], 10)); immortal g = [3, 4] + 0; tell(clip(g, 1), g);`, "5\n5 0.6,0.8"},
		{`ritual clip(a, b): number { give a + b; } tell(clip(1, 2));`, "3"},

		{`transmute([1, 2] + 0, [1] + 0, (a, b) => a);`, "Doom: transmute() needs values with the same shape"},
		{`transmute(5, x => x);`, "nothing to learn in number"},
		{`transmute([1] + 0, (a, b) => a);`, "needs a function with 1 parameter(s) here"},
		{`transmute([1] + 0, x => "a");`, "cannot assign words to number"},
		{`transmute([1] + 0, x => x = 2);`, "'x': it is immortal"},
		{`transmute([1] + 0, 5);`, "needs a function, like this"},
		{`transmute(x => x);`, "is used like this"},
		{`condense([1] + 0, (s, x) => s + x);`, "is used like this"},
		{`archetype Tree { v: vector, kids: Tree[] } transmute(evoke Tree { v: [1], kids: [] }, x => x);`, "contains others of its kind"},
		{`transmute(net(1), [1] + 0, (a, b) => a);`, "expected Net, got float[]"},
	})
}

func TestTomes(t *testing.T) {
	expect(t, "", []struct{ src, want string }{
		{`immortal d: tome<words, number> = {}; tell(d.length);`, "0"}, // without anything else that is ready-made
		{`mortal d: tome<words, number> = {}; d["a"] = d.get("a", 0) + 1; d["a"] += 2; tell(d["a"]++, d, d.length, d.has("b"));`, `3 { "a": 4 } 1 false`},
		{`immortal d = { "x": [1], "y": [2, 3] }; d["x"].push(5); tell(d, d.keys(), d.values().length);`, `{ "x": [1, 5], "y": [2, 3] } x,y 2`},
		{`immortal d = { 1.5: "a", 0: "b", [-0]: "c" }; tell(d, d[1.5]); tell(d.drop(1.5), d.drop(1.5), d);`, "{ 1.5: \"a\", 0: \"c\" } a\ntrue false { 0: \"c\" }"},
		{`immortal d: tome<words, float> = { "a": 0.1 }; tell(d["a"], d); d["a"] = 0.2; tell(d["a"], d.get("b", 0.3));`, "0.1 { \"a\": 0.1 }\n0.2 0.3"},
		{`immortal d: tome<words, tome<number, thuth>> = {}; d["a"] = { 1: yes }; d["a"][2] = no; tell(d); immortal e: tome<number, tome<number, number>>[] = [{}]; tell(e.length);`, "{ \"a\": { 1: true, 2: false } }\n1"},
		{`archetype Bag { items: tome<words, number> } immortal b = evoke Bag { items: { "a": 1 } }; b.items["b"] = 2; tell(b); tell(b.items.length);`, "Bag { items: { \"a\": 1, \"b\": 2 } }\n2"},
		{`chant (immortal k, v := { "a": 1, "b": 2 }) { ask (v > 1) banish; tell(k, v); }`, "a 1"},
		{`ritual later(n): number { slumber(1); give n; } immortal d: tome<number, number> = {}; d[later(1)] = later(2); d[later(1)] += later(3); d[1]++; chant (immortal k, v := d) tell(later(k), v);`, "1 6"},
		{`mortal d: tome<words, number> = {}; curse (d.get("a", 0) > 2) { tell("struck"); } d["a"] = 1; d["a"] = 3;`, "struck"},
		{`immortal d = {}`, "say what this tome holds"},
		{`immortal d = { a: 1 }`, "the keys of a tome look like this"},
		{`immortal d: tome<thuth, number> = {}`, "the keys of a tome are words or numbers, not thuth"},
		{`immortal d: tome = {}`, "a tome needs the types"},
		{`immortal d = { "a": 1 }; d[1] = 2;`, "the keys of this tome are words, not number"},
		{`immortal d = { "a": 1 }; d["b"] = "c";`, "expected number, got words"},
		{`immortal d = { "a": 1 }; tell(d["b"]);`, `Doom: this tome has nothing for "b"; use has() or get(key, fallback) if you are not sure`},
		{`immortal d = { "a": 1 }; d["b"]++;`, `Doom: this tome has nothing for "b"; use has() or get(key, fallback) if you are not sure`},
		{`immortal d = { "a": 1 }; tell(d.a);`, `for an entry, write: tome["a"]`},
		{`immortal d = { "a": 1 }; d.keys;`, "a tome has no property 'keys'"},
		{`immortal d = { "a": 1 }; d.clear();`, "a tome has no method 'clear'"},
		{`immortal d = { "a": 1 }; chant (immortal k := d) { }`, "a tome has keys and values"},
		{`reveal ritual f(d: tome<words, number>) { }`, "cannot go to JavaScript or come from there yet"},
		{`archetype A { d: tome<words, number>[] } tell(imprint(json, evoke A { d: [] }));`, "a tome cannot become JSON yet"},
		{`immortal d: tome<number, number> = {}; d[NaN] = 1;`, "Doom: NaN cannot be the key of a tome"},

		// Against another way to keep the same entries.
		{`ritual check(words_: thuth): thuth {
			mortal d: tome<words, number> = {}; mortal n: tome<number, number> = {};
			immortal there = range(200).map(_ => -1);
			mortal seed = 7;
			chant (immortal step := range(6000)) {
				seed = seed * 48271 % 2147483647;
				immortal k = seed % 200; immortal kind = (seed >> 8) % 3;
				ask (kind < 2 && step % 2000 < 1200) { d["k" + k] = step; n[k * 0.5 - 20] = step; there[k] = step; }
				else { ask (d.drop("k" + k) !== there[k] >= 0 || n.drop(k * 0.5 - 20) !== there[k] >= 0) give no; there[k] = -1; }
				ask (step % 100 === 0) chant (immortal i, v := there) ask (d.get("k" + i, -1) !== v || n.get(i * 0.5 - 20, -1) !== v) give no;
				ask (d.length !== there.filter(x => x >= 0).length || n.length !== d.length) give no;
			}
			give d.length > 0;
		} tell(check(yes));`, "true"},
	})
}

func TestTomesInTypings(t *testing.T) {
	out, err := Build(`archetype Bag { items: tome<words, number> } archetype P { x } reveal ritual f(p: P): number { give evoke Bag { items: { "a": p.x } }.items["a"]; }`, "a.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out.Types); strings.Contains(s, "tome") || strings.Contains(s, "Bag") || !strings.Contains(s, "interface P") {
		t.Error(s)
	}
}

func TestSort(t *testing.T) {
	expect(t, "archetype P { name: words, age }\nritual p(name: words, age): P { give evoke P { name, age }; }\n", []struct{ src, want string }{
		{`tell([3, 1, 2].sort(), ["b", "a", "B"].sort(), [1, 2, 3].sort(x => -x), [0.5, 0.25].sort(Math.sqrt));`, "1,2,3 B,a,b 3,2,1 0.25,0.5"},
		{`immortal l = [p("c", 2), p("a", 1), p("b", 2)]; tell(l.sort(x => x.age).map(x => x.name), l.sort(x => x.name).sort(x => -x.age).map(x => x.name), l[0].name);`, "a,c,b b,c,a c"},
		{`immortal none: number[] = []; tell(none.sort().length, [1].sort(), range(5).map(x => x * 7 % 5).sort(), [2, 1] |> sort);`, "0 1 0,1,2,3,4 1,2"},
		{`immortal v: vector = [0.3, 0.1]; immortal w: vector = v.sort(); tell(w, v); immortal m = byte[3]; m[0] = 9; tell(m.sort());`, "0.1,0.3 0.3,0.1\n0,0,9"},
		{`immortal u = uniform(1, 1000); immortal s = u.sort(); tell(range(999).every(i => s[i] <= s[i + 1]), Math.abs(sum(u) - sum(s)) < 0.001);`, "true true"},
		{`immortal l = ["a", "b", "c"]; tell(l.slice(1, 3), l.slice(-5, 1.9), l.slice(2, 1).length, l.slice(0, 99).length, [p("a", 1)].slice(0, 1)[0].name);`, "b,c a 0 3 a"},
		{`[2, 1].sort();`, "sort() gives a new list and leaves the old one"},
		{`tell([p("a", 1)].sort());`, "sort() needs a number or words to sort P by"},
		{`tell([2, 1].sort((a, b) => a - b));`, "gets one element and gives what to sort by"},
		{`tell(matrix[2, 2].sort());`, "has no method 'sort'"},
	})
}

// The gradients of the blocks of a transformer, against small changes.
func TestTransformerBlocks(t *testing.T) {
	const slope = `
		ritual close(x: cube): words {
			immortal g = gradient(loss(x));
			mortal worst = 0;
			chant (immortal i := range(x.shape[0])) chant (immortal j := range(x.shape[1])) chant (immortal k := range(x.shape[2])) {
				immortal was = x[i, j, k]; immortal h = 0.01;
				x[i, j, k] = was + h; immortal up = loss(x);
				x[i, j, k] = was - h; immortal low = loss(x);
				x[i, j, k] = was;
				worst = Math.max(worst, Math.abs((up - low) / (2 * h) - g[i, j, k]));
			}
			give worst < 0.003 ? "fine" : "off by " + worst;
		}
		immortal other = normal(9, 2, 3, 4);
		tell(close(normal(5, 2, 3, 4)));`
	expect(t, "", []struct{ src, want string }{
		{`ritual loss(x: cube): number { give sum(layerNorm(x) * other); }` + slope, "fine"},
		{`ritual loss(x: cube): number { give sum(rmsNorm(x) * other); }` + slope, "fine"},
		{`ritual loss(x: cube): number { give sum(rotate(x, 2) * other); }` + slope, "fine"},
		{`ritual loss(x: cube): number { give sum(attention(x, x * 2, x + other) * other); }` + slope, "fine"},
		{`ritual loss(x: cube): number { give sum(attention(x, x * 2, x, past(3)) * other); }` + slope, "fine"},
		{`ritual loss(x: cube): number { give sum(x |> layerNorm |> rotate(0) |> (y => attention(y, y, x, past(3)))); }` + slope, "fine"},
		// What a row gets does not depend on those after it.
		{`immortal x = normal(1, 4, 6); immortal y = x.copy(); y[3, 0] = 50; immortal d = abs(attention(x, x, x, past(4)) - attention(y, y, y, past(4)));
			tell(sum(d.slice(0, 3)) === 0, sum(d.row(3)) > 0);`, "true true"},
		// Turning both by the same angle changes nothing.
		{`immortal q = normal(1, 1, 8); immortal k = normal(2, 1, 8); ritual like(a, b): number { give rotate(q, a).row(0) @ rotate(k, b).row(0); }
			tell(Math.abs(like(3, 5) - like(13, 15)) < 0.00001, Math.abs(like(3, 5) - like(3, 9)) > 0.001);`, "true true"},
		// By hand: columns 0 and 2 belong together, and turn by 1.
		{`tell(rotate([[1, 0, 0, 0]], 1), Math.cos(1), Math.sin(1));`, "0.5403023,0,0.84147096,0 0.5403023058681398 0.8414709848078965"},
		{`tell(rotate(float[1, 3], 0));`, "Doom: rotate() needs an even number of columns"},
		{`tell(layerNorm([1, 2] + 0));`, "this needs a matrix"},
	})
}
