package compiler

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"ritual/host"
)

// A plain version of vectors and matrices, to compare with.
type plain struct {
	shape []int
	data  []float64
}

func newPlain(shape ...int) plain {
	n := 1
	for _, s := range shape {
		n *= s
	}
	return plain{slices.Clone(shape), make([]float64, n)}
}

func randomPlain(r *rand.Rand, shape ...int) plain {
	p := newPlain(shape...)
	for i := range p.data {
		p.data[i] = float64(r.IntN(9)-4) / 2 // exact in 32 bits, with many equal ones
	}
	return p
}

// at has an index of 0 where there is only one, and ignores directions in front.
func (p plain) at(index []int) float64 { return p.data[p.place(index)] }

func (p plain) place(index []int) int {
	place := 0
	index = index[len(index)-len(p.shape):]
	for i, s := range p.shape {
		place *= s
		if s > 1 {
			place += index[i]
		}
	}
	return place
}

// fill sets every value.
func (p plain) fill(f func(index []int) float64) plain {
	index := make([]int, len(p.shape))
	for i := range p.data {
		rest := i
		for d := len(index) - 1; d >= 0; d-- {
			index[d] = rest % p.shape[d]
			rest /= p.shape[d]
		}
		p.data[i] = f(index)
	}
	return p
}

func (p plain) value() any {
	floats := make([]float32, len(p.data))
	for i, x := range p.data {
		floats[i] = float32(x)
	}
	if len(p.shape) == 1 {
		return floats
	}
	return &host.Grid{Shape: p.shape, Floats: floats}
}

func (p plain) check(t *testing.T, what string, got any, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	shape, floats := []int{0}, []float32(nil)
	switch g := got.(type) {
	case float64:
		shape, floats = nil, []float32{float32(g)}
	case []float32:
		shape, floats = []int{len(g)}, g
	case *host.Grid:
		shape, floats = g.Shape, g.Floats
	}
	if !slices.Equal(shape, p.shape) {
		t.Fatalf("%s: shape %v, not %v", what, shape, p.shape)
	}
	for i, x := range p.data {
		if y := floats[i]; float32(x) != y && !(x != x && y != y) {
			t.Fatalf("%s: value %d is %v, not %v", what, i, y, float32(x))
		}
	}
}

func tensorName(rank int) string { return "float[" + strings.Repeat(",", rank-1) + "]" }

