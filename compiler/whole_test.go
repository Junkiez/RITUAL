package compiler

import (
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
)

func TestWholeNumbers(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`immortal across = 7; ritual cell(x: int, y: int): int { give y * across + x; } tell(cell(3, 2), cell(2147483647, 1));`, "17 -2147483642"},
		{`ritual big(n: int): int { mortal h: int = 17; chant (mortal i: int = 0; i < n; i++) { h = h * 31 + i; h ^= h >> 7; } give h; } tell(big(1000));`, "1066124011"},
		{`mortal a: int = 2147483647; a += 1; tell(a, a - 1, -a, Math.abs(a), a * a, a / 2, a % 1000);`, "-2147483648 2147483647 -2147483648 -2147483648 0 -1073741824 -648"},
		{`mortal z: int = 0; tell(7 % z, z / z, 5 / 2); z = 7 / 2; tell(z, z / 2, -z % 2, ~z, z << 30, z >>> 1, (0 - z) >>> 1);`, "0 NaN 2.5\n3 1.5 -1 -4 -1073741824 1 2147483646"},
		{`mortal a: int = 0.1 * 90; tell(a); a = -3.9; tell(a); a = 4294967301; tell(a); a *= 3; a -= 1; a--; a /= 2; tell(a); a %= 4; a <<= 3; a |= 1; tell(a);`, "9\n-3\n5\n6\n17"},
		{`immortal grid = int[3, 4]; mortal total: int = 0; chant (mortal y: int = 0; y < grid.rows; y++) { chant (mortal x: int = 0; x < grid.columns; x++) { grid[y, x] = y * 10 + x; total += grid[y, x]; } } tell(grid, total);`,
			"0,1,2,3\n10,11,12,13\n20,21,22,23 138"},
		{`mortal c: int[] = []; chant (mortal i: int = 0; i < 5; i++) { c[i] = i * i; } c[2]++; c[3] += 100; c[4] = 1e10; c.push(5.5); tell(c, c.length, c.map(x => x + 1)); c.fill(7.9); tell(c); tell(imprint(json, c));`,
			"0,1,5,109,1410065408,5 6 1,2,6,110,1410065409,6\n7,7,7,7,7,7\n[7,7,7,7,7,7]"},
		{`immortal hot = bytes([200, 100]); tell(hot[0] + hot[1], ints([1.5, -2.5]), floats(ints([3]))[0], ints(float[2, 2] + 1.5));`, "300 1,-2 3 1,1\n1,1"},
		{`chant (immortal i: int := range(3)) tell(i / 2, i * 3); chant (immortal i: int, v := [1.5, 2.5]) tell(i, v);`, "0 0\n0.5 3\n1 6\n0 1.5\n1 2.5"},
		{`mortal z: int = 3; tell(Math.min(z, 2, 9), Math.max(z, -1), z > 2 ? z : 0, z === 3, [z, 1], ` + "`${z}`);", "2 3 3 true 3,1 3"},
		{`ritual slow(k: int): int { mortal j: int = k; mortal r: float = 0.1; slumber(1); j *= 2; r += 0.2; slumber(1); tell(r); give j + 1; } tell(slow(20));`, "0.3\n41"},
		{`immortal back: int[] = reveal(json, "[1,2,-3]") salvage ints([0]); tell(back); immortal bad: int[] = reveal(json, "[1.5]") salvage ints([0]); tell(bad);`, "1,2,-3\n0"},
		{`archetype P { n: int, at: int[] } immortal p = evoke P { n: 5000000000, at: [1] }; p.n++; p.at[p.at.length] = p.n; tell(p.n, p.at);`, "705032705 1,705032705"},
		// Floats calculate with 32 bits as well, unless a number takes part.
		{`mortal f: float = 0.1; immortal g = f * 3; tell(g, f + 0.2, f * f - 0.01, Math.sqrt(f), Math.max(f, 0.3), f < 0.1, f === 0.1, f ? g : 1); mortal n = 0.1; tell(n * 3, f * n);`,
			"0.3 0.3 9.313226e-10 0.31622776 0.3 false true 0.3\n0.30000000000000004 0.010000000149011612"},
		{`ritual avg(xs: float[]): float { mortal s: float = 0; chant (immortal x of xs) s += x; give s / xs.length; } tell(avg([0.1, 0.2, 0.4]));`, "0.23333335"},
		// Learning goes around ints and through floats.
		{`ritual f(p): number { mortal k: int = 3; chant (mortal i: int = 0; i < 4; i++) k += i * 2; give p * p * k; } tell(gradient(f(2)));`, "60"},
		{`ritual f(p: vector): number { mortal s: float = 0; chant (mortal i: int = 0; i < p.length; i++) { s += p[i] * 0.5 * i; s = s * 2; } give s; } tell(gradient(f([1, 2, 3])));`, "0,2,2"},
		{`ritual f(p: float): float { immortal a: float = p * 3; immortal n: int = p; give a > 5 ? a * n : -a; } tell(gradient(f(2)), gradient(f(1)));`, "6 -3"},
	} {
		if got := run(t, tt.src, ""); got != tt.want {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", tt.src, got, tt.want)
		}
	}
	const outside = `reveal ritual twice_(a: int[]): int[] { give a.map(x => x * 2); } reveal ritual half_(n: int): int { give n / 2; }`
	if got := run(t, outside, `[x.twice_(new Int32Array([1, -2])) instanceof Int32Array, x.twice_([1.9, -2]).join(), x.half_(-7), x.half_(2 ** 32 + 9)]`); got != `[true,"2,-4",-3,4]` {
		t.Error(got)
	}
}

