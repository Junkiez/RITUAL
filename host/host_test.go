package host

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ritual/compiler"
)

func load(t *testing.T, src string, funcs map[string]any) (*Program, *strings.Builder) {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	out := &strings.Builder{}
	p, err := Load(context.Background(), wasm, Options{Stdout: out, MinHeap: -1, Funcs: funcs})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, out
}

// call returns the result or the error as text.
func call(p *Program, ritual string, args ...any) string {
	v, err := p.Call(context.Background(), ritual, args...)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprintf("%#v", v)
}

type candle struct {
	X     int
	Color string
	IsLit bool `ritual:"lit"`
	Kids  []*candle
}

const candles = `glyph Mood { Calm, Wild }
	archetype Candle { x, color: words, lit: thuth, kids: Candle[] }
	`

func TestValues(t *testing.T) {
	var got candle
	p, _ := load(t, candles+`
		summon ritual show(c: Candle, n, moods: Mood[]): Candle
		reveal ritual pass(c: Candle): Candle { c.x++; c.kids.push(c); give show(c, 7, [Mood.Wild]) }
		reveal ritual self(c: Candle): thuth { give c.kids[0] === c }
		reveal ritual grid(n: number[][]): words { give n[1][0] + "é😀" }
		reveal ritual mood(m: Mood): Mood { give m === Mood.Calm ? Mood.Wild : Mood.Calm }
		reveal ritual add(a, b) { give a + b }  reveal ritual nothing() {}`,
		map[string]any{"show": func(c *candle, n uint8, moods []string) *candle {
			got = *c
			if n != 7 || !reflect.DeepEqual(moods, []string{"Wild"}) {
				t.Error("got", n, moods)
			}
			return c
		}})
	v, err := p.Call(context.Background(), "pass", candle{X: 1, Color: "red", IsLit: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.X != 2 || got.Color != "red" || !got.IsLit || got.Kids[0].Kids[0] != got.Kids[0] {
		t.Errorf("Go got %+v", got)
	}
	var back *candle
	if err := Convert(v, &back); err != nil || back.X != 2 || back.Kids[0] != back {
		t.Errorf("%+v, %v", back, err)
	}
	loop := &candle{}
	loop.Kids = []*candle{loop}
	for _, tt := range []struct {
		ritual string
		args   []any
		want   string
	}{
		{"self", []any{loop}, "true"},
		{"self", []any{map[string]any{"x": 1, "color": "a", "lit": false}}, "argument 1 of self: this Candle is missing 'kids'"},
		{"self", []any{(*candle)(nil)}, "argument 1 of self: expected Candle, got nil"},
		{"grid", []any{[][]int{{1}, {2, 3}}}, `"2é😀"`},
		{"mood", []any{"Calm"}, `"Wild"`},
		{"mood", []any{"Sad"}, `argument 1 of mood: "Sad" is not one of the Mood values (Calm, Wild)`},
		{"add", []any{1, 2.5}, "3.5"},
		{"add", []any{1, "2"}, "argument 2 of add: expected number, got string"},
		{"add", []any{1}, "add needs 2 argument(s), got 1"},
		{"nothing", nil, "<nil>"},
		{"nowhere", nil, "there is no revealed ritual 'nowhere'"},
	} {
		if got := call(p, tt.ritual, tt.args...); got != tt.want {
			t.Errorf("%s%v: got %s, want %s", tt.ritual, tt.args, got, tt.want)
		}
	}
	var small int8
	if err := Convert(300.0, &small); err == nil {
		t.Error("300 fits in an int8")
	}
	if err := Convert("a", &small); err == nil {
		t.Error("words fit in an int8")
	}
}

func TestErrors(t *testing.T) {
	p, _ := load(t, `glyph Why { Cold, Dark }
		mortal hp = 2; curse (hp <= 0) doom "dead"
		summon ritual open(n): words falters Why
		summon ritual strict(n)
		reveal ritual hit(n) { hp -= n; give hp }
		reveal ritual attempt(n): words { give open(n) salvage (w) { give "why: " + w } }
		reveal ritual pass(n): words falters Why { give open(n) }
		reveal ritual later(n): words falters Why { slumber(1); give open(n) }
		reveal ritual ring(n) { strict(n) }`,
		map[string]any{
			"open": func(n int) (string, error) {
				switch n {
				case 0:
					return "ok", nil
				case 1:
					return "", &Falter{Reason: "Dark"}
				}
				return "", fmt.Errorf("broken %d", n)
			},
			"strict": func(int) error { return nil },
		})
	for _, tt := range []struct {
		ritual string
		arg    any
		want   string
	}{
		{"hit", 1, "1"}, {"hit", 1, "Doom: dead"}, {"hit", -5, "5"}, {"hit", 9, "Doom: dead"},
		{"attempt", 0, `"ok"`}, {"attempt", 1, `"why: Dark"`}, {"attempt", 2, "broken 2"},
		{"pass", 1, "Falter: Dark"}, {"later", 1, "Falter: Dark"}, {"later", 2, "broken 2"}, {"later", 0, `"ok"`},
		{"ring", 1.5, "argument 1 of strict: 1.5 does not fit in int"},
	} {
		if got := call(p, tt.ritual, tt.arg); got != tt.want {
			t.Errorf("%s(%v): got %s, want %s", tt.ritual, tt.arg, got, tt.want)
		}
	}
	var falter *Falter
	if _, err := p.Call(context.Background(), "pass", 1); !errors.As(err, &falter) || falter.Reason != "Dark" {
		t.Errorf("got %v", err)
	}
}

func TestLoadErrors(t *testing.T) {
	for _, tt := range []struct {
		src   string
		funcs map[string]any
		want  string
	}{
		{`summon ritual a(); summon ritual b(); a(); b()`, map[string]any{"a": func() {}}, "not given: b"},
		{`summon ritual a(x); a(1)`, map[string]any{"a": func() {}}, "a has 1 parameter(s)"},
		{`summon ritual a(); a()`, map[string]any{"a": 5}, "a must be a function, not int"},
		{`summon ritual a(); a()`, map[string]any{"a": Distant(func() {})}, "summon distant ritual a"},
		{`doom "no"`, nil, "Doom: no"},
	} {
		wasm, err := compiler.Compile(tt.src)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Load(context.Background(), wasm, Options{Funcs: tt.funcs}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %s", tt.src, err, tt.want)
		}
	}
	if _, err := Load(context.Background(), []byte("\x00asm\x01\x00\x00\x00"), Options{}); err == nil {
		t.Error("loaded an empty module")
	}
}

func TestConcurrentCalls(t *testing.T) {
	p, _ := load(t, `summon distant ritual answer(n): words;  mortal sum = 0
		reveal ritual f(n): words { immortal mine = ["n" + n]; slumber(n % 3); immortal r = answer(n); sum += n; slumber(1); give mine[0] + r }
		reveal ritual total() { give sum }`,
		map[string]any{"answer": func(n int) string { time.Sleep(time.Duration(n%5) * time.Millisecond); return fmt.Sprint("a", n) }})
	var wg sync.WaitGroup
	for i := range 100 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if got, want := call(p, "f", i), fmt.Sprintf(`"n%da%d"`, i, i); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		}()
	}
	wg.Wait()
	if got := call(p, "total"); got != "4950" {
		t.Error("total", got)
	}
}