// Every operation must do the same as simple loops.
func TestTensorOperations(t *testing.T) {
	var src strings.Builder
	say := func(result int, format string, args ...any) {
		fmt.Fprintf(&src, "reveal ritual "+strings.Replace(format, ") {", "): "+tensorName(result)+" {", 1)+"\n", args...)
	}
	ops := []struct {
		name, op string
		f        func(a, b float64) float64
	}{
		{"add", "+", func(a, b float64) float64 { return a + b }}, {"sub", "-", func(a, b float64) float64 { return a - b }},
		{"mul", "*", func(a, b float64) float64 { return a * b }}, {"div", "/", func(a, b float64) float64 { return a / b }},
		{"lt", "<", func(a, b float64) float64 { return truth(a < b) }}, {"gt", ">", func(a, b float64) float64 { return truth(a > b) }},
		{"le", "<=", func(a, b float64) float64 { return truth(a <= b) }}, {"ge", ">=", func(a, b float64) float64 { return truth(a >= b) }},
	}
	for ra := 1; ra <= 4; ra++ {
		for rb := 1; rb <= 4; rb++ {
			for _, o := range ops {
				say(max(ra, rb), "%s%d%d(a: %s, b: %s) { give a %s b; }", o.name, ra, rb, tensorName(ra), tensorName(rb), o.op)
				say(max(ra, rb), "%sf%d%d(a: %s, b: %s) { give (a + 0) %s (b + 0); }", o.name, ra, rb, tensorName(ra), tensorName(rb), o.op) // may reuse memory
			}
			if ra <= 3 && rb <= 3 {
				say(max(2, ra, rb), "where%d%d(m: matrix, a: %s, b: %s) { give where(m, a, b); }", ra, rb, tensorName(ra), tensorName(rb))
			}
			if ra > 1 && (rb == 2 || rb == ra) {
				say(ra, "times%d%d(a: %s, b: %s) { give a @ b; }", ra, rb, tensorName(ra), tensorName(rb))
			}
		}
		n := tensorName(ra)
		for _, o := range ops {
			say(ra, "%sn%d(a: %s, x) { give a %s x; }", o.name, ra, n, o.op)
			say(ra, "n%s%d(x, a: %s) { give x %s a; }", o.name, ra, n, o.op)
		}
		say(ra, "take%d(a: %s, k: number[]) { give take(a, k); }", ra, n)
		say(ra, "join%d(a: %s, b: %s, k) { give join(a, b, k); }", ra, n, n)
		say(ra, "slice%d(a: %s, from, to) { give a.slice(from, to); }", ra, n)
		if ra > 1 {
			for _, f := range []string{"sum", "mean", "max", "min"} {
				say(ra-1, "%s%d(a: %s, k) { give %s(a, k); }", f, ra, n, f)
			}
			say(ra-1, "row%d(a: %s, i) { give a.row(i); }", ra, n)
			say(ra, "transpose%d(a: %s) { give transpose(a); }", ra, n)
			names := strings.Join([]string{"a", "b", "c", "d"}[:ra], ", ")
			say(ra, "permute%d(m: %s, %s) { give permute(m, %s); }", ra, n, names, names)
		}
	}
	p := load(t, src.String(), host.Options{})
	ctx := context.Background()
	r := rand.New(rand.NewPCG(1, 2))
	// two shapes that fit each other
	shapes := func(ra, rb int) (a, b, out []int) {
		n := max(ra, rb)
		a, b, out = make([]int, n), make([]int, n), make([]int, n)
		for i := range n {
			s := []int{0, 1, 2, 3, 4, 5, 7, 9}[r.IntN(8)]
			a[i], b[i], out[i] = s, s, s
			switch r.IntN(4) {
			case 0:
				a[i] = 1
			case 1:
				b[i] = 1
			}
			if n-i > ra {
				a[i], b[i] = 1, s
			}
			if n-i > rb {
				b[i], a[i] = 1, s
			}
		}
		return a[n-ra:], b[n-rb:], out
	}
	rounds := 6
	if testing.Short() {
		rounds = 2
	}
	for range rounds {
		for ra := 1; ra <= 4; ra++ {
			for rb := 1; rb <= 4; rb++ {
				for _, o := range ops {
					sa, sb, so := shapes(ra, rb)
					a, b := randomPlain(r, sa...), randomPlain(r, sb...)
					want := newPlain(so...).fill(func(i []int) float64 { return o.f(a.at(i), b.at(i)) })
					for _, name := range []string{o.name, o.name + "f"} {
						name := fmt.Sprintf("%s%d%d", name, ra, rb)
						got, err := p.Call(ctx, name, a.value(), b.value())
						want.check(t, fmt.Sprint(name, sa, sb), got, err)
					}
				}
				if ra <= 3 && rb <= 3 {
					sa, sb, so := shapes(ra, rb)
					for len(so) < 2 {
						so = append([]int{3}, so...)
					}
					m := randomPlain(r, so[len(so)-2:]...).fill(func([]int) float64 { return float64(r.IntN(2)) })
					a, b := randomPlain(r, sa...), randomPlain(r, sb...)
					want := newPlain(so...).fill(func(i []int) float64 {
						if m.at(i) != 0 {
							return a.at(i)
						}
						return b.at(i)
					})
					got, err := p.Call(ctx, fmt.Sprintf("where%d%d", ra, rb), m.value(), a.value(), b.value())
					want.check(t, fmt.Sprint("where", m.shape, sa, sb), got, err)
				}
				if ra > 1 && (rb == 2 || rb == ra) {
					sa := make([]int, ra)
					for i := range sa {
						sa[i] = r.IntN(6)
					}
					sb := []int{sa[ra-1], r.IntN(20)}
					if rb > 2 {
						sb = append(slices.Clone(sa[:ra-2]), sb...)
					}
					a, b := randomPlain(r, sa...), randomPlain(r, sb...)
					so := append(slices.Clone(sa[:ra-1]), sb[rb-1])
					want := newPlain(so...).fill(func(i []int) float64 {
						sum, ia, ib := 0.0, slices.Clone(i), slices.Clone(i)
						for k := range sa[ra-1] {
							ia[ra-1], ib[ra-2] = k, k
							sum += a.at(ia) * b.at(ib)
						}
						return sum
					})
					got, err := p.Call(ctx, fmt.Sprintf("times%d%d", ra, rb), a.value(), b.value())
					want.check(t, fmt.Sprint("times", sa, sb), got, err)
				}
			}
			shape := make([]int, ra)
			for i := range shape {
				shape[i] = 1 + r.IntN(6)
			}
			a := randomPlain(r, shape...)
			for _, o := range ops {
				got, err := p.Call(ctx, fmt.Sprintf("%sn%d", o.name, ra), a.value(), 1.5)
				newPlain(shape...).fill(func(i []int) float64 { return o.f(a.at(i), 1.5) }).check(t, o.name+" number", got, err)
				got, err = p.Call(ctx, fmt.Sprintf("n%s%d", o.name, ra), 1.5, a.value())
				newPlain(shape...).fill(func(i []int) float64 { return o.f(1.5, a.at(i)) }).check(t, "number "+o.name, got, err)
			}
			with := func(i []int, d, x int) []int { i = slices.Clone(i); i[d] = x; return i }
			resized := func(d, s int) plain { return newPlain(with(shape, d, s)...) }
			d := r.IntN(ra)
			b := randomPlain(r, with(shape, d, r.IntN(4))...)
			k := d
			if r.IntN(2) == 0 {
				k = d - ra
			}
			got, err := p.Call(ctx, fmt.Sprintf("join%d", ra), a.value(), b.value(), k)
			resized(d, shape[d]+b.shape[d]).fill(func(i []int) float64 {
				if i[d] < shape[d] {
					return a.at(i)
				}
				return b.data[b.placeOf(with(i, d, i[d]-shape[d]))]
			}).check(t, fmt.Sprint("join", shape, b.shape, k), got, err)
			places := []float64{}
			for range r.IntN(5) {
				places = append(places, float64(r.IntN(shape[0])))
			}
			got, err = p.Call(ctx, fmt.Sprintf("take%d", ra), a.value(), places)
			resized(0, len(places)).fill(func(i []int) float64 { return a.at(with(i, 0, int(places[i[0]]))) }).check(t, "take", got, err)
			from := r.IntN(shape[0])
			got, err = p.Call(ctx, fmt.Sprintf("slice%d", ra), a.value(), from, 99)
			resized(0, shape[0]-from).fill(func(i []int) float64 { return a.at(with(i, 0, i[0]+from)) }).check(t, "slice", got, err)
			if ra == 1 {
				continue
			}
			got, err = p.Call(ctx, fmt.Sprintf("row%d", ra), a.value(), from)
			newPlain(shape[1:]...).fill(func(i []int) float64 { return a.at(append([]int{from}, i...)) }).check(t, "row", got, err)
			order := r.Perm(ra)
			args := []any{a.value()}
			var turned []int
			for _, o := range order {
				args = append(args, o)
				turned = append(turned, shape[o])
			}
			got, err = p.Call(ctx, fmt.Sprintf("permute%d", ra), args...)
			newPlain(turned...).fill(func(i []int) float64 {
				back := make([]int, ra)
				for j, o := range order {
					back[o] = i[j]
				}
				return a.at(back)
			}).check(t, fmt.Sprint("permute", shape, order), got, err)
			swapped := slices.Clone(shape)
			swapped[ra-1], swapped[ra-2] = swapped[ra-2], swapped[ra-1]
			got, err = p.Call(ctx, fmt.Sprintf("transpose%d", ra), a.value())
			newPlain(swapped...).fill(func(i []int) float64 {
				i = slices.Clone(i)
				i[ra-1], i[ra-2] = i[ra-2], i[ra-1]
				return a.at(i)
			}).check(t, "transpose", got, err)
			for name, f := range map[string]func(list []float64) float64{
				"sum": total, "mean": func(l []float64) float64 { return total(l) / float64(len(l)) }, "max": slices.Max[[]float64], "min": slices.Min[[]float64],
			} {
				got, err = p.Call(ctx, fmt.Sprintf("%s%d", name, ra), a.value(), k)
				want := newPlain(slices.Delete(slices.Clone(shape), d, d+1)...).fill(func(i []int) float64 {
					var list []float64
					for x := range shape[d] {
						list = append(list, a.at(slices.Insert(slices.Clone(i), d, x)))
					}
					return f(list)
				})
				if name == "mean" { // rounded once or twice
					g, _ := got.(*host.Grid)
					floats, _ := got.([]float32)
					if g != nil {
						floats = g.Floats
					}
					for i, x := range want.data {
						if err == nil && math.Abs(float64(floats[i])-x) < 1e-6 {
							want.data[i] = float64(floats[i])
						}
					}
				}
				want.check(t, fmt.Sprint(name, shape, k), got, err)
			}
		}
	}
}

