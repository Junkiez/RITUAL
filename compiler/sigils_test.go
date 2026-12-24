package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

const vecSrc = `archetype Vec { x, y }
sigil +(a: Vec, b: Vec): Vec { give evoke Vec { x: a.x + b.x, y: a.y + b.y }; }
sigil -(a: Vec, b: Vec): Vec { give a + -b; }
sigil -(a: Vec): Vec { give a * -1; }
sigil *(a: Vec, k: number): Vec { give evoke Vec { x: a.x * k, y: a.y * k }; }
sigil @(a: Vec, b: Vec): number { give a.x * b.x + a.y * b.y; }
sigil <(a: Vec, b: Vec): thuth { give a @ a < b @ b; }
ritual v(x, y): Vec { give evoke Vec { x, y }; }
ritual say(name: words, a: Vec): Vec { tell(name); give a; }
`

func TestSigils(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"operators", vecSrc + `immortal a = v(1, 2), b = v(3, 4);
			tell(` + "`${[a + b * 2]} ${[a - b]} ${[-a]} ${a @ b}`" + `);
			tell(a < b, a > b, a === a, a + b === a + b, "at " + [a]);
			mortal p = a; p += b; p *= 2; p -= a; tell(` + "`${[p]} ${[a]}`" + `);
			immortal list = [a, b]; mortal i = 0;
			list[i++] += b; tell(i, ` + "`${list}`" + `);
			tell(` + "`${[[a, b, a].reduce((s, x) => s + x, v(0, 0))]}`" + `);`,
			"Vec { x: 7, y: 10 } Vec { x: -2, y: -2 } Vec { x: -1, y: -2 } 11\n" +
				"true false true false at Vec { x: 1, y: 2 }\nVec { x: 7, y: 10 } Vec { x: 1, y: 2 }\n" +
				"1 Vec { x: 4, y: 6 },Vec { x: 3, y: 4 }\nVec { x: 5, y: 8 }"},
		{"order", vecSrc + `tell(say("left", v(1, 1)) > say("right", v(0, 0)));
			archetype Box { at: Vec } ritual box(): Box { tell("box"); give evoke Box { at: v(1, 1) }; }
			box().at += say("value", v(2, 2));`, "left\nright\ntrue\nbox\nvalue"},
		{"small numbers and tensors", `archetype T { w: vector, f: float }
			sigil *(k: float, t: T): T { give evoke T { w: t.w * k, f: k }; }
			sigil @(m: matrix, t: T): matrix { give m * t.f; }
			sigil +(t: T, w: vector): vector { give t.w; }
			sigil %(t: T, w: number[]): number { give w.length; }
			sigil *(m: matrix, t: T): matrix { give m * t.f; }
			sigil -(t: T): vector { give t.w; }
			immortal t = 0.1 * evoke T { w: [1, 2], f: 0 };
			tell(t.f, t.w, t % [1, 2, 3]);
			mortal m: matrix = [[1, 2]]; immortal before = m;
			m *= t; tell(m, before); tell(m @ t);
			tell((t + [5, 6]) * 10, -t * 10, t.w);`,
			"0.1 0.1,0.2 3\n0.1,0.2 1,2\n0.010000001,0.020000001\n1,2 1,2 0.1,0.2"},
		{"free operators on basic types", `sigil #(n: number): number { give n * 2; }
			sigil #(s: words): number { give s.length; }
			sigil #(a: number, b: number): words { give a + "#" + b; }
			sigil #(m: matrix): number { give m.shape[0]; }
			sigil <>(a: number[], b: number[]): thuth { give a.length === b.length && a.every((x, i) => x === b[i]); }
			sigil <>(a: float, b: words): words { slumber(1); give a + b; }
			tell(#4, #"abc", 1 # 2, [1, 2] <> [1, 2], [1] <> [2], 0.5 <> "x", ##3, #float[3, 2]);`, "8 3 1#2 true false 0.5x 12 3"},
		{"free operators", `archetype Bag { items: words[], w: vector }
			sigil #(b: Bag): number { give b.items.length; }
			sigil #(b: Bag, i: number): words { give b.items[i]; }
			sigil #(b: Bag, w: vector): number { give b.w @ w; }
			sigil <>(a: Bag, b: Bag): thuth { give #a === #b && a.items.every((s, i) => s === b # i); }
			sigil <>(a: number, b: Bag): words { slumber(1); give a + " in " + b.items[0]; }
			ritual bag(items: words[]): Bag { give evoke Bag { items: items, w: [1, 2] }; }
			immortal a = bag(["x", "y"]), b = bag(["x", "y"])
			tell(#a + 1, a # 1, a # 0 + "!", a#[3, 4])
			tell(a <> b, a === b, a <> bag(["x", "z"]), !(a <> b), a <> b && #a > 1)
			immortal n = 5
			#b;
			tell(n <> a);`, "3 y x! 11\ntrue false false false true\n5 in x"},
		{"falters", `archetype Money { cents, unit: words }
			sigil +(a: Money, b: Money): Money falters words {
				ask (a.unit !== b.unit) falter "cannot add " + b.unit + " to " + a.unit;
				give evoke Money { cents: a.cents + b.cents, unit: a.unit };
			}
			ritual m(cents, unit: words): Money { give evoke Money { cents, unit }; }
			ritual sum(a: Money, b: Money): number falters words { mortal s = a; s += b; give (s + b).cents; }
			tell(sum(m(1, "e"), m(2, "e")) salvage -1);
			tell(sum(m(1, "e"), m(2, "d")) salvage -1);
			m(1, "e") + m(2, "d") salvage (why) { tell(why); };`, "5\n-1\ncannot add d to e"},
		{"waiting", vecSrc + `sigil /(a: Vec, k: number): Vec { slumber(1); give a * (1 / k); }
			sigil <=(a: Vec, b: Vec): thuth { slumber(1); give !(b < a); }
			ritual slow(name: words, a: Vec): Vec { slumber(1); tell(name); give a; }
			mortal a = v(2, 4); a /= 2; tell(` + "`${[a]} ${[-(a / 2) + slow(\"one\", a)]}`" + `);
			tell(slow("l", a) > slow("r", v(0, 0)), a > slow("x", a), a <= a);
			immortal all = [a]; all[0] += slow("add", a); tell(` + "`${all}`" + `);`,
			"one\nVec { x: 1, y: 2 } Vec { x: 0.5, y: 1 }\nl\nr\nx\ntrue false true\nadd\nVec { x: 2, y: 4 }"},
		{"enchanted", vecSrc + `enchantment twice { give unleash() * 2; }
			@twice sigil %(a: Vec, b: Vec): Vec { give a + b; }
			tell(` + "`${v(1, 1) % v(2, 2)}`" + `);`, "Vec\nx = 6\ny = 6"},
		{"curse", vecSrc + `immortal end = v(3, 3); mortal at = v(0, 0);
			curse (at > end) { tell("beyond"); }
			chant (mortal i = 0; i < 5; i++) { at += v(1, 1); tell(at.x); }`, "1\n2\n3\nbeyond\n4\n5"},
		{"loops free memory", vecSrc + `mortal p = v(0, 0);
			chant (mortal i = 0; i < 300000; i++) { p += v(1, 2) * 0.5; ask (p > v(100, 100)) p = p * 0; }
			tell(p.x);`, "13"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(t, tt.src, ""); got != tt.want {
				t.Errorf("got\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}

// A gradient follows operators as it follows calls.
func TestSigilGradient(t *testing.T) {
	body := `archetype Net { w: vector, b: float }
		%s
		immortal n = evoke Net { w: [1, 2], b: 0.5 };
		immortal g = gradient(loss(n, [3, 4]));
		tell(g.w, g.b);`
	with := `sigil @(n: Net, x: vector): number { give n.w @ x + n.b; }
		sigil <(n: Net, x: number): thuth { give n.b < x; }
		sigil *(k: number, n: Net): number { give k * n.b; }
		ritual loss(n: Net, x: vector): number { mortal e = n @ x; e *= n; give 5 > n.b && e * e > 0 ? e * e + 3 * n : 0; }`
	without := `ritual loss(n: Net, x: vector): number { mortal e = n.w @ x + n.b; e = e * n.b; give e * e + 3 * n.b; }`
	got, want := run(t, strings.Replace(body, "%s", with, 1), ""), run(t, strings.Replace(body, "%s", without, 1), "")
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestSigilsAcrossFiles(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"vec.rit": strings.Replace(vecSrc, "archetype", "reveal archetype", 1) + `reveal ritual one(): Vec { give v(1, 1); }`,
		"main.rit": `summon { one } from "./vec.rit";
			archetype Vec { z } sigil +(a: Vec, b: Vec): Vec { give evoke Vec { z: a.z * b.z }; }
			tell((one() + one()).x, (evoke Vec { z: 5 } + evoke Vec { z: 5 }).z);`,
		"bad.rit": `summon { Vec } from "./vec.rit"; sigil /(a: Vec, b: Vec): Vec { give a; }`,
	})
	wasm, _, err := CompileFile(filepath.Join(dir, "main.rit"))
	if err != nil {
		t.Fatal(err)
	}
	if got := runInGo(wasm); strings.TrimSpace(got) != "2 25" {
		t.Error(got)
	}
	if _, _, err := CompileFile(filepath.Join(dir, "bad.rit")); err == nil || !strings.Contains(err.Error(), "sigil '/' has to be in the same file as one of its archetypes") {
		t.Error(err)
	}
}

func TestSigilErrors(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`sigil +(a, b): number { give 1; }`, "sigil '+' needs an archetype of yours on at least one side"},
		{`sigil +(a: artifact, b): number { give 1; }`, "sigil '+' needs an archetype of yours on at least one side"},
		{`sigil >(a: Vec, b: number): thuth { give yes; }`, "declare '<' instead; a > b is b < a"},
		{`sigil ===(a: Vec, b: Vec): thuth { give yes; }`, "'===' always asks whether both are the same one, so it cannot be a sigil"},
		{`sigil **(a: Vec, b: Vec): Vec { give a; }`, "a sigil is one of + - * / % @ < <= >= <> #, not '**'"},
		{`sigil plus(a: Vec, b: Vec): Vec { give a; }`, "a sigil is one of + - * / % @ < <= >= <> #, not 'plus'"},
		{`tell(1 <> 2);`, "there is no sigil '<>' for number and number"},
		{`sigil <>(a: number, b: words): thuth { give yes; } tell("a" <> 1);`, "there is no sigil '<>' for words and number, only for number and words"},
		{`sigil #(a: number): number { give a; } sigil #(a: float): number { give a; }`, "sigil '#' is already declared for float"},
		{`tell(#"a");`, "there is no sigil '#' for words"},
		{`tell(1 # 2);`, "there is no sigil '#' for number and number"},
		{`tell(v(1, 1) <> v(1, 1));`, "there is no sigil '<>' for Vec and Vec"},
		{`tell(#v(1, 1));`, "there is no sigil '#' for Vec"},
		{`sigil <>(a: Vec): Vec { give a; }`, "sigil '<>' takes two values, got 1"},
		{`sigil *(a: Vec): Vec { give a; }`, "sigil '*' takes two values, got 1"},
		{`sigil /(a: Vec, b: Vec) { }`, "sigil '/' has to give something: sigil /(...): type { }"},
		{`sigil <=(a: Vec, b: Vec): number { give 1; }`, "sigil '<=' has to give a thuth"},
		{`sigil +(a: Vec, b: words): Vec { give a; }`, "'+' with words always joins them, so it cannot be a sigil"},
		{`sigil *(a: Vec, b: float): Vec { give a; }`, "sigil '*' is already declared for Vec and float"},
		{`reveal sigil /(a: Vec, b: Vec): Vec { give a; }`, "a sigil needs no 'reveal': it comes along with its archetype"},
		{`sigil /(a: Vec, b: Vec): Vec { }`, "sigil '/' must give Vec on every path"},
		{`tell(2 * v(1, 1));`, "there is no sigil '*' for number and Vec, only for Vec and number"},
		{`tell(v(1, 1) / 2);`, "there is no sigil '/' for Vec and number"},
		{`tell(v(1, 1) > 2);`, "there is no sigil '<' for number and Vec, which '>' needs"},
		{`tell(v(1, 1) >= v(1, 1));`, "there is no sigil '>=' for Vec and Vec"},
		{`immortal a = v(1, 1); a += a;`, "cannot change 'a': it is immortal"},
		{`mortal n = 1; n += v(1, 1);`, "there is no sigil '+' for number and Vec"},
		{`sigil /(a: Vec, b: Vec): number { give 1; } mortal a = v(1, 1); a /= a;`, "cannot assign number to Vec"},
		{`mortal a = v(1, 1); a++;`, "expected number, got Vec"},
		{`mortal sigil = 1;`, "sigil"},
	} {
		if _, err := Compile(vecSrc + tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot  %v\nwant %s", tt.src, err, tt.want)
		}
	}
	wasm, warnings, err := func() ([]byte, []string, error) {
		dir := writeFiles(t, map[string]string{"a.rit": vecSrc + `@relic("use +") sigil /(a: Vec, b: Vec): Vec { give a; } v(1, 1) / v(1, 1);`})
		return CompileFile(filepath.Join(dir, "a.rit"))
	}()
	if err != nil || wasm == nil || len(warnings) != 1 || !strings.Contains(warnings[0], "'/' is a relic: use +") {
		t.Error(warnings, err)
	}
}
