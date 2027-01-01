package compiler

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ritual/host"
)

// With RITUAL_REGIONS=always, all tests run with loops that free memory at every
// step, which finds mistakes in regions.go.
func init() { regionsAlways = os.Getenv("RITUAL_REGIONS") == "always" }

func TestGrids(t *testing.T) {
	src, err := os.ReadFile("testdata/grids.rit")
	if err != nil {
		t.Fatal(err)
	}
	want := `7,2.3
16,5.6
2 3 2,3 6 6
0.1,2,1 0.1 x 0.1 s0.1
7.1,16.4 2.1,2.1 5.010000228881836
3,5,7
9,11,13 1,0.5,0.33333334
0.25,0.2,0.16666667 1.1,4,4
4.1,7,7 0,0,0
0,0,0
1,20,10 31 20 1 3.5 1 2,2
1.105171,7.389056,2.7182817 0,2.9957323,2.3025851 1,4.472136,3.1622777 0.099667996,0.9640276,0.7615942 0.7310586,1,0.9999546 0,0,0 1,20,10
0.09003057,0.24472848,0.66524094
0.09003057,0.24472848,0.66524094 1,4
2,5
3,6 4,5,6 1,2,3 1,2,3,4,5,6 1,2
3,4
5,6
1,255,0,171 01ff00ab 0,255,160
[[1,2,3],[4,5,6]] [1,20,10]
1,3
3,3
3,3
3,3
1,255,0,171 1,20,10 1,20,10 1,2
3,4`
	if got := run(t, string(src), ""); got != want {
		t.Errorf("got:\n%s", got)
	}
}

func TestSmallNumbers(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		// Rounding when a value is stored, however it gets there.
		{`mortal x: float = 0.1; tell(x, x === 0.1, x * 1); x += 0.2; tell(x); x++; tell(x);`, "0.1 true 0.1\n0.3\n1.3"},
		{`mortal b: byte = 250; b += 10; tell(b); b = -1; tell(b); b = 3.9; tell(b); b--; tell(b); b = 0 / 0; tell(b);`, "4\n255\n3\n2\n0"},
		{`ritual f(x: float, b: byte): float { give x + b; } tell(f(0.1, 257)); immortal y = f(1/3, 0); tell(y);`, "1.1\n0.33333334"},
		{`archetype P { x: float, b: byte, v: vector } immortal p = evoke P { x: 0.1, b: 300, v: [0.1] }; tell(p.x, p.b); p.b--; p.x *= 3; p.v[0] += 1; tell(p);
		  tell(imprint(json, p)); immortal q: P = reveal(json, "{\"x\":0.7,\"b\":7,\"v\":[1,2.5]}") salvage p; tell(q.x, q.b, q.v);`,
			"0.1 44\nx = 0.3\nb = 43\nv = [1.1]\n{\"x\":0.3,\"b\":43,\"v\":[1.1]}\n0.7 7 1,2.5"},
		{`mortal b: byte[] = [1, 2]; b.push(258); b[3] = 7; b[0] -= 2; b[1]++; tell(b, b.length, b.pop(), b); chant (immortal x of b) { tell(x + 0.5); }`,
			"255,3,2,7 4 7 255,3,2\n255.5\n3.5\n2.5"},
		{`mortal v: vector = []; chant (mortal i = 0; i < 20; i++) { v.push(i / 10); } tell(v, v[19]);`,
			"0,0.1,0.2,0.3,0.4,0.5,0.6,0.7,0.8,0.9,1,1.1,1.2,1.3,1.4,1.5,1.6,1.7,1.8,1.9 1.9"},
	} {
		if got := run(t, tt.src, ""); got != tt.want {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", tt.src, got, tt.want)
		}
	}
}

