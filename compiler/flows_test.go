package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFlows(t *testing.T) {
	for _, name := range []string{"flows", "flows2", "words", "mirror"} { // the second one waits, falters and learns; "words" turns archetypes into words
		src, err := os.ReadFile("testdata/" + name + ".rit")
		if err != nil {
			t.Fatal(err)
		}
		expected, err := os.ReadFile("testdata/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		want := strings.TrimSpace(strings.ReplaceAll(string(expected), "\r\n", "\n"))
		wasm, err := Compile(string(src))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(runInGo(wasm)); got != want {
			t.Errorf("%s:\n%s", name, got)
		}
		file := filepath.Join(t.TempDir(), "a.wasm")
		if err := os.WriteFile(file, wasm, 0o644); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(node(t, "testdata/run.mjs", file)); got != want {
			t.Errorf("%s in JavaScript:\n%s", name, got)
		}
	}
}

func TestFlowDetails(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		// Each element goes all the way before the next one.
		{`ritual a(x): number { tell("a", x); give x; } tell(range(3).map(a).some(x => x === 1));`, "a 0\na 1\ntrue"},
		{`tell(range(2).map(x => { }).length)`, "after => comes one expression"},
		{`immortal y = 5; tell([1, 2].map(y => y + 1).filter(z => y > z));`, "2,3"},
		{`immortal x = 1; tell(range(2).map(x => x + 10), x);`, "10,11 1"},
		{`mortal n = 0; tell(range(4).map(x => n += x), n);`, "0,1,3,6 6"},
		{`ritual mirror(x: number): number { give -x; } tell(mirror(5));`, "-5"},
		{`tell([[1], [2]].map(x => mirror(x)));`, "1,2"},
		{`mortal a = [[1]]; mortal n = 1; curse (mirror(a).length > 1) { tell("a"); } curse (mirror(n) > 1) { tell("n"); } a.push([2]); n = 2;`, "a\nn"},
		{`tell(range(NaN), range(3, 0), range(0, -3, -1), range(1, 2, 5), range(0).every(x => no));`, " 0,-1,-2 1 true"},
		{`ritual range(n): number { give n + 1; } tell(range(3));`, "4"},
		{`mortal xs = [1, 2, 3]; chant (immortal i, x := xs) { ask (i === 0) xs.push(9); tell(i, x); }`, "0 1\n1 2\n2 3\n3 9"},
		{`tell(range(3).map((_, i) => range(i).reduce((a, _) => a + 1, 0)));`, "0,1,2"},
		{`runes K { A, B } tell([K.A, K.B, K.A].filter(k => k === K.A).length, [1, 2].map(n => n === 1 ? K.A : K.B));`, "2 A,B"},
		{`@w ritual f(xs: number[]): number { give xs.length; } ward w(xs: number[]) { ask (xs.some(x => x < 0)) doom "negative"; } tell(f([1])); f([-1]);`, "1\nDoom: negative"},
		{`tell(sum(matrix[2, 2].map((_, i, j) => i + j)), matrix[2, 2].map(_ => 1).length);`, "4 4"},
		{`archetype N { m: matrix } immortal n = evoke N { m: matrix[1, 2].map((_, i, j) => j) }; tell(n.m.map((x, i, j) => x + j).row(0));`, "0,2"},
		{`immortal t = tiny[2, 2].map((_, i) => 200); tell(t, t.map(x => x / 2));`, "-56,-56\n-56,-56 -28,-28\n-28,-28"},
		{`mortal s = ""; chant (mortal i := range(3)) { i = i * 2; s = s + i; } tell(s);`, "024"},
		{`tell(range(3).map(x => y => y))`, "a function can only be given to"},
		{`immortal f = x => x`, "a function can only be given to"},
		{`tell([1].map(3))`, "map() needs a function, like this: map(x => x * 2)"},
		{`tell([1].map())`, "map() is used like this"},
		{`tell([1].map((a, b, c) => a))`, "gets at most 2 values"},
		{`tell([1].reduce((a, b) => a + b))`, "reduce() is used like this"},
		{`tell([1].reduce((a, b) => "x", 0))`, "reduce() started with number, but this gives words"},
		{`tell("abc".map(x => x))`, "map() needs an array or a range, got words"},
		{`tell(matrix[2, 2].filter(x => x > 1))`, "only has map()"},
		{`tell([1].map(x => x = 2))`, "'x': it is immortal"},
		{`tell([1].reduce((a, b) => a = b, 0))`, "'a': it is immortal"},
		{`tell([1].map((x: words) => x))`, "'x' is number, not words"},
		{`tell([1].forEach(x => x))`, "there is no forEach(); write: chant"},
		{`tell(range(1, 2, 0))`, "the step of a range cannot be 0"},
		{`tell(range())`, "range() is used like this"},
		{`tell(["a"].map(x => tell(x)))`, "gives nothing back"},
		{`chant (immortal a, b, c := [1]) {}`, "with the index: chant (immortal i, x := list)"},
		{`chant (immortal i = 1, x := [1]) {}`, "with the index: chant (immortal i, x := list)"},
		{`chant (immortal i, x := [1]) { i = 2; }`, "'i': it is immortal"},
		{`chant (immortal i: words, x := [1]) { }`, "not words"},
		{`mortal x := 5`, "':=' only works in chant"},
		{`chant (immortal x := matrix[2, 2]) {}`, "range(m.rows)"},
	} {
		wasm, err := Compile(tt.src)
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = runInGo(wasm)
		}
		if err != nil && !strings.Contains(got, tt.want) || err == nil && strings.TrimSpace(got) != strings.TrimSpace(tt.want) {
			t.Errorf("%s\ngot  %s\nwant %s", tt.src, got, tt.want)
		}
	}
}