// placeOf is place for a grid whose sizes are not repeated.
func (p plain) placeOf(index []int) int {
	place := 0
	for i, s := range p.shape {
		place = place*s + index[i]
	}
	return place
}

func truth(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func total(list []float64) (sum float64) {
	for _, x := range list {
		sum += x
	}
	return sum
}

// Functions must be close to the exact values, everywhere.
func TestActivations(t *testing.T) {
	sigmoid := func(x float64) float64 { return 1 / (1 + math.Exp(-x)) }
	for _, f := range []struct {
		name  string
		limit float64
		exact func(float64) float64
		off   float64 // allowed, as a part of max(1, |value|)
	}{
		{"sin(x)", 100, math.Sin, 2e-7}, {"cos(x)", 100, math.Cos, 2e-7}, {"erf(x)", 6, math.Erf, 3e-7},
		{"gelu(x)", 12, func(x float64) float64 { return x * 0.5 * math.Erfc(-x/math.Sqrt2) }, 6e-7},
		{"silu(x)", 80, func(x float64) float64 { return x * sigmoid(x) }, 5e-7},
		{"softplus(x)", 200, func(x float64) float64 { return max(x, 0) + math.Log1p(math.Exp(-math.Abs(x))) }, 4e-7},
		{"elu(x)", 80, func(x float64) float64 {
			if x > 0 {
				return x
			}
			return math.Expm1(x)
		}, 3e-7},
		{"leakyRelu(x)", 100, func(x float64) float64 { return max(x, 0) + 0.01*min(x, 0) }, 1e-7},
		{"floor(x)", 100, math.Floor, 0}, {"round(x)", 100, func(x float64) float64 { return math.Floor(x + 0.5) }, 0},
		{"clamp(x, -2, 3)", 100, func(x float64) float64 { return min(max(x, -2), 3) }, 0},
		{"x ** 3", 50, func(x float64) float64 { return x * x * x }, 4e-7}, {"abs(x) ** 0.5", 100, func(x float64) float64 { return math.Sqrt(math.Abs(x)) }, 1e-6},
	} {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			p := load(t, "reveal ritual f(x: vector): vector { give "+f.name+"; }", host.Options{})
			in := []float32{0, 1, -1, 0.5, -0.5, 1.5, -1.5, 2.5, 1e-10, -1e-10, float32(f.limit), -float32(f.limit)}
			for range 100001 {
				in = append(in, float32((rand.Float64()*2-1)*f.limit))
			}
			out, err := p.Call(context.Background(), "f", in)
			if err != nil {
				t.Fatal(err)
			}
			worst := 0.0
			for i, y := range out.([]float32) {
				want := f.exact(float64(in[i]))
				off := math.Abs(float64(y)-want) / max(1, math.Abs(want))
				if !(off <= f.off) {
					t.Fatalf("f(%v) = %v, not %v", in[i], y, want)
				}
				worst = max(worst, off)
			}
			t.Logf("at most %.1e off", worst)
		})
	}
}

