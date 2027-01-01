package compiler

import (
	"bytes"
	"context"
	"image"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"ritual/gpu"
	"ritual/host"
)

// strict counts operations and copies back, and notes operations that the card refuses.
type strict struct {
	*gpu.Card
	works, refused, reads int
}

func (s *strict) Work(ctx context.Context, job *host.Work) bool {
	s.works++
	ok := s.Card.Work(ctx, job)
	if !ok {
		s.refused++
	}
	return ok
}

func (s *strict) Read(held any, to []byte) error {
	s.reads++
	return s.Card.Read(held, to)
}

// Every operation has a line that begins with a value that is newer on the card.
const cardOperations = `
immortal n = 12;
immortal m = normal(1, n, n) / 4;
immortal w = normal(2, n, n) / 4;
ritual fresh(): float[,] { give m @ w; } // on the card
ritual show(name: words, x: float[]): void { tell(name, x); }
ritual flat(name: words, x: float[,]): void { tell(name, x.shape, x.reshape(x.length)); }
tell("matmul", fresh().reshape(144));
flat("odd", normal(3, 7, 5) @ normal(4, 5, 9));
flat("one", normal(3, 1, 5) @ normal(4, 5, 1));
immortal three = normal(5, 3, 6, 4);
tell("batches", (three @ normal(6, 3, 4, 5)).reshape(90));
tell("shared", (three @ normal(6, 4, 7)).reshape(126));
flat("+", fresh() + w);
flat("-", w - fresh());
flat("*", fresh() * fresh());
flat("/", fresh() / (w + 10));
flat("+ number", fresh() + 2);
flat("number -", 2 - fresh());
flat("number /", 2 / fresh());
flat("wide row", fresh() + m.row(1));
flat("wide column", fresh() * sum(m, 1).reshape(n, 1));
flat("both wide", sum(fresh(), 1).reshape(n, 1) - sum(fresh(), 0));
flat("<", fresh() < w);
flat(">=", fresh() >= 0.1);
flat("minus", -fresh());
flat("abs", abs(fresh()));
flat("sqrt", sqrt(abs(fresh())));
flat("exp", exp(fresh()));
flat("log", log(abs(fresh()) + 0.1));
flat("tanh", tanh(fresh() * 5));
flat("sin", sin(fresh()));
flat("cos", cos(fresh()));
flat("sigmoid", sigmoid(fresh()));
flat("silu", silu(fresh()));
flat("gelu", gelu(fresh()));
flat("relu", relu(fresh()));
flat("softplus", softplus(fresh()));
flat("elu", elu(fresh()));
flat("leakyRelu", leakyRelu(fresh(), 0.1));
flat("clamp", clamp(fresh(), -0.2, 0.3));
flat("**", abs(fresh()) ** 1.5);
flat("square", fresh() ** 2);
flat("cube", fresh() ** 3);
flat("copy", fresh().copy());
flat("reshape", fresh().reshape(6, 24));
show("row", fresh().row(3));
flat("slice", fresh().slice(2, 5));
flat("transpose", transpose(fresh()));
flat("odd transpose", transpose(normal(3, 9, 17) @ normal(4, 17, 21)));
tell("transpose 3", transpose(normal(3, 3, 9, 17) @ normal(4, 17, 5)).reshape(135));
tell("permute", permute(fresh().reshape(3, 4, 12), 2, 0, 1).reshape(144));
flat("where", where(fresh() > 0, fresh(), w));
flat("where wide", where(m.row(2) > 0, fresh(), w.row(1)));
flat("join 0", join(fresh(), w, 0));
flat("join 1", join(fresh(), w.reshape(12, 12), 1));
flat("take", take(fresh(), [3, 0, 11, 3]));
show("sum 0", sum(fresh(), 0));
show("mean 1", mean(fresh(), 1));
show("max -1", max(fresh(), -1));
show("min 0", min(fresh(), 0));
tell("whole", sum(fresh()), mean(fresh()), max(fresh()), min(fresh()));
flat("softmax", softmax(fresh()));
flat("logSoftmax", logSoftmax(fresh()));
tell("argmax", argmax(fresh()), argmax(fresh().row(2)));
tell("crossEntropy", crossEntropy(fresh(), [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11]));
flat("rmsNorm", rmsNorm(fresh()));
flat("layerNorm", layerNorm(fresh()));
flat("attention", attention(fresh(), m, w));
// numbers go back and forth
mortal x = fresh();
x[1, 2] = 100;
flat("changed", x + 1);
x += w;
flat("in place", x);
immortal y = x + 1;
x *= 2;
flat("before", y);
flat("after", x);
immortal kept: float[,][] = [];
chant (mortal i = 0; i < 300; i++) { // sweeps move lists
  immortal z = fresh() + i;
  ask (i % 50 === 0) kept.push(z);
}
chant (immortal k of kept) flat("kept", k);
// places where a list is only needed later
mortal shrinking = m;
mortal steps = 0;
chant (Math.abs(shrinking[0, 0]) > 0.0001 && steps < 9) { shrinking = shrinking @ w; steps++; }
tell("condition", steps, shrinking[0, 0]);
immortal results = [m @ w, w @ m];
mortal found = 0;
chant (immortal i := range(2)) { immortal y = results[i]; found += y[1, 2]; }
chant (immortal y of [m @ m, w @ w]) found += y[2, 1];
tell("inside", found);
ritual corner(x: float[,]): number { give x[0, 0] + x[1, 1]; }
ritual inner(): number { mortal x = m; mortal sum_ = 0; chant (immortal i := range(4)) { sum_ += corner(x); x = x @ w; ask (i > 1) { sum_ += x[3, 3]; } } give sum_; }
tell("inner", inner(), corner(fresh()));
ritual until(): number {
  mortal x = m;
  mortal steps = 0;
  chant (Math.abs(x[0, 0]) > 0.0001 && steps < 9) { x = x @ w; steps++; }
  give steps * 100 + x[0, 0];
}
ritual among(all: float[,][]): number {
  mortal found = 0;
  chant (immortal i := range(all.length)) { immortal y = all[i]; found += y[1, 2]; }
  chant (immortal y of all) found += y[2, 1];
  chant (immortal i, y of all) { chant (immortal v of y.row(i)) found += v; }
  give found;
}
tell("until", until());
ritual crossed<T>(x: T, i): number { immortal y = x @ w; give y[i, 2] + y[2, i]; } // the result reads its own list
tell("crossed", crossed(m, 1), [1, 2, 3].map(i => crossed(m, i)), crossed(w, 4) + crossed(m, 5));
tell("among", among([m @ w, w @ m, m @ m]));
archetype Net { weights: float[,], bias: float[] }
immortal net = evoke Net { weights: m @ w, bias: (m @ w).row(0) };
net.weights[0, 0] = 5;
tell("fields", net.weights[0, 0], net.weights[0, 1], net.bias[1], sum(net.weights));
immortal alias = net.weights;
alias[0, 1] = 7;
tell("alias", net.weights[0, 1], sum(net.weights @ w), alias.row(0)[1]);
immortal picked = ((m @ w) + 1)[2, 3] + (m @ w).row(2)[3];
tell("picked", picked);
mortal t = m @ w;
immortal old = t;
t += old @ w;
t[2, 2] += 1;
tell("aliases", old[2, 2], t[2, 2], sum(old), sum(t));
tell("json", (m @ w).row(1));
ritual twice(x: float[,], times: number): float[,] {
  mortal out = x;
  mortal left = times;
  chant (left > 0) { out = out @ w; left--; }
  give out;
}
flat("ritual", twice(m, 3));
immortal first = twice(m, 1);
mortal total = 0;
chant (immortal v of first.row(0)) total += v;
tell("chant", total, first[0, 1] + first[2, 3], ` + "`${first[4, 5] > 0}`" + `);
`