func TestGridMistakes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`tell(float[32, 784] @ float[128, 10]);`, "cannot multiply 32×784 by 128×10"},
		{`tell(float[2, 3] + float[3, 2]);`, "cannot add 2×3 and 3×2"},
		{`tell(float[2, 3] - float[2]);`, "cannot subtract 2×3 and 2"},
		{`tell(float[2] @ float[3]);`, "cannot multiply 2 by 3"},
		{`tell(float[2, 3] @ float[2]);`, "cannot multiply 2×3 by 2"},
		{`tell(float[2] @ float[3, 2]);`, "cannot multiply 2 by 3×2"},
		{`tell(float[2, 3].reshape(4));`, "cannot reshape 6 values to 4"},
		{`tell(float[2, 3, 4] @ float[5, 4, 4]);`, "cannot multiply 2×3×4 by 5×4×4"},
		{`tell(float[2, 3] < float[3]  .reshape(3, 1));`, "cannot compare 2×3 and 3×1"},
		{`mortal v = float[1, 3]; v += float[2, 3]; tell(v);`, "cannot add 1×3 and 2×3"},
		{`tell(sum(float[2, 3], 2));`, "there is no direction 2 in something with 2"},
		{`tell(sum(float[2, 3], 0.5));`, "there is no direction 0.5"},
		{`tell(join(float[2, 3], float[2, 4]));`, "cannot join 2×3 and 2×4"},
		{`tell(take(float[2, 3], [2]));`, "index 2 is beyond the end (length 2)"},
		{`tell(permute(float[2, 3], 1, 1));`, "every direction can only be there once"},
		{`tell(crossEntropy(float[2, 3], [0, 3]));`, "index 3 is beyond the end (length 3)"},
		{`tell(dropout(float[2], 1, 1));`, "a rate has to be from 0 to 1, not 1"},
		{`immortal t: tiny[] = reveal(json, "[-129]") salvage (why) { doom why; }; tell(t);`, "[0]: expected a tiny (-128 to 127)"},
		{`tell(float[2.5]);`, "a size must be a whole number, not 2.5"},
		{`tell(float[-1, 2]);`, "a size must be a whole number, not -1"},
		{`tell(float[2, 2][0, 2]);`, "index 2 is beyond the end (length 2)"},
		{`tell(float[2, 2].row(2));`, "index 2 is beyond the end (length 2)"},
		{`tell(matrix([[1, 2], [3]]));`, "row 1 has 1 values, not 2"},
		{`immortal b = fromHex("0g") salvage (why) { doom why; }; tell(b);`, "this is not hex"},
		{`immortal b = fromHex("abc") salvage (why) { doom why; }; tell(b);`, "hex needs two digits for every byte"},
		{`immortal m: matrix = reveal(json, "[[1,2],[3]]") salvage (why) { doom why; }; tell(m);`, "all rows must be as long as the first"},
		{`immortal m: byte[] = reveal(json, "[1,256]") salvage (why) { doom why; }; tell(m);`, "[1]: expected a byte (0 to 255)"},
		{`immortal m: matrix = reveal(csv, "1,2\n3") salvage (why) { doom why; }; tell(m);`, "all rows must be as long as the first"},
	} {
		if got := run(t, tt.src, ""); !strings.Contains(got, tt.want) {
			t.Errorf("%s\ngot  %s\nwant %s", tt.src, got, tt.want)
		}
	}
	for _, tt := range []struct{ src, want string }{
		{`immortal m: number[,] = [[1]];`, "only float, half, byte and tiny come in more directions"},
		{`immortal m: float[,,,,,,,,] = 1;`, "at most 8 directions"},
		{`immortal m = float[2, 2, 2]; tell(m[0, 1]);`, "c[i, j, k]"},
		{`mortal v = float[3]; v += float[2, 3];`, "cannot assign"},
		{`tell(sum([1, 2], 0));`, "only one direction"},
		{`tell(permute([[1, 2]], 1));`, "needs all 2 directions"},
		{`tell(join([1, 2], [[1, 2]]));`, "two of the same type"},
		{`tell(float[2, 2, 2] @ float[2, 2, 2, 2]);`, "cannot be applied"},
		{`tell(uniform(1));`, "2 to 9 arguments"},
		{`immortal m = float[2, 2]; tell(m[0]);`, "m.row(i) for a whole row"},
		{`immortal m = float[2, 2]; tell(m * "a");`, "cannot be applied"},
		{`mortal m = byte[2]; m *= 2;`, "use floats(...)"},
		{`immortal m = [1, 2]; tell(m * 2);`, "use floats(...)"},
		{`tell(exp(1));`, "use Math.exp"},
		{`immortal m: matrix = [[1, 2], [3]];`, "this row has 1 values, not 2"},
		{`immortal m: matrix = [1, 2];`, "is written as rows of numbers"},
		{`archetype byte { a: number }`, "reserved for a type of numbers"},
		{`mortal m: matrix;`, "needs a value"},
		{`chant (immortal x of float[2, 2]) {}`, "chant over the rows"},
		{`float[2] = 3;`, ""},
		{`immortal a = float[2]; mortal b = float[2, 2]; b = a;`, "cannot assign float[] to float[,]"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot  %v\nwant %s", tt.src, err, tt.want)
		}
	}
}