func TestNestedCalls(t *testing.T) {
	var p *Program
	p, _ = load(t, `summon ritual back(n): number falters words
		reveal ritual down(n): number { give n > 0 ? 1 + (back(n - 1) salvage -100) : 0 }
		reveal ritual waits() { slumber(1) }
		reveal ritual bad() { back(-1) salvage (w) { doom w } }`,
		map[string]any{"back": func(ctx context.Context, n float64) (float64, error) {
			if n < 0 {
				_, err := p.Call(ctx, "waits")
				return 0, err
			}
			v, err := p.Call(ctx, "down", n)
			if err != nil {
				return 0, err
			}
			return v.(float64), nil
		}})
	if got := call(p, "down", 5); got != "5" {
		t.Error("got", got)
	}
	if got := call(p, "bad"); !strings.Contains(got, "cannot call it") {
		t.Error("got", got)
	}
}

func TestStopping(t *testing.T) {
	const src = `reveal ritual waits() { bury console.log("cleaned"); coven { slumber(60000); { bury console.log("arm"); slumber(60000) } } }
		reveal ritual stuck() { chant { } }  reveal ritual endless(n) { give n < 2 ? n : endless(n - 1) + endless(n - 2) }  reveal ritual f() { give 1 }`
	short := func() context.Context {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		t.Cleanup(cancel)
		return ctx
	}
	hung := make(chan error, 1)
	p, out := load(t, src, nil)
	if _, err := p.Call(short(), "waits"); !errors.Is(err, context.DeadlineExceeded) || out.String() != "arm\ncleaned\n" {
		t.Errorf("got %v, printed %q", err, out)
	}
	if got := call(p, "f"); got != "1" {
		t.Error("after stopping:", got)
	}
	if _, err := p.Call(short(), "stuck"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("stuck:", err)
	}
	if _, err := p.Call(short(), "endless", 80); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("endless:", err)
	}
	if got := call(p, "f"); got != "1" {
		t.Error("after killing:", got)
	}

	// Stuck only after it has waited.
	p, _ = load(t, `summon distant ritual hang(); reveal ritual late() { slumber(1); chant { } }  reveal ritual hangs() { hang() }`,
		map[string]any{"hang": Distant(func(ctx context.Context) { <-ctx.Done(); hung <- ctx.Err() })})
	if _, err := p.Call(short(), "hangs"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("hangs:", err)
	}
	select {
	case <-hung:
	case <-time.After(5 * time.Second):
		t.Error("the function that was called did not notice")
	}
	if _, err := p.Call(short(), "late"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("late:", err)
	}

	// Programs for browsers can be killed too, but not used after that.
	out2, err := compiler.Build(src, "x.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if p, err = Load(context.Background(), out2.Wasm, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Call(short(), "stuck"); !errors.Is(err, context.DeadlineExceeded) {
		t.Error("stuck:", err)
	}
	<-p.Done()
	if got := call(p, "f"); !strings.Contains(got, "the program was killed") {
		t.Error("after killing:", got)
	}

	for _, ritual := range []string{"waits", "stuck"} {
		p, _ := load(t, src, nil)
		done := make(chan string)
		go func() { done <- call(p, ritual) }()
		time.Sleep(20 * time.Millisecond)
		p.Close()
		select {
		case got := <-done:
			if got == "<nil>" {
				t.Error(ritual, "ended normally")
			}
		case <-time.After(5 * time.Second):
			t.Fatal(ritual, "survived Close")
		}
	}
}

