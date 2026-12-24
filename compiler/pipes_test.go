package compiler

import (
	"strings"
	"testing"
)

const pipeSrc = `ritual double(n): number { give n * 2; }
ritual add(a, b): number { give a + b; }
ritual shout(s: words): words { give s + "!"; }
ritual isOdd(n): thuth { give n % 2 === 1; }
ritual note(s: words, n): number { tell(s); give n; }
ritual risky(n): number falters words { ask (n < 0) falter "low"; give n; }
ritual later(n): number { slumber(1); give n + 1; }
`

func TestPipelines(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`5 |> double |> add(3) |> tell;`, "13"},
		{`tell(1 + 2 |> double, 9 |> Math.sqrt, "a" |> shout |> shout);`, "6 3 a!!"},
		{"immortal n = 4\n  |> double\n  |> add(1)\ntell(`${n |> double}`)", "18"},
		{`tell(note("first", 1) |> add(note("second", 2)));`, "first\nsecond\n3"},
		{`tell(3 |> isOdd ? "odd" : "even", yes || no |> String);`, "odd true"},
		{`mortal n = 1; n += 2 |> double; tell(n);`, "5"},
		{`immortal xs = [1]; 7 |> xs.push; tell(xs);`, "1,7"},
		// Functions.
		{`tell(5 |> (n => n * n) |> add(1), "a" |> s => s + s |> shout);`, "26 aa!"},
		{`immortal n = 1; tell(2 |> (n => n + 1), n); 3 |> (x => tell("got", x));`, "3 1\ngot 3"},
		{`tell(0.1 |> ((f: float) => f), [1, 2] |> ((v: vector) => v * 2));`, "0.10000000149011612 2,4"},
		{`mortal s = 0; chant (immortal i := range(4)) s += i |> (x => x * x) |> add(1); tell(s);`, "18"},
		{`ritual open(c: words): words falters words { ask (c === "") falter "x"; give "gold"; } tell("oak" |> open salvage "nothing" |> shout, "" |> open salvage "nothing" |> shout);`, "gold! nothing!"},
		{`"3,4,5" |> split(",") |> map(Number) |> sum |> add(30) |> tell;`, "42"},
		// Methods.
		{`tell([1, 2, 3] |> filter(isOdd) |> map(x => x * 10) |> sum, range(4) |> map(double));`, "40 0,2,4,6"},
		{`tell("1,2" |> split(",") |> map(Number) |> reduce((a, b) => a + b, 0), "abc" |> substring(1));`, "3 bc"},
		{`chant (immortal i, x := [5, 6] |> map(double)) tell(i, x);`, "0 10\n1 12"},
		{`tell(([1, 2] |> filter(isOdd)).length, [3] |> some(isOdd));`, "1 true"},
		{`ritual map(xs: number[], n): number { give xs.length + n; } tell([1, 2] |> map(3));`, "5"},
		// Together with the rest of the language.
		{`tell(-1 |> risky salvage 7 |> double, 1 |> risky salvage 7 |> double);`, "14 2"},
		{`-1 |> risky salvage (why) { tell(why); };`, "low"},
		{`tell(1 |> later |> later |> (n => later(n) * 2)); 2 |> (n => slumber(n)); tell("end");`, "8\nend"},
		{`mortal n = 1; ritual bump(): number { n++; give later(n); } tell(5 |> (x => x + n) |> add(bump()), 1 |> (x => tell(x)) |> 0);`, "after |> comes a ritual"},
		{`mortal n = 1; ritual bump(): number { n++; give later(n); } tell(5 |> (x => x + n) |> add(bump()));`, "9"},
		{`ritual go(s: words) { chant (immortal i := range(2)) s |> shout |> (t => t + (i |> later)) |> tell; 1 |> (x => tell(x)); slumber(1); } go("a");`, "a!1\na!2\n1"},
		{`tell([1, 2, 3] |> map(later) |> sum);`, "9"},
		{`mortal n = 1; curse (n |> isOdd |> (o => !o)) { tell("even", n); } n = 2;`, "even 2"},
		{`tell(gradient([3, 4] |> ((w: vector) => w), w => w @ w |> (x => x * 2)));`, ""},
		{`tell(1 || 2 | 4, 5 > 3);`, "1 true"},

		{`5 |> 3`, "after |> comes a ritual"},
		{`5 |>`, "after |> comes a ritual"},
		{`5 |> (double)`, "after |> comes a ritual"},
		{`5 |> (1 |> add(2))`, "after |> comes a ritual"},
		{`tell("a" |> shout.length)`, "shout"},
		{`tell("a" |> split("").length)`, "it is not clear what gets the value"},
		{`tell(5 |> double + 1)`, "to go on with '+', like this: (x |> f) + y"},
		{`tell(5 |> double ** 2)`, "put the pipeline in parentheses"},
		{`5 |> ((a, b) => a)`, "gets one value"},
		{`5 |> (() => 1)`, "gets one value"},
		{`tell((x => x + 1)(2))`, "this is not a ritual; to use a function at once"},
		{`5 |> nothing`, "no ritual is named 'nothing'"},
		{`5 |> shout`, "expected words, got number"},
		{`5 |> add`, "expected 2, got 1"},
		{`map([1], x => x)`, "no ritual is named 'map'"},
		{`[1] |> forEach(tell)`, "there is no forEach(); write: chant"},
		{`tell(5 |> (n => tell(n)))`, "gives nothing back"},
		{`5 |> (n => n = 2)`, "'n': it is immortal"},
		{`5 |> ((n: words) => n)`, "expected words, got number"},
		{`5 |> ((n: Foo) => n)`, "Foo"},
		{`tell(1) |> double`, "gives nothing back"},
		{`-1 |> risky`, "salvage"},
	} {
		wasm, err := Compile(pipeSrc + tt.src)
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			got = runInGo(wasm)
		}
		if err != nil && !strings.Contains(got, tt.want) || err == nil && strings.TrimSpace(got) != tt.want {
			t.Errorf("%s\ngot  %s\nwant %s", tt.src, got, tt.want)
		}
	}
}

// A pipeline is only another way to write calls.
func TestPipelineCost(t *testing.T) {
	compile := func(src string) string {
		wasm, err := Compile(pipeSrc + src)
		if err != nil {
			t.Fatal(err)
		}
		return string(wasm)
	}
	if compile(`tell([1, 2] |> map(double) |> sum |> add(3))`) != compile(`tell(add(sum([1, 2].map(double)), 3))`) {
		t.Error("a pipeline should compile to the same as calls")
	}
}