// Vector functions must be close to the exact values, everywhere.
func TestVectorMath(t *testing.T) {
	src := `reveal ritual f(k: number, x: vector): vector {
		ask (k === 0) { give exp(x); } ask (k === 1) { give log(x); } ask (k === 2) { give tanh(x); } ask (k === 3) { give sigmoid(x); } give sqrt(x);
	}`
	program := load(t, src, host.Options{})
	exact := []func(float64) float64{math.Exp, math.Log, math.Tanh, func(x float64) float64 { return 1 / (1 + math.Exp(-x)) }, math.Sqrt}
	names := []string{"exp", "log", "tanh", "sigmoid", "sqrt"}
	for k, f := range exact {
		var in []float32
		for _, x := range []float64{0, math.Inf(1), math.Inf(-1), math.NaN(), 1e-40, 1e-30, 1e30, 88.7, 88.8, 89, -87, -88, -103, -104, -200, 200, 1, -1, 0.625, -0.625} {
			in = append(in, float32(x))
		}
		for range 100001 {
			in = append(in, float32((rand.Float64()-0.5)*180))
		}
		if k == 1 || k == 4 {
			for range 100001 {
				in = append(in, float32(math.Exp((rand.Float64()-0.5)*170)))
			}
		}
		out, err := program.Call(context.Background(), "f", k, in)
		if err != nil {
			t.Fatal(err)
		}
		worst := 0.0
		for i, y := range out.([]float32) {
			want := f(float64(in[i]))
			w := float32(want)
			if w == y || w != w && y != y {
				continue
			}
			ulp := math.Max(math.Abs(want)*math.Pow(2, -23), math.Pow(2, -149))
			off := math.Abs(float64(y)-want) / ulp
			if !(off < 5) && math.Abs(want) > 1e-37 {
				t.Errorf("%s(%g) = %g, not %g", names[k], in[i], y, want)
				break
			}
			worst = max(worst, off)
		}
		t.Logf("%s: at most %.2f off in the last digit", names[k], worst)
	}
}

func load(t testing.TB, src string, opts host.Options) *host.Program {
	t.Helper()
	wasm, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	program, err := host.Load(context.Background(), wasm, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { program.Close() })
	return program
}

const multiply = `reveal ritual mul(a: matrix, b: matrix): matrix { give a @ b; }
reveal ritual vm(a: vector, b: matrix): vector { give a @ b; }
reveal ritual mv(a: matrix, b: vector): vector { give a @ b; }`

// All shapes must give what simple loops give, on one core and on several.
func TestMultiply(t *testing.T) {
	one, four := load(t, multiply, host.Options{}), load(t, multiply, host.Options{Cores: 4})
	random := func(rows, cols int) *host.Grid {
		g := &host.Grid{Shape: []int{rows, cols}, Floats: make([]float32, rows*cols)}
		for i := range g.Floats {
			g.Floats[i] = float32(rand.IntN(17) - 8) // so that sums are exact
		}
		return g
	}
	sizes := [][3]int{{0, 3, 2}, {2, 0, 3}, {3, 2, 0}, {1, 1, 1}, {4, 256, 8}, {5, 257, 9}, {9, 600, 17}, {33, 1000, 100}, {200, 300, 130}, {1021, 65, 64}, {17, 513, 513}}
	for range 60 {
		sizes = append(sizes, [3]int{1 + rand.IntN(20), 1 + rand.IntN(20), 1 + rand.IntN(20)})
	}
	for _, s := range sizes {
		a, b := random(s[0], s[1]), random(s[1], s[2])
		want := make([]float32, s[0]*s[2])
		for i := range s[0] {
			for k := range s[1] {
				for j := range s[2] {
					want[i*s[2]+j] += a.Floats[i*s[1]+k] * b.Floats[k*s[2]+j]
				}
			}
		}
		check := func(name string, got any, err error, want []float32) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			g, ok := got.(*host.Grid)
			var floats []float32
			if ok {
				floats = g.Floats
			} else {
				floats = got.([]float32)
			}
			if fmt.Sprint(floats) != fmt.Sprint(want) {
				t.Fatalf("%s is wrong for %v", name, s)
			}
		}
		got, err := one.Call(context.Background(), "mul", a, b)
		check("one core", got, err, want)
		got, err = four.Call(context.Background(), "mul", a, b)
		check("four cores", got, err, want)
		if s[0] > 0 && s[2] > 0 {
			got, err = one.Call(context.Background(), "vm", a.Floats[:s[1]], b)
			check("vector @ matrix", got, err, want[:s[2]])
			column := make([]float32, s[1])
			for i := range column {
				column[i] = b.Floats[i*s[2]]
			}
			first := make([]float32, s[0])
			for i := range first {
				first[i] = want[i*s[2]]
			}
			got, err = one.Call(context.Background(), "mv", a, column)
			check("matrix @ vector", got, err, first)
		}
	}
}