// TestTurnsOfOtherCalls lets calls run while another one calculates.
func TestTurnsOfOtherCalls(t *testing.T) {
	p, _ := load(t, `mortal go = no, x = 0, hits = 0
		curse (x > 0) { hits++; ask (x === 7) doom "cursed" }
		reveal ritual spin(): words { slumber(1); chant (!go) {} slumber(1); give "spun" }
		reveal ritual plain(): words { chant (!go) {} give "plain" }
		reveal ritual later(ms) { slumber(ms); go = yes }
		reveal ritual bad(ms) { slumber(ms); x = 7 }
		reveal ritual stuck(ms) { slumber(ms); chant {} }
		reveal ritual hit(): number { x = 0; x = 1; give hits }
		reveal ritual reset() { go = no; x = 0 }`, nil)
	for _, long := range []string{"spin", "plain"} {
		var wg sync.WaitGroup
		results := make([]string, 4)
		for i, c := range []func() string{
			func() string { return call(p, "later", 200) },
			func() string { return call(p, "bad", 60) },
			func() string {
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				defer cancel()
				_, err := p.Call(ctx, "stuck", 50)
				return fmt.Sprint(errors.Is(err, context.DeadlineExceeded))
			},
			func() string { time.Sleep(20 * time.Millisecond); return call(p, long) },
		} {
			wg.Add(1)
			go func() { defer wg.Done(); results[i] = c() }()
		}
		wg.Wait()
		want := map[string]string{"spin": `"spun"`, "plain": `"plain"`}[long]
		if results[1] != "Doom: cursed" || results[2] != "true" || results[3] != want {
			t.Errorf("%s: got %q", long, results)
		}
		before := call(p, "hit")
		if after := call(p, "hit"); before == after {
			t.Error("the curse does not strike anymore:", before, after)
		}
		call(p, "reset")
	}
	if p.depth != 0 || len(p.roots) != 0 || p.u32(current) != 0 {
		t.Error("left over:", p.depth, p.roots, p.u32(current))
	}
}