// Rounding to 16 bits must be exact: in a program, in Go and in JavaScript.
func TestHalves(t *testing.T) {
	src := `reveal ritual round(v: vector): half[] { give halves(v); }
reveal ritual same(v: half[]): half[] { give v; }
reveal ritual each(v: vector): half[] { immortal h: half[] = []; chant (immortal x of v) h.push(x); give h; }
reveal ritual differ(v: vector, h: half[]): number { mortal n = 0; immortal own = halves(v); chant (mortal i = 0; i < v.length; i++) { ask (own[i] !== h[i] && own[i] === own[i]) n++; } give n; }`
	p := load(t, src, host.Options{})
	value := func(h int) float64 { // of the bits, as the standard says
		e, m := h>>10, float64(h&1023)
		if e == 0 {
			return m * math.Pow(2, -24)
		}
		return (1 + m/1024) * math.Pow(2, float64(e-15))
	}
	nearest := func(x float64) float64 { // the even one of two that are equally close
		a := math.Abs(x)
		low, high := 0, 31<<10 // the last one stands for infinity
		for high-low > 1 {
			if mid := (low + high) / 2; value(mid) <= a {
				low = mid
			} else {
				high = mid
			}
		}
		if d := cmp.Compare(a-value(low), value(high)-a); d > 0 || d == 0 && low%2 == 1 {
			low = high
		}
		v := value(low)
		if low == 31<<10 {
			v = math.Inf(1)
		}
		return math.Copysign(v, x)
	}
	var in []float32
	for h := range 31 << 10 {
		v, next := value(h), value(h+1)
		middle := float32((v + next) / 2)
		in = append(in, float32(v), float32(-v), middle, -middle, math.Nextafter32(middle, 0), math.Nextafter32(middle, 1e9))
	}
	in = append(in, float32(math.Inf(1)), float32(math.Inf(-1)), 1e30, 1e-40, -1e-40)
	for range 50000 {
		in = append(in, float32(math.Exp(rand.Float64()*34-20)))
	}
	for _, name := range []string{"round", "same", "each"} {
		out, err := p.Call(context.Background(), name, in)
		if err != nil {
			t.Fatal(err)
		}
		for i, y := range out.([]float32) {
			if want := float32(nearest(float64(in[i]))); y != want || math.Signbit(float64(y)) != math.Signbit(float64(want)) {
				t.Fatalf("%s: %v became %v, not %v", name, in[i], y, want)
			}
		}
	}
	got := run(t, src, `(() => { const v = new Float32Array(200000), b = new Uint32Array(v.buffer);
		for (let i = 0; i < v.length; i++) b[i] = i % 2 ? Math.random() * 2 ** 32 : 0x33000000 + i * 1200;
		const out = x.round(v), back = x.same(out); return [x.differ(v, v), out.length, back.every((y, i) => Object.is(y, out[i]))]; })()`)
	if got != "[0,200000,true]" {
		t.Error(got)
	}
}

func TestNewTypes(t *testing.T) {
	src := `mortal h: half = 0.1; tell(h, h === 0.1, h * 1); h += 1/3; tell(h); immortal hs: half[] = [0.1, 1/3, 65504, 65520, 6e-8, 2049]; tell(hs, hs[1]);
mortal t: tiny = 127; t++; tell(t); t = -129.9; tell(t); immortal ts: tiny[] = [128, -1, 3.9]; ts[1]--; ts.push(300); tell(ts, ts.length, ts.pop());
archetype Q { h: half, t: tiny, m: half[,], q: tiny[,], s: tiny[] }
immortal q = evoke Q { h: 0.1, t: -5, m: [[0.1, 0.2]], q: [[-1], [5]], s: [7] }; tell(q); immortal text = imprint(json, q); tell(text);
immortal back: Q = reveal(json, text) salvage (why) { doom why; }; tell(back.m, back.q.shape, back.s, back.h);
ritual bad(text: words): tiny[] falters words { give reveal(json, text); } bad("[1, 128]") salvage (why) { tell(why); };
tell(hs * 2, ts @ ts, floats(q.q) @ q.m, tinies(q.m * 10), halves([1, 2]), q.q.row(1));
mortal deep = byte[2, 1, 2, 1, 2]; deep[1, 0, 1, 0, 1] = 9; deep[0, 0, 0, 0, 0]--; tell(deep.shape, deep.row(1).row(0).row(1), sum(deep), deep.reshape(8));
tell(uniform(1, 3), normal(2, 3), uniform(1, 2, 2), dropout(uniform(1, 6) + 1, 0.5, 2));`
	want := `0.1 false 0.0999755859375
0.4333
0.1,0.3333,65504,Infinity,6e-8,2048 0.3333
-128
127
-128,-2,3,44 4 44
h = 0.1
t = -5
m = [[0.1, 0.2]]
q = [[-1], [5]]
s = [7]
{"h":0.1,"t":-5,"m":[[0.1,0.2]],"q":[[-1],[5]],"s":[7]}
0.1,0.2 2,1 7 0.1
[1]: expected a tiny (-128 to 127)
0.19995117,0.6665039,131008,Infinity,1.1920929e-7,4096 16397 -0.099975586,-0.19995117
0.49987793,0.99975586 0,1 1,2 5
2,1,2,1,2 0,9 264 255,0,0,0,0,0,0,9`
	if got := sameWithRegions(t, src); !strings.HasPrefix(run(t, src, ""), want) || !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s", got)
	}
}