const cardTransformer = `
immortal wide = 32;
immortal long = 16;
immortal heads = 8;
immortal q = normal(1, wide, wide) / 23;
immortal k = normal(2, wide, wide) / 23;
immortal v = normal(3, wide, wide) / 23;
immortal o = normal(4, wide, wide) / 23;
immortal up = normal(5, wide, wide * 4) / 23;
immortal down = normal(6, wide * 4, wide) / 45;
immortal words_ = normal(7, 64, wide);
ritual split(x: float[,]): float[,,] { give permute(x.reshape(long, heads, wide / heads), 1, 0, 2); }
ritual layer(x: float[,]): float[,] {
  immortal n = rmsNorm(x);
  immortal seen = attention(split(n @ q), split(n @ k), split(n @ v), past(long));
  immortal y = x + permute(seen, 1, 0, 2).reshape(long, wide) @ o;
  immortal m = rmsNorm(y);
  give y + gelu(m @ up) @ down;
}
ritual pass(seed: number): number {
  mortal x = normal(seed, long, wide);
  chant (immortal i := range(6)) x = layer(x);
  immortal out = rmsNorm(x) @ transpose(words_);
  give argmax(out.row(long - 1));
}
tell(pass(1), pass(2), sum(layer(normal(1, long, wide))));
`