func TestMemoryLimit(t *testing.T) {
	wasm, err := compiler.Compile(`reveal ritual grow(n): number { mortal s = "x"; chant (n-- > 0) s += s; give s.length }`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(context.Background(), wasm, Options{MaxMemory: 2 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if got := call(p, "grow", 24); !strings.HasPrefix(got, "RuntimeError") {
		t.Error("got", got)
	}
	if got := call(p, "grow", 10); got != "1024" {
		t.Error("afterwards:", got)
	}
}

// TestHostileValues makes values that would take down Go if they were copied
// without care.
func TestHostileValues(t *testing.T) {
	wasm, err := compiler.Compile(`archetype N { k: N[] }  archetype D { a: words[][], s: words }
		summon ritual take(n: N)
		summon distant ritual wait(n: N)
		ritual chain(): N { mortal n = evoke N { k: [] }; chant (mortal i = 0; i < 30000; i++) n = evoke N { k: [n] }; give n }
		ritual wide(): D { mortal s = "xxxxxxxx"; chant (s.length < 100000) s += s; immortal a = [s]; chant (a.length < 1000) a.push(s); immortal b = [a]; chant (b.length < 1000) b.push(a); give evoke D { a: b, s } }
		ritual dag(): N { mortal n = evoke N { k: [] }; chant (mortal i = 0; i < 60; i++) n = evoke N { k: [n, n] }; give n }
		reveal ritual a(): N { give chain() }          reveal ritual b(): number { give String(chain()).length }
		reveal ritual c(): words { give imprint(json, chain()) }  reveal ritual d() { take(chain()) }
		reveal ritual e(): N { slumber(0); give chain() }  reveal ritual f() { wait(chain()) }  reveal ritual g(): N falters N { falter chain() }
		reveal ritual h(): D { give wide() }           reveal ritual i(): number { give String(wide()).length }
		reveal ritual j(): number { give String(dag()).length }  reveal ritual k(): number { give imprint(json, dag()).length }
		reveal ritual fine(): number { give 1 }`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(context.Background(), wasm, Options{MaxMemory: 16 << 20, Funcs: map[string]any{"take": func(any) {}, "wait": func(any) {}}})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for _, name := range strings.Split("abcdefghijk", "") {
		want := "nested too deeply"
		if name >= "h" {
			want = "out of memory"
		}
		if got := call(p, name); !strings.Contains(got, want) {
			t.Errorf("%s: got %.200s, want %s", name, got, want)
		}
		if got := call(p, "fine"); got != "1" {
			t.Fatalf("after %s: %s", name, got)
		}
	}
}

func TestMemoryStaysFlat(t *testing.T) {
	wasm, err := compiler.Compile(`archetype P { x, name: words } mortal keep: P[] = []
		reveal ritual f(n): number { keep = []; chant (mortal i = 0; i < n; i++) keep.push(evoke P { x: i, name: "p" + i }); give keep.length }`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Load(context.Background(), wasm, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	for range 2000 {
		if got := call(p, "f", 200); got != "200" {
			t.Fatal(got)
		}
	}
	if size := p.mod.Memory().Size(); size > 4<<20 {
		t.Errorf("%d bytes", size)
	}
}

// What comes from outside has to know which archetype of a spirit it is.
func TestSpiritFromOutside(t *testing.T) {
	p, out := load(t, `
		archetype Circle { r: number } archetype Box { w: number } spirit Shape { Circle, Box }
		ritual area(s: Shape): number { ask (s is Circle) { give s.r * 3; } give 1; }
		ritual load(s: words): Circle falters words { give reveal(json, s); }
		ritual cube(s: words): float[,,] falters words { give reveal(json, s); }
		reveal ritual size(c: Circle): number { immortal s: Shape = c; give area(s); }
		tell(area(load("{\"r\": 4}") salvage (why) { doom why; }));
		tell(cube("[[[1,2],[3,4]],[[5,6],[7,8]]]") salvage (why) { doom why; });
		ritual bad(): words { immortal g = cube("[[[1,2],[3,4]],[[5,6]]]") salvage (why) { give why; }; give "fine"; }
		tell(bad());`, nil)
	if got, want := out.String(), "12\n1,2\n3,4\n5,6\n7,8\nall rows must be as long as the first\n"; got != want {
		t.Errorf("%q instead of %q", got, want)
	}
	if v, err := p.Call(context.Background(), "size", map[string]any{"r": 2}); err != nil || v != 6.0 {
		t.Errorf("%v, %v", v, err)
	}
}