// JavaScript gets the same bits as Go, also with workers.
func TestCoresInJavaScript(t *testing.T) {
	src := `reveal ritual work(n: number): float {
		immortal a = float[n, n + 1]; immortal b = float[n + 1, n + 3];
		chant (mortal i = 0; i < n; i++) { chant (mortal j = 0; j < n; j++) { a[i, j] = Math.sqrt(i * 7 + j); b[i, j] = 1 / (1 + i + j * 3); } }
		mortal s = a @ b; mortal hash = 0;
		chant (mortal i = 0; i < n; i++) { chant (mortal j = 0; j < n; j++) { hash = (hash * 31 + s[i, j]) % 1000003; } }
		give hash;
	}`
	out, err := Build(src, "cores.wasm")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "cores.wasm")
	if err := os.WriteFile(file, out.Wasm, 0o644); err != nil {
		t.Fatal(err)
	}
	program := load(t, src, host.Options{Cores: 3})
	v, err := program.Call(context.Background(), "work", 301)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := node(t, "testdata/cores.mjs", file, "301"), fmt.Sprintf("one %v\nmany %v\nused true", v, v); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// ---- Loops that free memory ----

// sameWithRegions runs a program three times: never freeing memory in loops, at
// every step, and as usual. Nobody may notice a difference.
func sameWithRegions(t *testing.T, src string) string {
	t.Helper()
	var outs []string
	for _, mode := range []string{"never", "always", "usual"} {
		wasm, err := compileWith(src, mode)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		outs = append(outs, runSafely(wasm))
	}
	if outs[1] != outs[0] || outs[2] != outs[0] {
		t.Errorf("different output:\n%s\n---- never:\n%s\n---- always:\n%s\n---- usual:\n%s", src, outs[0], outs[1], outs[2])
	}
	return outs[0]
}

var compiling sync.Mutex // because of the global variables

func compileWith(src, mode string) ([]byte, error) {
	compiling.Lock()
	defer compiling.Unlock()
	before := regionsAlways
	regionsAlways, regionsNever = mode == "always", mode == "never"
	defer func() { regionsAlways, regionsNever = before, false }()
	return Compile(src)
}

func runSafely(wasm []byte) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("panic: ", r)
		}
	}()
	return runInGo(wasm)
}