// Every way back through an operation, and learning in place.
const cardLearning = `
immortal n = 12;
immortal a = normal(1, n, n) / 4;
immortal b = normal(2, n, n) / 4;
immortal line = normal(3, n) / 4;
immortal cube = normal(4, 3, 4, n) / 4;
archetype Net { w: float[,], bias: float[], rows: float[,][], scale: number }
ritual net(): Net { give evoke Net { w: normal(5, n, n) / 4, bias: normal(6, n) / 4, rows: [normal(7, n, n) / 4, normal(8, n, n) / 4], scale: 2 }; }
ritual seen(name: words, g: float[,]): void { tell(name, g.reshape(g.length)); }
ritual by(x: float[,], how: number): number {
  immortal y = x @ b;
  divine (how) {
    0 => give sum(y * a);
    1 => give sum((y + line) * y);
    2 => give mean(y - x / (a + 9));
    3 => give sum(exp(y) + log(y * y + 1) + sqrt(y * y + 1));
    4 => give sum(tanh(y) * sigmoid(y) + relu(y) * gelu(y));
    5 => give sum(silu(y) + softplus(y) * elu(y) + sin(y) * cos(y) + erf(y) + abs(y));
    6 => give sum(softmax(y) * a);
    7 => give sum(logSoftmax(y) * a);
    8 => give crossEntropy(y, [3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5, 8]);
    9 => give sum(transpose(y) @ y);
    10 => give sum(permute(y.reshape(3, 4, n), 2, 0, 1) * permute(cube, 2, 0, 1));
    11 => give sum(where(a > 0, y, y * 2));
    12 => give sum(sum(y, 0) * line) + sum(mean(y, 1) * line) + sum(max(y, 1)) + sum(min(y, 0));
    13 => give sum(join(y, a, 1) @ join(a, y, 0));
    14 => give sum(take(y, [1, 5, 5, 11]) @ a);
    15 => give sum(y.row(3) * line) + sum(y.slice(2, 6) @ a);
    16 => give y[1, 2] * y[3, 4] + max(y) + min(y);
    17 => give sum(clamp(y, -0.2, 0.3) + leakyRelu(y, 0.1) + (y * y + 1) ** 1.5);
    18 => give sum((y.reshape(3, 4, n) @ b) * cube);
    19 => give sum(y.reshape(3, 4, n) @ cube.reshape(3, n, 4));
    20 => give sum(y @ line) + sum(line @ y) + line @ y.row(2);
    21 => { immortal s = sum(y); give sum(y * s + s / (y * y + 1) - s) + sum(y / (s * s + 1)); }
    22 => { mortal z = y; chant (immortal i := range(3)) z = tanh(z @ b) + z; give sum(z.copy() * a); }
    23 => give sum(max(y, 0).reshape(1, n) * line) + sum(mean(y, 1).reshape(n, 1) * y);
    else => give sum(-y);
  }
}
chant (immortal how := range(25)) {
  mortal value = 0;
  immortal g = gradient(value = by(a, how));
  tell(how, value);
  seen("slope", g);
}
ritual loss(net: Net, x: float[,], right: number[]): number {
  mortal y = x @ net.w + net.bias;
  chant (immortal r of net.rows) y = rmsNorm(gelu(y @ r) + y);
  give crossEntropy(y * net.scale, right);
}
ritual learn(decay: number): void {
  immortal it = net();
  immortal first = zeros(it);
  immortal second = zeros(it);
  immortal right = [3, 1, 4, 1, 5, 9, 2, 6, 5, 3, 5, 8];
  mortal value = 0;
  chant (immortal step := range(1, 9)) {
    immortal g = gradient(value = loss(it, a, right));
    ask (step % 2 === 0) descend(it, g, 0.05);
    else adam(it, g, first, second, step, 0.01, 0.9, 0.999, 0.00000001, decay);
    ask (step === 5) tell(it.bias, it.scale);
  }
  tell("learned", value, it.bias);
  seen("w", it.w);
  seen("first", first.rows[1]);
  seen("second", second.rows[0]);
  tell(second.bias);
  mortal same = a.copy();
  adam(same, same, same, same, 1, 0.1);
  seen("same", same);
}
learn(0);
learn(0.1);
`