func TestWholeMistakes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`tell([1, 2, 3][q()]); ritual q(): int { give 5; }`, "index 5 is beyond the end (length 3)"},
		{`immortal i: int = -1; immortal a = int[2, 2]; tell(a[0, i + 0]);`, "index -1"},
	} {
		if got := run(t, tt.src, ""); !strings.Contains(got, tt.want) {
			t.Errorf("%s: %s", tt.src, got)
		}
	}
	for _, tt := range []struct{ src, want string }{
		{`immortal i: int = "a";`, "expected int, got words"},
		{`immortal i: int = 1; i++;`, "it is immortal"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
}

// Random calculations must give what Go does with int32 and float32.
func TestWholeAtRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	ints := []int32{0, 1, -1, 7, -13, 255, 65536, 2147483647, -2147483648, 123456789}
	floats := []float32{0, 0.1, -0.7, 3, 1e-20, 1e20, 16777217, -2.5}
	var src, want strings.Builder
	src.WriteString("ritual go() {\n")
	for i, v := range ints {
		fmt.Fprintf(&src, "mortal i%d: int = %d;\n", i, v)
	}
	for i, v := range floats {
		fmt.Fprintf(&src, "mortal f%d: float = %v;\n", i, v)
	}
	var whole func(depth int) (string, int32)
	whole = func(depth int) (string, int32) {
		if depth == 0 {
			if r.IntN(4) == 0 {
				n := r.Int32N(100)
				return strconv.Itoa(int(n)), n
			}
			i := r.IntN(len(ints))
			return fmt.Sprintf("i%d", i), ints[i]
		}
		a, x := whole(r.IntN(depth))
		if strings.Trim(a, "0123456789") == "" { // or both sides may be written numbers
			a, x = "i3", ints[3]
		}
		b, y := whole(r.IntN(depth))
		op := []string{"+", "-", "*", "%", "&", "|", "^", "<<", ">>", "min", "max", "abs", "neg"}[r.IntN(13)]
		switch op {
		case "min":
			return "Math.min(" + a + ", " + b + ")", min(x, y)
		case "max":
			return "Math.max(" + a + ", " + b + ")", max(x, y)
		case "abs":
			return "Math.abs(" + a + ")", max(x, -x)
		case "neg":
			return "(-" + a + ")", -x
		}
		z := map[string]int32{"+": x + y, "-": x - y, "*": x * y, "&": x & y, "|": x | y, "^": x ^ y, "<<": x << (y & 31), ">>": x >> (y & 31)}[op]
		if op == "%" && y != 0 {
			z = x % y
		}
		return "(" + a + " " + op + " " + b + ")", z
	}
	var single func(depth int) (string, float32)
	single = func(depth int) (string, float32) {
		if depth == 0 {
			i := r.IntN(len(floats))
			return fmt.Sprintf("f%d", i), floats[i]
		}
		a, x := single(r.IntN(depth))
		b, y := single(r.IntN(depth))
		if r.IntN(4) == 0 {
			b, y = "0.3", 0.3
		}
		op := []string{"+", "-", "*"}[r.IntN(3)]
		z := map[string]float32{"+": float32(x + y), "-": float32(x - y), "*": float32(x * y)}[op]
		return "(" + a + " " + op + " " + b + ")", z
	}
	for range 300 {
		a, x := whole(4)
		b, y := whole(3)
		fmt.Fprintf(&src, "tell(%s, %s < %s, ints([%s])[0]);\n", a, a, b, b)
		fmt.Fprintf(&want, "%d %t %d\n", x, x < y, y)
		c, z := single(4)
		d, w := single(3)
		if z-z != 0 { // too large to write down
			continue
		}
		fmt.Fprintf(&src, "tell(%s > %s, %s === %s);\n", c, d, c, strconv.FormatFloat(float64(z), 'f', -1, 64))
		fmt.Fprintf(&want, "%t true\n", z > w)
	}
	src.WriteString("}\ngo();")
	text := src.String()
	got, expected := strings.Split(run(t, text, ""), "\n"), strings.Split(strings.TrimSpace(want.String()), "\n")
	if len(got) != len(expected) {
		t.Fatalf("%d lines instead of %d: %.300s", len(got), len(expected), strings.Join(got, "\n"))
	}
	for i, line := range expected {
		if got[i] != line {
			t.Errorf("line %d: %s instead of %s", i, got[i], line)
		}
	}
}