func TestRegions(t *testing.T) {
	for _, src := range []string{
		// The same matrix under several names, in a field, and in an array.
		`archetype Net { w: matrix, name: words, old: matrix[] }
		immortal net = evoke Net { w: [[1, 2], [3, 4]], name: "a", old: [] };
		mortal g: matrix = [[1, 0], [0, 1]];
		ritual step(n: number): matrix {
			mortal a = net.w; mortal b = a;
			chant (mortal i = 0; i < n; i++) {
				immortal t = a @ g; a = t * 0.5; b = a; net.w = a; g = g + 0;
				ask (i % 3 === 0) { net.old.push(b); net.name = net.name + i; }
				ask (i % 5 === 4) { continue; }
				b += 1;
			}
			ask (a === b) { tell("same"); }
			give b;
		}
		tell(step(10)); tell(net.w); tell(net.old.length, net.old[2], net.name, g);`,
		// Variables of a branch that is not taken every time.
		`mortal out = float[2];
		chant (mortal i = 0; i < 9; i++) {
			ask (i % 2 === 0) { immortal b = float[3] + i; out += b[1]; }
			chant (mortal j = 0; j < 3; j++) { immortal c = float[100] + j; out[0] += sum(c); }
			mortal d = out * 1;
			chant (mortal j = 0; j < 3; j++) { d = d + j; ask (j === 1) { banish; } }
			out = d;
		}
		tell(out);`,
		// Leaving loops in the middle, also by faltering.
		`mortal keep = float[1];
		ritual f(n: number): vector falters vector {
			mortal v = float[2];
			chant (yes) {
				v = v + 1;
				chant (immortal x of [1, 2, 3]) { v = v + x; ask (v[0] > n * 2) { falter v; } ask (v[1] > n) { give v; } }
			}
			give v;
		}
		chant (mortal i = 0; i < 12; i++) {
			mortal r = f(i) salvage (why) { keep = why; continue; }
			r = r + f(3) salvage r;
			keep = keep + r[0];
			chant (mortal k = 0; k < 2; k++) { keep = keep * 1; }
		}
		tell(keep);`,
		// Other rituals calculate in the middle of a loop.
		`mortal shared = float[2, 2] + 1; mortal log = "";
		ritual tick() { chant (mortal i = 0; i < 5; i++) { slumber(1); shared = shared + 1; log = log + i; chant (mortal k = 0; k < 3; k++) { shared = shared * 1; } } }
		ritual busy(): vector { mortal v = float[8]; chant (mortal i = 0; i < 400000; i++) { v = v + 1; } give v; }
		coven { tick(); immortal v = busy(); }; tell(v[0] === 400000, log.length, shared);`,
		// A loop that was left early, and then its archetype gets a new part.
		`archetype Box { m: matrix, s: words }
		ritual make(n: number): Box { mortal b = evoke Box { m: float[2, 2], s: "" }; chant (yes) { b = evoke Box { m: float[2, 2] + n, s: "s" + n }; give b; } give b; }
		ritual f(): Box {
			mortal b = make(0);
			chant (mortal i = 1; i < 9; i++) { immortal old = sum(b.m); b = make(i); b.m = b.m * 2 + old; b.s = b.s + i; immortal junk = float[9] + 7; }
			give b;
		}
		tell(f());`,
		// Rituals that wait keep their variables.
		`ritual w(n: number): vector {
			mortal v = float[2];
			chant (mortal i = 0; i < n; i++) {
				chant (mortal j = 0; j < 3; j++) { immortal s = "x" + j; immortal t = v + s.length; v = t; }
				slumber(1);
				immortal words = ["a", "b"]; v += words.length;
			}
			give v;
		}
		immortal all = coven (immortal n of [1, 2, 3]) w(n); tell(all);`,
	} {
		t.Log(sameWithRegions(t, src))
	}
}

func TestRandomRegions(t *testing.T) {
	count, _ := strconv.Atoi(os.Getenv("RITUAL_SEEDS")) // for a longer search
	count = max(count, 150)
	var ended atomic.Int64
	var wg sync.WaitGroup
	for part := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for seed := part; seed < count && !t.Failed(); seed += 4 {
				g := &randomProgram{r: rand.New(rand.NewPCG(uint64(seed), 7))}
				if out := sameWithRegions(t, g.program()); !strings.Contains(out, "Error") {
					ended.Add(1)
				}
			}
		}()
	}
	wg.Wait()
	t.Log(ended.Load(), "programs ran to their end")
}

// randomProgram writes programs that move matrices around in nested loops.
type randomProgram struct {
	r     *rand.Rand
	b     strings.Builder
	n     int      // variables so far
	vars  []string // names of matrices, words and boxes
	words []string
	boxes []string
	depth int
}

func (g *randomProgram) pick(list ...string) string { return list[g.r.IntN(len(list))] }

func (g *randomProgram) value() string {
	if g.depth > 3 {
		return g.pick(g.vars...)
	}
	g.depth++
	defer func() { g.depth-- }()
	switch g.r.IntN(14) {
	case 12:
		return g.pick(g.boxes...) + ".m"
	case 0:
		return "float[2, 2]"
	case 1:
		return "(" + g.value() + " @ " + g.value() + ")"
	case 2:
		return "(" + g.value() + g.pick(" + ", " - ", " * ") + g.value() + ")"
	case 3:
		return "tanh(" + g.value() + ")"
	case 4:
		return "box.m"
	case 5:
		return "list[" + g.pick("0", "1", "list.length - 1") + "]"
	case 6:
		return "f(" + g.value() + ", " + g.pick("0", "1", "2") + ")"
	case 7:
		return "(ok(k) ? " + g.value() + " : " + g.value() + ")"
	case 8:
		return "evoke Box { m: " + g.value() + ", s: " + g.pick(g.words...) + ", v: [1, 2] }.m"
	}
	return g.pick(g.vars...)
}