var numberIn = regexp.MustCompile(`-?\d+(\.\d+)?(e[-+]?\d+)?`)

// near compares lines, and allows numbers to differ a bit.
func near(t *testing.T, got, want string) {
	t.Helper()
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	if len(g) != len(w) {
		t.Errorf("%d lines instead of %d:\n%s", len(g), len(w), got)
	}
	for i := range min(len(g), len(w)) {
		a, b := numberIn.FindAllString(g[i], -1), numberIn.FindAllString(w[i], -1)
		same := len(a) == len(b) && numberIn.ReplaceAllString(g[i], "#") == numberIn.ReplaceAllString(w[i], "#")
		for j := range min(len(a), len(b)) {
			x, _ := strconv.ParseFloat(a[j], 64)
			y, _ := strconv.ParseFloat(b[j], 64)
			same = same && math.Abs(x-y) <= 2e-4*max(1, math.Abs(y))
		}
		if !same {
			t.Errorf("the card:\n%.300s\nthe processor:\n%.300s", g[i], w[i])
		}
	}
}

func TestWorks(t *testing.T) { alsoOnCard(t, cardOperations+cardTransformer, 500) }

func TestLearningOnCard(t *testing.T) { alsoOnCard(t, cardLearning, 1000) }

func testdata(t *testing.T, name string) string {
	src, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// Convolutions and so on do the same as versions written by hand, gradients fit what
// happens after a small step, and recall() changes nothing.
func TestFunctions(t *testing.T) {
	for _, name := range []string{"functions.rit", "recall.rit", "packed.rit"} {
		src := testdata(t, name)
		wasm, err := Compile(src)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		if _, err := host.Load(t.Context(), wasm, host.Options{Stdout: &text}); err != nil {
			t.Fatal(err)
		}
		out := text.String()
		if strings.Count(out, "same")+strings.Count(out, "fine") < 20 {
			t.Error(out)
		}
		for _, bad := range []string{"SIZES", "DIFFERENT", "WRONG"} {
			if strings.Contains(out, bad) {
				t.Errorf("%s:\n%s", name, out)
			}
		}
		alsoOnCard(t, src, 50)
	}
}

// Shapes, text and pictures in pictures are the same on the card.
func TestDrawing(t *testing.T) { sameChants(t, testdata(t, "drawing.rit")) }

// So are shapes of many rounds where the order matters.
func TestShapes(t *testing.T) { sameChants(t, testdata(t, "shapes.rit")) }

// The card draws triangles by itself, and the processor finds the same.
func TestTriangles(t *testing.T) { sameChants(t, testdata(t, "triangles.rit")) }

func TestNeighbours(t *testing.T) { sameChants(t, testdata(t, "near.rit")) }
func TestRays(t *testing.T)       { sameChants(t, testdata(t, "rays.rit")) }

// Chants in chants become rounds of their own on the card, but only where that changes nothing.
func TestNests(t *testing.T) {
	sameChants(t, testdata(t, "nests.rit"))
	for src, want := range map[string]int{
		"chant (immortal y := range(m.rows)) chant (immortal x := range(m.columns)) m[y, x] = 1;":                    1,
		"chant (immortal y := range(2)) { immortal z = y; chant (immortal x := range(3)) m[y, x] = z; }":             1,
		"chant (immortal y := range(2)) chant (immortal x := range(3)) chant (immortal z := range(4)) m[y, x] += z;": 1,
		"chant (immortal y := range(2)) chant (immortal x := range(y)) m[y, x] = 1;":                                 0,
		"chant (immortal y := range(2)) chant (immortal x := range(1, 3)) m[y, x] = m[y, x - 1];":                    0,
		"chant (immortal y := range(2)) chant (immortal x := range(3)) { ask (x > y) banish; m[y, x] = 1; }":         0,
		"chant (immortal y := range(2)) { chant (immortal x := range(3)) m[y, x] = 1; m[y, 0] = 2; }":                0,
		"mortal n = 0; @gpu chant (immortal y := range(2)) chant (immortal x := range(3)) n += m[y, x];":             0,
	} {
		wasm, err := Compile("immortal m = matrix[2, 3]; @gpu " + src)
		if strings.HasPrefix(src, "mortal") {
			wasm, err = Compile("immortal m = matrix[2, 3]; " + src)
		}
		if err != nil {
			t.Fatal(src, err)
		}
		if got := bytes.Count(wasm, []byte("let p0 = ")); got != want {
			t.Errorf("%s: %d nests became rounds, not %d", src, got, want)
		}
	}
}

// sameChants runs a program with and without the card, which must not refuse any chant.
func sameChants(t *testing.T, src string) {
	t.Helper()
	if os.Getenv("WGPU_NATIVE_PATH") == "" {
		t.Setenv("WGPU_NATIVE_PATH", "../wgpu_native.dll")
	}
	wasm, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	var texts [2]strings.Builder
	for i := range texts {
		o := host.Options{Stdout: &texts[i], Warn: func(s string) { t.Error(s) }, Behold: func(*image.RGBA) {}}
		if i == 1 {
			if err := gpu.Default.Open(); err != nil {
				t.Skip(err)
			}
			o.Accelerator, o.AlwaysAccelerate = gpu.Default, true
		}
		if _, err := host.Load(t.Context(), wasm, o); err != nil {
			t.Fatal(err)
		}
	}
	near(t, texts[1].String(), texts[0].String())
}

func TestFunctionMistakes(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	for src, want := range map[string]string{
		`[1, 2].around(3);`: "around() finds what is near a place, and needs neighbours, not number[]",
		`immortal p = [float2(0)]; neighbours(p, 1).around(float3(0), 1);`: "around() is used like this",
		`immortal p = [float2(0)]; neighbours(p, 1).around(4);`:            "float3",
		`neighbours([1, 2], 1);`:                              "expected float3, got number",
		`immortal p = [float2(0)]; neighbours(p, 1).renew();`: "renew() is used like this",
		`archetype scene { a }`:                               "the name 'scene' is reserved for a ready-made type",
		`scene([float3(0)]).trace(float3(0));`:                "wrong number of arguments",
		`einsum("ij,jk->ik", matrix[2, 3]);`:                  "einsum() is used like this",
		`einsum("ij", matrix[2, 3]);`:                         "einsum() is used like this",
		`einsum("i1->i", matrix[2, 3]);`:                      "einsum() is used like this",
		`einsum("ii->i", matrix[2, 3]);`:                      `"ii" has 'i' twice`,
		`einsum("ij->k", matrix[2, 3]);`:                      "no side has a direction 'k'",
		`einsum("ijk->k", matrix[2, 3]);`:                     `"ijk" is for 3 direction(s), but this is float[,]`,
		`immortal s = "i->i"; einsum(s, vector[3]);`:          "einsum() is used like this",
		`recall(3);`:              "recall() is used like this",
		`recall(sum(vector[3]));`: "recall() needs a call of one of your rituals",
		`ritual f(x): number { give x; } recall(f(1));`: "recall() needs a ritual that gives a vector or matrix, but 'f' gives number",
		`cumsum(3);`:        "cumsum() works with vectors and matrices, not number",
		`clamp("a", 1, 2);`: "clamp() works with vectors and matrices, not words",
		`convolve(matrix[2, 3], float[1, 1, 1, 1]);`:        "convolve",
		`[1, 2] @ pack(matrix[2, 2], 4) @ 3;`:               "'@'",
		`pack(matrix[2, 2], 4) @ matrix[2, 2];`:             "there is no sigil '@' for packed and float[,]",
		`pack(3, 4);`:                                       "",
		`immortal p = pack(matrix[2, 2], 4); p[0];`:         "",
		`archetype packed { a: number }`:                    "the name 'packed' is reserved for matrices in few bits",
		`$packed(matrix[1, 1], int[1], float[1], 1, 1, 4);`: "no ritual is named '$packed'",
		`topK(3, 2);`: "topK",
		`$patches(float[1, 1, 1, 1], 1, 1, 1, 0);`: "no ritual is named '$patches'",
	} {
		if _, err := Compile(src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v instead of %s", src, err, want)
		}
		if err := compareCompilers(self, []selfFile{{"", src}}, false); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
	for src, want := range map[string]string{
		`einsum("ij,jk->ik", matrix[2, 3], matrix[4, 5]);`:     "einsum(): 'j' is 3 on the left and 4 on the right",
		`convolve(float[1, 2, 4, 4], float[1, 3, 2, 2]);`:      "these filters are for 3 channel(s), but there are 2",
		`convolve(float[1, 1, 4, 4], float[1, 1, 5, 2]);`:      "a part of 5 does not fit into 4",
		`convolve(float[1, 1, 4, 4], float[1, 1, 2, 2], 0.5);`: "a stride is a whole number from 1 on, not 0.5",
		`pool(matrix[4, 4], 5);`:                               "a part of 5 does not fit into 4",
		`pack(matrix[4, 4], 5);`:                               "pack() makes numbers of 4 or 8 bits, not 5",
		`matrix[2, 3] @ pack(matrix[4, 4], 4);`:                "cannot multiply rows of 3 with a packed matrix of 4 × 4",
		`float[3] @ pack(matrix[4, 4], 4);`:                    "cannot multiply rows of 3 with a packed matrix of 4 × 4",
		`take(pack(matrix[4, 4], 4), [4]);`:                    "there is no row 4 in a packed matrix of 4 × 4",
		`cumsum(matrix[4, 4], 2);`:                             "there is no direction 2",
	} {
		wasm, err := Compile(src)
		if err == nil {
			_, err = host.Load(t.Context(), wasm, host.Options{Stdout: io.Discard})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v instead of %s", src, err, want)
		}
	}
}

func alsoOnCard(t *testing.T, program string, least int) {
	t.Helper()
	if os.Getenv("WGPU_NATIVE_PATH") == "" {
		t.Setenv("WGPU_NATIVE_PATH", "../wgpu_native.dll")
	}
	if err := gpu.Default.Open(); err != nil {
		t.Skip(err)
	}
	wasm, err := Compile(program)
	if err != nil {
		t.Fatal(err)
	}
	run := func(o host.Options) string {
		var out strings.Builder
		o.Stdout = &out
		if _, err := host.Load(t.Context(), wasm, o); err != nil {
			t.Error(err)
		}
		return out.String()
	}
	want := run(host.Options{})
	for _, always := range []bool{true, false} {
		card := &strict{Card: gpu.Default}
		near(t, run(host.Options{Accelerator: card, AlwaysAccelerate: always}), want)
		t.Log(card.works, "operations")
		if card.refused > 0 || always && card.works < least {
			t.Errorf("%d operations went to the card, which refused %d: %v", card.works, card.refused, gpu.LastError())
		}
	}
}

// In between, everything of a transformer stays on the card.
func TestFewCopies(t *testing.T) {
	if os.Getenv("WGPU_NATIVE_PATH") == "" {
		t.Setenv("WGPU_NATIVE_PATH", "../wgpu_native.dll")
	}
	if err := gpu.Default.Open(); err != nil {
		t.Skip(err)
	}
	wasm, err := Compile(strings.Replace(cardTransformer, "tell(pass(1), pass(2), sum(layer(normal(1, long, wide))));", "tell(pass(1));", 1))
	if err != nil {
		t.Fatal(err)
	}
	card := &strict{Card: gpu.Default}
	if _, err := host.Load(t.Context(), wasm, host.Options{Stdout: io.Discard, Accelerator: card, AlwaysAccelerate: true}); err != nil {
		t.Fatal(err)
	}
	if card.reads != 1 { // the row that argmax looks at
		t.Errorf("%d lists were copied back", card.reads)
	}
}

func TestSelfWorks(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	for _, src := range []string{floatFunctions, cardOperations, cardTransformer, cardLearning, testdata(t, "functions.rit"), testdata(t, "recall.rit"), testdata(t, "packed.rit"), testdata(t, "drawing.rit"), testdata(t, "shapes.rit"), testdata(t, "triangles.rit"),
		testdata(t, "near.rit"), testdata(t, "rays.rit"), testdata(t, "nests.rit"), testdata(t, "learning.rit"), testdata(t, "owed.rit"), testdata(t, "rounded.rit")} {
		for _, killable := range []bool{false, true} {
			if err := compareCompilers(self, []selfFile{{"", src}}, killable); err != nil {
				t.Error(err)
			}
		}
	}
}
