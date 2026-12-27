package compiler

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
)

// The functions for floats give what rounding the exact result gives, or its neighbour.
func TestFloatMath(t *testing.T) {
	one := map[string]func(float64) float64{"sin": math.Sin, "cos": math.Cos, "tan": math.Tan, "atan": math.Atan, "exp": math.Exp, "log": math.Log, "log2": math.Log2, "log10": math.Log10}
	places := "[0, -0, 1, -1, 0.5, 2, 3, 8, 1000, 0.001, 1e-20, -1e-20, 1e-40, 1e30, -1e30, 1e9, 88.7, 89, -87, -104, 0.7071067, 0.41421357, 2.4142137, 3.1415927, 1.5707964, Infinity, -Infinity, NaN]"
	var src strings.Builder
	src.WriteString("immortal all: float[] = " + places + "; mortal seed = 7;\nchant (immortal i := range(4000)) { seed = (seed * 48271) % 2147483647; all.push((seed / 2147483647 - 0.5) * 2 ** (i % 40 - 16)); }\n")
	for name := range one {
		fmt.Fprintf(&src, "{ chant (immortal x of all) tell(\"%s\", x, Math.%s(x)); }\n", name, name)
	}
	src.WriteString("chant (immortal i := range(all.length - 1)) { immortal x = all[i]; immortal y = all[i + 1]; tell(\"pow\", x, Math.pow(x, y), y); tell(\"pow\", x, x ** y, y); tell(\"pow\", x, x ** 2, 2); tell(\"atan2\", x, Math.atan2(x, y), y); }\n")
	out := run(t, src.String(), "")
	bad, off, lines := 0, 0, strings.Split(out, "\n")
	for _, line := range lines {
		f := strings.Fields(line)
		read := func(s string) float64 {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				t.Fatal(line)
			}
			return float64(float32(v))
		}
		x, got := read(f[1]), float32(read(f[2]))
		var want float32
		switch f[0] {
		case "pow":
			y := read(f[3])
			want = float32(math.Pow(x, y))
			if math.IsInf(y, 0) && math.Abs(x) == 1 { // JavaScript says so
				want = float32(math.NaN())
			}
		case "atan2":
			want = float32(math.Atan2(x, read(f[3])))
		default:
			want = float32(one[f[0]](x))
		}
		if got == want || got != got && want != want || f[0] == "atan2" && f[3] == "0" { // 0 may be -0
			continue
		}
		off++
		if math.Nextafter32(want, got) != got {
			if bad++; bad < 20 {
				t.Errorf("%s: %v instead of %v", line, got, want)
			}
		}
	}
	t.Logf("%d of %d results are the neighbour", off, len(lines))
	if off > len(lines)/500 {
		t.Error("too many")
	}
}

const floatFunctions = `immortal xs: float[] = [0.5, 2, 3.25]; archetype P { x: float, n: number } immortal p = evoke P { x: 1.5, n: 2 };
chant (immortal x of xs) {
  mortal y: float = Math.sin(x) + Math.cos(x) * Math.tan(x) - Math.atan(x);
  y **= 2; y **= x; p.x **= 0.5;
  tell(y, Math.exp(x) + Math.log(x) + Math.log2(x) + Math.log10(x), Math.pow(x, p.x), Math.pow(x, p.n), x ** 2, x ** p.x, x ** p.n, Math.atan2(x, 1), Math.asin(x / 4), 2 ** x);
}
ritual loss(xs: float[]): number { mortal s = 0; chant (immortal x of xs) s += Math.exp(x) ** 2 + Math.pow(x, 3) + x ** x; give s; }
tell(gradient(loss(xs)));`