// Random numbers have to be spread as they should.
func TestRandomTensors(t *testing.T) {
	p := load(t, `reveal ritual u(seed): vector { give uniform(seed, 200000); } reveal ritual n(seed): vector { give normal(seed, 200001); }`, host.Options{})
	for _, name := range []string{"u", "n"} {
		out, err := p.Call(context.Background(), name, 12)
		if err != nil {
			t.Fatal(err)
		}
		list := out.([]float32)
		other, _ := p.Call(context.Background(), name, 13)
		var sum, squares, fourth, below, with, next float64
		for i, x32 := range list {
			x := float64(x32)
			if name == "u" && (x < 0 || x >= 1) {
				t.Fatalf("%v is not from 0 to 1", x)
			}
			if name == "u" {
				x = (x - 0.5) * math.Sqrt(12)
			}
			sum += x
			squares += x * x
			fourth += x * x * x * x
			below += truth(x < -1)
			with += x * float64(other.([]float32)[i])
			next += x * float64(list[(i+1)%len(list)])
		}
		n := float64(len(list))
		kurtosis, tail := 3.0, 0.1587
		if name == "u" {
			kurtosis, tail = 1.8, 0.5-0.5/math.Sqrt(3)
		}
		if math.Abs(sum/n) > 0.01 || math.Abs(squares/n-1) > 0.015 || math.Abs(fourth/n-kurtosis) > 0.12 || math.Abs(below/n-tail) > 0.005 || math.Abs(with/n) > 0.015 || math.Abs(next/n) > 0.015 {
			t.Errorf("%s: mean %.4f, variance %.4f, fourth %.4f, below -1 %.4f, with another seed %.4f, with the next %.4f", name, sum/n, squares/n, fourth/n, below/n, with/n, next/n)
		}
	}
}

// Every rule for gradients is compared with small steps in both directions.
func TestGradients(t *testing.T) {
	file, err := os.ReadFile("testdata/gradients.txt")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(file), "\r", "")), "\n")
	const parts = 4
	for part := range parts {
		t.Run(strconv.Itoa(part), func(t *testing.T) {
			t.Parallel()
			var src strings.Builder
			src.WriteString(`ritual fac(x, n): number { give n < 1 ? 1 : x * fac(x, n - 1); }
mortal n = 0; ritual near(name: words, got, want) { n++; ask (!(Math.abs(got - want) <= 0.004 * (1 + Math.abs(want)))) tell(name, got, want); }
`)
			for i, line := range lines {
				if i%parts != part {
					continue
				}
				f := strings.SplitN(line, " | ", 4)
				name, kind, start := f[0], f[1], f[2]
				fmt.Fprintf(&src, "ritual f_%s(p: %s): number { %s }\n{ immortal x: %s = %s;\n", name, kind, f[3], kind, start)
				if kind == "number" || kind == "float" {
					h := map[string]string{"number": "0.000001", "float": "0.003"}[kind]
					fmt.Fprintf(&src, "near(%q, gradient(f_%s(x)), (f_%s(x + %s) - f_%s(x - %s)) / (2 * %s)); }\n", name, name, name, h, name, h, h)
					continue
				}
				shape := map[string]string{"vector": "x.length", "matrix": "x.shape[0], x.shape[1]", "cube": "x.shape[0], x.shape[1], x.shape[2]"}[kind]
				fmt.Fprintf(&src, `mortal value = 0; immortal g = gradient(value = f_%s(x)).reshape(x.length); ask (value !== f_%s(x)) tell("%s: another value");
chant (mortal i = 0; i < x.length; i++) { immortal a = x.reshape(x.length); a[i] += 0.004; immortal b = x.reshape(x.length); b[i] -= 0.004;
near("%s " + i, g[i], (f_%s(a.reshape(%s)) - f_%s(b.reshape(%s))) / (a[i] - b[i])); } }
`, name, name, name, name, name, shape, name, shape)
			}
			src.WriteString(`tell("checked", n);`)
			got := run(t, src.String(), "")
			if !strings.HasPrefix(got, "checked ") || got < "checked 1" {
				t.Error(got)
			}
			if regions := sameWithRegions(t, src.String()); regions != got {
				t.Error(regions)
			}
		})
	}
}