func (g *randomProgram) block(n int) {
	vars, words, boxes := len(g.vars), len(g.words), len(g.boxes)
	g.b.WriteString("{\n")
	for range n {
		g.stmt()
	}
	g.b.WriteString("}\n")
	g.vars, g.words, g.boxes = g.vars[:vars], g.words[:words], g.boxes[:boxes]
}

func (g *randomProgram) box() string {
	switch g.r.IntN(4) {
	case 0:
		return g.pick(g.boxes...)
	case 1:
		return "fb(" + g.value() + ")"
	}
	return "evoke Box { m: " + g.value() + ", s: " + g.pick(append(g.words, `"w" + k`)...) + ", v: [k] }"
}

func (g *randomProgram) stmt() {
	line := func(format string, args ...any) { fmt.Fprintf(&g.b, format+"\n", args...) }
	g.n++
	nested := strings.Count(g.b.String(), "{")-strings.Count(g.b.String(), "}") > 4
	switch k := g.r.IntN(22); {
	case k == 17:
		line("mortal b%d = %s;", g.n, g.box())
		g.boxes = append(g.boxes, fmt.Sprintf("b%d", g.n))
	case k == 18:
		line("%s = %s;", g.pick(append(g.boxes, "pair.a", "boxes[0]", "boxes[boxes.length - 1]")...), g.box())
	case k == 19:
		line("%s.%s;", g.pick(append(g.boxes, "pair.a", "boxes[0]")...), g.pick("m = "+g.value(), "s = "+g.pick(append(g.words, `"w" + k`)...)))
	case k == 20:
		line(g.pick("boxes.push(%s);", "pair = evoke Pair { a: %s, n: k };"), g.box())
	case k < 2:
		v := g.value()
		line("mortal m%d = %s;", g.n, v)
		g.vars = append(g.vars, fmt.Sprintf("m%d", g.n))
	case k < 6:
		line("%s = %s;", g.pick(g.vars...), g.value())
	case k == 6:
		line("%s += tanh(%s);", g.pick(g.vars...), g.value())
	case k == 7:
		line("box.m = %s;", g.value())
	case k == 8:
		line("list.push(%s);", g.value())
	case k == 9:
		line("list[%s] = %s;", g.pick("0", "1"), g.value())
	case k == 10:
		line("mortal s%d = %s + k;", g.n, g.pick(g.words...))
		g.words = append(g.words, fmt.Sprintf("s%d", g.n))
	case k == 11:
		line("%s = %s;", g.pick(append(g.words[1:], "box.s", "gs")...), g.pick(append(g.words, "box.s", `"w" + k`)...))
	case k == 12:
		line("box = evoke Box { m: %s, s: %s, v: numbers(list[0].row(0)) };", g.value(), g.pick(g.words...))
	case k == 13:
		line("tell(%s, sum(box.m), %s, box.v.length);", g.value(), g.pick(g.words...))
	case k == 14 && !nested:
		g.b.WriteString("ask (ok(k)) ")
		g.block(1 + g.r.IntN(3))
	case k > 14 && !nested:
		switch g.r.IntN(3) {
		case 0:
			fmt.Fprintf(&g.b, "chant (mortal i%d = 0; i%d < %d; i%d++) ", g.n, g.n, 1+g.r.IntN(4), g.n)
		case 1:
			fmt.Fprintf(&g.b, "chant (mortal x%d of list) ", g.n)
			g.vars = append(g.vars, fmt.Sprintf("x%d", g.n))
			defer func(n int) { g.vars = g.vars[:n] }(len(g.vars) - 1)
			g.b.WriteString("{ k++; ask (k > limit) { banish; } ")
			g.block(1 + g.r.IntN(4))
			g.b.WriteString("}\n")
			return
		case 2:
			g.b.WriteString("chant (k % 4 !== 3) ")
		}
		g.b.WriteString("{ k++; ask (k > limit) { banish; } ")
		g.block(1 + g.r.IntN(4))
		if g.r.IntN(3) == 0 {
			g.b.WriteString("ask (ok(k + 1)) { continue; }\n")
		}
		g.b.WriteString("}\n")
	}
}

func (g *randomProgram) program() string {
	g.b.WriteString(`archetype Box { m: matrix, s: words, v: number[] }
mortal k = 0; mortal limit = 400; mortal gs = "g";
mortal box = evoke Box { m: [[1, 0.5], [0, 1]], s: "box", v: [] };
archetype Pair { a: Box, n: number }
mortal pair = evoke Pair { a: box, n: 1 };
mortal boxes = [box];
ritual fb(m: matrix): Box { mortal b = box; chant (yes) { k++; b = evoke Box { m: m + 1, s: "fb" + k, v: [] }; ask (k % 3 === 0) { give b; } } give b; }
mortal gm: matrix = [[0.1, 0.2], [0.3, 0.4]];
mortal list: matrix[] = [gm, float[2, 2] + 1];
ritual ok(n: number): thuth { give n % 3 === 1; }
`)
	g.vars, g.words, g.boxes = []string{"gm", "p"}, []string{`"lit"`, "gs"}, []string{"box"}
	g.b.WriteString("ritual f(p: matrix, d: number): matrix {\nk++; ask (k > limit || d === 0) { give p; }\n")
	body := &randomProgram{r: g.r, vars: g.vars, words: g.words, boxes: g.boxes}
	for range 6 {
		body.stmt()
	}
	g.b.WriteString(strings.NewReplacer(", 2)", ", d - 1)", ", 1)", ", d - 1)").Replace(body.b.String()))
	g.b.WriteString("give p;\n}\n")
	g.vars = []string{"gm"}
	g.n = 1000
	for range 14 {
		g.stmt()
	}
	g.b.WriteString("tell(k, gm, box.m, box.s, gs, list.length); chant (immortal m of list) { tell(m); }\ntell(pair, boxes.length); chant (immortal b of boxes) { tell(b); }\n")
	return g.b.String()
}

// A training loop must not need more and more memory.
// Rituals that leave their loops early must not make the loop around their call slower and slower.
func TestLeavingLoopsEarly(t *testing.T) {
	const src = `
		immortal m = float[2, 2];
		archetype Box { n }
		ritual first(l: Box[][]): Box[]? { chant (immortal x of l) ask (x[0].n >= 0) give x.slice(0, 1); give void; }
		reveal ritual work(times): number {
			immortal l = range(400).map(n => [evoke Box { n }]);
			chant (mortal i = 0; i < times; i++) {
				first(l);
				chant (mortal j = 399; j > 0; j--) l[j] = l[j - 1];
				l[0] = [evoke Box { n: i }];
			}
			give l[399][0].n;
		}`
	start := time.Now()
	if got := run(t, src, "x.work(40000)"); got != "39600" {
		t.Errorf("got %s", got)
	}
	if d := time.Since(start); d > 5*time.Second { // it took many times as long
		t.Errorf("it took %v", d)
	}
}

func TestLoopMemory(t *testing.T) {
	src := `reveal ritual train(steps: number): number {
		mortal w = float[64, 32] + 0.01; immortal x = float[16, 64] + 1; archetypew.w = w;
		chant (mortal i = 0; i < steps; i++) {
			immortal y = tanh(x @ w); immortal grad = transpose(x) @ (y - 0.5);
			w = w - grad * 0.001; archetypew.w = w + 0; archetypew.note = "step";
			w -= grad * 0.0001;
		}
		give sum(w) + sum(archetypew.w);
	}
	archetype R { w: matrix, note: words }
	mortal archetypew = evoke R { w: float[1, 1], note: "" };`
	program := load(t, src, host.Options{MaxMemory: 4 << 20})
	if _, err := program.Call(context.Background(), "train", 20000); err != nil {
		t.Fatal(err)
	}
}

func TestLearning(t *testing.T) {
	src, err := os.ReadFile("../examples/neurons.rit")
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, string(src), ""); !strings.HasSuffix(got, "step 3000: error 0.01\nmiddle: inside\ncorner: outside") {
		t.Error(got)
	}
}