func TestGradientPrograms(t *testing.T) {
	const net = `archetype N { a: float, m: matrix[], size, name: words, sub: Sub } archetype Sub { h: half, v: vector, k: byte[] } `
	for _, tt := range []struct{ src, want string }{
		{net + `ritual f(n: N): number { immortal k = evoke N { a: n.a * 2, m: [n.m[0] * 2, n.m[1]], size: 1, name: "", sub: n.sub }; k.a += 1; k.a *= n.a; give k.a * sum(k.m[0]) + sum(k.m[1]) * k.a + sum(k.sub.v) * n.size; }
immortal n = evoke N { a: 3, m: [[[1, 2]], [[3]]], size: 5, name: "x", sub: evoke Sub { h: 0.5, v: [1, 2], k: [9] } }; mortal v = 0; tell(gradient(v = f(n))); tell(v, f(n)); tell(zeros(n));`,
			"a = 117\nm = [[[42, 42]], [[21]]]\nsize = 5\nname = \"x\"\n\n[sub]\nh = 0.5\nv = [5, 5]\nk = [9]\n204 204\na = 0\nm = [[[0, 0]], [[0]]]\nsize = 5\nname = \"x\"\n\n[sub]\nh = 0.5\nv = [0, 0]\nk = [9]"},
		// The same matrix twice learns once.
		{`archetype T { a: matrix, b: matrix } ritual f(t: T): number { give sum(t.a * t.b * t.b); } immortal m: matrix = [[2]]; tell(gradient(f(evoke T { a: m, b: m })));`, "a = [[12]]\nb = [[0]]"},
		{`ritual f(p: vector): number { mortal s = 0; chant (mortal i = 0; i < 30000; i++) { s += p[i % 3] * 0.5; } give s; } tell(gradient(f([1, 2, 3])));`, "5000,5000,5000"},
		{`ritual f(p): number { mortal k = 0; immortal r = k++ + p; ask (r > 5) give 0; give r * r + k; } tell(gradient(f(2)), gradient(f(9)));`, "4 0"},
		{`ritual f(p: vector): number { immortal v = float[3]; v[0] = 5; v.push(4); v.pop(); v.fill(2); v[1]++; mortal w = v + 1; w *= 2; give sum(p * w); } tell(gradient(f([1, 2, 3])));`, "6,8,6"},
		{`ritual f(p: matrix): number { give sum(p @ p); } immortal m = float[2, 2] + 1; chant (mortal i = 0; i < 3; i++) { immortal g = gradient(f(m)); descend(m, g, 0.1); } tell(m);`, "0.216,0.216\n0.216,0.216"},
		// Into elements: what was there before does not matter anymore.
		{`ritual f(p: vector): number { immortal v = float[3]; v[0] = p[1]; v[1] = v[0] * p[0]; v[0] = v[0] * v[0]; v[2] = 5; v[2] += v[1] * p[2]; v[1]++; v[1] = v[1] * 3; give sum(v * [1, 10, 100]); } tell(gradient(f([1, 2, 3])));`, "660,334,200"},
		{`ritual f(p: vector): number { immortal m = float[2, 3]; chant (immortal i := range(6)) m[i / 3 | 0, i % 3] = p[i % 3] * i; m[1, 1] = 0; give sum(m @ transpose(m)); } tell(gradient(f([1, 2, 3])));`, "18,4,294"},
		{`ritual f(p: vector): number { immortal v = float[2]; v[0] = p[0]; v[0] = 7; v[1] = p[1]; give v[0] * v[1]; } tell(gradient(f([1, 2])));`, "0,7"},
		{`mortal m: vector = [1, 2]; curse (sum(m) < 2) { tell("sum", sum(m)); } ritual f(p: vector): number { give p @ p; } descend(m, gradient(f(m)), 0.25); tell("end");`, "sum 1.5\nend"},
	} {
		if got := run(t, tt.src, ""); !strings.HasSuffix(got, tt.want) {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", tt.src, got, tt.want)
		}
	}
	for _, tt := range []struct{ body, want string }{
		{`mortal a = [1, 2]; a[0] = p[0]; give a[0];`, "Doom: a gradient can only follow a number into an element of an array of floats, not into another array"},
		{`immortal a = [1, p[0]]; give a[1];`, "Doom: a gradient can only follow a number into an element"},
		{`immortal a: number[] = []; a.push(p[0]); give a[0];`, "Doom: a gradient can only follow a number into an element"},
		{`immortal v = float[3]; v.push(p[0]); give v[3];`, "Doom: a gradient can only follow a number into an element"},
		{`z = p[0]; give z;`, "Doom: a gradient can only follow a number into an element"},
		{`give sum(clamp([1, 2], 0, p[0]));`, "not into another array, a top-level variable, a setting or a summoned ritual"},
		{`immortal v = float[3]; v[0] = p[1]; immortal u = v * p; v[1] = p[0]; give sum(u);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before"},
		{`immortal v = float[3]; v[0] = p[1]; immortal u = v * p; v[1]++; give sum(u);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before"},
		{`immortal v = float[3]; v[0] = p[1]; v.fill(0); give sum(v);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before"},
		{`immortal v = p * 2; v[0] = p[1]; give sum(v);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before"},
		{`immortal v = float[3]; immortal u = v * p; v[0] = 5; give sum(u * v);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before"},
		{`p[0] = 1; give sum(p);`, "Doom: a gradient cannot follow a change"},
		{`mortal v = float[3]; v += p; give sum(v);`, "write x = x + y"},
		{`mortal v = float[3]; v *= p[0]; give sum(v);`, "write x = x + y"},
		{`give sum(floats(halves(p)));`, "Doom: a gradient cannot go through a conversion"},
		{`give sum(matrix([p, p * 2]));`, "Doom: a gradient cannot go through a conversion"},
	} {
		src := `mortal z = 0; ritual f(p: vector): number { ` + tt.body + ` } tell(gradient(f([1, 2, 3])));`
		if got := run(t, src, ""); !strings.Contains(got, tt.want) {
			t.Errorf("%s\ngot  %s\nwant %s", tt.body, got, tt.want)
		}
	}
	for _, tt := range []struct{ src, want string }{
		{`ritual f(p: vector): number { slumber(1); give sum(p); } tell(gradient(f([1])));`, "cannot follow 'f': it waits"},
		{`ritual f(p: vector): number { immortal q = mirror([p]); give sum(q[0]); } tell(gradient(f([1])));`, "cannot follow 'f': it uses mirror() for float[][]; for vectors and matrices it can"},
		{`ritual g(p: vector): number falters words { falter "x"; } ritual f(p: vector): number { give g(p) salvage 0; } tell(gradient(f([1])));`, "salvage or falter"},
		{`ritual f(p: number[]): number { give p[0]; } tell(gradient(f([1])));`, "nothing to learn in number[]"},
		{`ritual f(p: vector): vector { give p; } tell(gradient(f([1])));`, "a ritual that gives a number, but 'f' gives float[]"},
		{`tell(gradient(3));`, "gradient(loss(net, x))"},
		{`tell(gradient(sum([1, 2])));`, "one of your rituals"},
		{`ritual h(p: vector): number { give sum(p); } ritual f(p: vector): number { give sum(gradient(h(p))); } tell(gradient(f([1])));`, "it uses gradient() itself"},
		{`archetype S { n: number } descend(evoke S { n: 1 }, evoke S { n: 1 }, 1);`, "nothing to learn in S"},
		{`descend([1, 2], 3);`, "descend(net, gradient, rate)"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot  %v\nwant %s", tt.src, err, tt.want)
		}
	}
}

// No float has more digits than 32 bits can tell, wherever it is.
func TestGradientFloats(t *testing.T) {
	got := run(t, testdata(t, "rounded.rit"), "")
	if strings.Count(got, "k = ") < 10 || !strings.HasSuffix(got, "\nw = [0.33333334]") {
		t.Error(got)
	}
	if long := regexp.MustCompile(`\d+\.\d{10,}`).FindString(got); long != "" {
		t.Errorf("%s is no float\n%s", long, got)
	}
}

func TestAdam(t *testing.T) {
	p := load(t, `archetype N { w: matrix, s: float, n: number }
immortal net = evoke N { w: [[1, -2, 3, 0.5, -0.25], [4, 5, 6, 7, 8]], s: 2, n: 1 }; immortal a = zeros(net); immortal b = zeros(net);
reveal ritual step(g: matrix, s, k, decay): matrix { adam(net, evoke N { w: g, s: s, n: 0 }, a, b, k, 0.1, 0.8, 0.95, 0.00001, decay); give net.w; }
reveal ritual scale() { give net.s; }`, host.Options{})
	want := []float64{1, -2, 3, 0.5, -0.25, 4, 5, 6, 7, 8, 2}
	m, v := make([]float64, 11), make([]float64, 11)
	for k := 1; k <= 25; k++ {
		g := randomPlain(rand.New(rand.NewPCG(uint64(k), 1)), 2, 5)
		s, decay := rand.Float64()-0.5, float64(k%2)*0.03
		out, err := p.Call(context.Background(), "step", g.value(), s, k, decay)
		if err != nil {
			t.Fatal(err)
		}
		for i, d := range append(g.data, s) {
			m[i] = 0.8*m[i] + 0.2*d
			v[i] = 0.95*v[i] + 0.05*d*d
			want[i] -= 0.1 * (m[i]/(1-math.Pow(0.8, float64(k)))/(math.Sqrt(v[i]/(1-math.Pow(0.95, float64(k))))+1e-5) + decay*want[i])
		}
		scale, _ := p.Call(context.Background(), "scale")
		for i, x := range append(slices.Clone(out.(*host.Grid).Floats), float32(scale.(float64))) {
			if math.Abs(float64(x)-want[i]) > 2e-5 {
				t.Fatalf("step %d: value %d is %v, not %v", k, i, x, want[i])
			}
		}
	}
	if got := run(t, `immortal w: vector = [1]; adam(w, [1], [0], [0], 0, 0.1);`, ""); !strings.Contains(got, "the first step of adam() is 1, not 0") {
		t.Error(got)
	}
	if got := run(t, `immortal w: vector = [1]; descend(w, [1, 2], 0.1);`, ""); !strings.Contains(got, "RangeError") && !strings.Contains(got, "cannot") {
		t.Error(got)
	}
}

func TestSafetensors(t *testing.T) {
	const types = `glyph Kind { Small, Large }
archetype Layer { weight: matrix, bias: half[], on: thuth }
archetype Net { name: words, kind: Kind, layers: Layer[], extra: matrix[], q: tiny[,], b: byte[], heads, scale: float, sizes: number[], none: Layer[] }
archetype Slim { layers: Layer[], heads: float, q: half[,], extra: matrix[] } archetype A { heads: thuth } archetype B { layers: Net[] } archetype C { sizes: matrix } archetype D { name: Kind }
immortal net = evoke Net { name: "né\"t", kind: Kind.Large, layers: [evoke Layer { weight: [[1, 2.5]], bias: [0.1], on: yes }, evoke Layer { weight: float[0, 3], bias: [], on: no }],
  extra: [[[1, 2], [3, 4]]], q: [[-1, 5]], b: [1, 255], heads: 4, scale: 0.3, sizes: [1, 1e300], none: [] };
immortal file = imprint(safetensors, net);
`
	src := types
	for _, r := range []string{"Net", "Slim", "A", "B", "C", "D"} {
		src += fmt.Sprintf("ritual to%s(f: byte[]): %s falters words { give reveal(safetensors, f); }\n", r, r)
	}
	src += `immortal back = toNet(file) salvage (why) { doom why; }; tell(imprint(json, back) === imprint(json, net), file.length % 4);
tell(imprint(json, toSlim(file) salvage (why) { doom why; }));
toA(file) salvage (why) { tell(why); }; toB(file) salvage (why) { tell(why); }; toC(file) salvage (why) { tell(why); }; toD(file) salvage (why) { tell(why); };
toA([]) salvage (why) { tell(why); }; toA(file.slice(0, 100)) salvage (why) { tell(why); }; toNet(file.slice(0, file.length - 1)) salvage (why) { tell(why); };`
	want := `true 0
{"layers":[{"weight":[[1,2.5]],"bias":[0.1],"on":true},{"weight":[],"bias":[],"on":false}],"heads":4,"q":[[-1,5]],"extra":[[[1,2],[3,4]]]}
'heads' holds F64, which does not fit thuth
'layers.0.name' is missing
'sizes' has the shape [2], which does not fit float[,]
'name': expected one of the Kind values (Small, Large)
this is not safetensors
this is not safetensors
this is not safetensors`
	if got := run(t, src, ""); got != want {
		t.Errorf("got:\n%s", got)
	}

	// A file as other programs write it, with types that Ritual does not have.
	header := `{"__metadata__":{"format":"pt"},"b":{"dtype":"BF16","shape":[2],"data_offsets":[0,4]},"i":{"dtype":"I64","shape":[],"data_offsets":[4,12]},"u":{"dtype":"I32","shape":[1,2],"data_offsets":[12,20]},"odd":{"dtype":"F8_E4M3","shape":[3],"data_offsets":[20,23]}}`
	data := []byte{0x80, 0x3f, 0x20, 0xc0, 0xfe, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 7, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 1, 2, 3}
	file := append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(header))), header...), data...)
	hexed := fmt.Sprintf("%x", file)
	src = `archetype R { b: vector, i: number, u: matrix, format: words } archetype Bad { odd: vector } archetype Bad2 { u: byte[,] }
ritual a(f: byte[]): R falters words { give reveal(safetensors, f); } ritual b(f: byte[]): Bad falters words { give reveal(safetensors, f); } ritual c(f: byte[]): Bad2 falters words { give reveal(safetensors, f); }
immortal f: byte[] = fromHex("` + hexed + `") salvage (why) { doom why; };
tell(imprint(json, a(f) salvage (why) { doom why; })); b(f) salvage (why) { tell(why); }; c(f) salvage (why) { tell(why); };`
	want = `{"b":[1,-2.5],"i":-2,"u":[[7,-1]],"format":"pt"}
'odd' holds F8_E4M3, which does not fit float
'u' holds I32, which does not fit byte`
	if got := run(t, src, ""); got != want {
		t.Errorf("got:\n%s", got)
	}

	// Broken headers: both hosts must say the same, and never crash.
	src = `archetype R { a: vector, s: words } ritual read(f: byte[]): R falters words { give reveal(safetensors, f); }
ritual attempt(text: words) { immortal f: byte[] = fromHex(text) salvage (why) { doom why; }; immortal r = read(f) salvage (why) { tell(why); give; }; tell(imprint(json, r)); }
`
	for _, h := range []string{``, `{}`, `[]`, `null`, `1`, `{"a":1}`, `{"a":null}`, `{"__metadata__":[]}`, `{"__metadata__":{"s":1}}`, `{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,8]}}`,
		`{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,8]},"__metadata__":{"s":"hi"}}`, `{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,7]}}`, `{"a":{"dtype":"F32","shape":[2],"data_offsets":[4,12]}}`,
		`{"a":{"dtype":"F32","shape":[1e300,1e300],"data_offsets":[0,8]}}`, `{"a":{"dtype":"F32","shape":[-1],"data_offsets":[0,8]}}`, `{"a":{"dtype":"F32","shape":[0.5],"data_offsets":[0,2]}}`,
		`{"a":{"dtype":"F32","shape":[4294967296,4294967296],"data_offsets":[0,0]}}`, `{"a":{"dtype":"F32","shape":"2","data_offsets":[0,8]}}`, `{"a":{"dtype":"F32","shape":[2],"data_offsets":[8,0]}}`,
		`{"a":{"dtype":"F32","shape":[2],"data_offsets":[0,8]}`, `{"a":{"dtype":"F32","shape":[0,1e300],"data_offsets":[0,0]}}`, "{\"\xff\":1}", ` {"a":{"dtype":"toString","shape":[],"data_offsets":[0,8]}}`, `{"__proto__":{"dtype":"F32","shape":[2],"data_offsets":[0,8]}}`} {
		file := append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(h))), h...), 0, 0, 128, 63, 0, 0, 0, 64)
		src += fmt.Sprintf("attempt(\"%x\");\n", file)
	}
	src += "attempt(\"ffffffffffffffff7b7d\"); attempt(\"00000000010000007b7d\");\n"
	got := run(t, src, "")
	if strings.Count(got, "\n") != 25 || !strings.Contains(got, `{"a":[1,2],"s":"hi"}`) {
		t.Errorf("got:\n%s", got)
	}

	if _, err := Compile(`immortal f = imprint(safetensors, [1, 2]);`); err == nil || !strings.Contains(err.Error(), "an archetype with names") {
		t.Error(err)
	}
}

func TestDigits(t *testing.T) {
	src, err := os.ReadFile("../examples/digits.rit")
	if err != nil {
		t.Fatal(err)
	}
	got := run(t, string(src), "")
	_, after, _ := strings.Cut(got, "after: ")
	if n, _ := strconv.Atoi(strings.Fields(after)[0]); n < 880 {
		t.Error(got)
	}
	if !strings.HasSuffix(got, " bytes: "+strings.Split(after, "\n")[0]) {
		t.Error(got)
	}
}
