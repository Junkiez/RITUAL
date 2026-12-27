package compiler

import "strings"

// Functions of Math for a float
//
// Those of the host have 64 bits, and calling them takes longer than the work itself. A float
// needs less: a few terms are enough, and with 64 bits on the way, the result is nearly always
// what rounding the exact one gives. What is out of the ordinary, such as Infinity or the sine
// of a huge number, still goes to the host.

// floatMath are the functions of Math that give a float for floats.
var floatMath = map[string]bool{"sin": true, "cos": true, "tan": true, "atan": true, "atan2": true, "exp": true, "log": true, "log2": true, "log10": true, "pow": true}

// terms adds up numbers times the powers of a local, starting with its power 0. The local q gets
// its square: then not every multiplication has to wait for the one before.
func terms(x string, numbers ...string) string {
	pair := func(i int) string {
		if i+1 == len(numbers) {
			return "f64.const " + numbers[i]
		}
		return "f64.const " + numbers[i] + " f64.const " + numbers[i+1] + " " + x + " d* d+"
	}
	last := (len(numbers) - 1) / 2 * 2
	out := pair(last)
	for i := last - 2; i >= 0; i -= 2 {
		out += " q d* " + pair(i) + " d+"
	}
	return x + " " + x + " d* =q " + out
}

var doubles = strings.NewReplacer("d+", "f64.add", "d-", "f64.sub", "d*", "f64.mul", "d/", "f64.div")

// floatKernels are functions such as f_sin. They take and give an f64.
var floatKernels = map[string]kernel{}

func init() {
	// Adding this number rounds one that is not too large: its last bits are then a whole number.
	const magic = "f64.const 6755399441055744 "
	// The angle is k quarters of a turn and r; z is r * r. After the sinf of FreeBSD.
	turn := func(name string) string {
		return `x f64.abs f64.const 4e8 f64.lt ! if x $Math.` + name + ` return end
			x f64.const 0.6366197723675814 d* ` + magic + `d+ =k k i64.reinterpret_f64 i32.wrap_i64 =n k ` + magic + `d- =k
			x k f64.const 1.5707963109016418 d* d- k f64.const 1.5893254773528197e-8 d* d- =r
			r r d* =z
			` + terms("z", "-0.16666666641626524", "0.008333329385889463", "-0.00019839334836096632", "0.0000027183114939898219") + ` z r d* d* r d+ =s
			` + terms("z", "1", "-0.499999997251031", "0.04166662332373906", "-0.001388676377460993", "0.000024390448796277409") + ` =c `
	}
	const nothing = "x f64.const 0 f64.eq if x return end " // so that -0 stays -0
	const angle = "k:f r:f z:f q:f s:f c:f n:i"
	const usual = "x f64.const 0 f64.gt x f64.const Inf f64.lt & "
	all := map[string]kernel{
		"f_sin": {"x:f", "f", angle, nothing + turn("sin") + "s c n #1 & ! select =r r f64.neg r n #2 & select"},
		"f_cos": {"x:f", "f", angle, turn("cos") + "n #1 + =n s c n #1 & ! select =r r f64.neg r n #2 & select"},
		"f_tan": {"x:f", "f", angle, nothing + turn("tan") + "n #1 & if:f64 c s d/ f64.neg else s c d/ end"},
		"f_exp": {"x:f", "f", "k:f r:f q:f", `x f64.const -700 f64.max f64.const 700 f64.min =x
			x f64.const 1.4426950408889634 d* ` + magic + `d+ =k x k ` + magic + `d- f64.const 0.6931471805599453 d* d- =r
			` + terms("r", "1.0000000005542133", "1.0000000363228487", "0.4999999207917622", "0.16666420170906052", "0.0416682257060708", "0.008374815737020185", "0.0013836838578117894") + `
			k i64.reinterpret_f64 i64.const 1023 i64.add i64.const 52 i64.shl f64.reinterpret_i64 d*`},
		// f_ln(x) is for x > 0: x is m * 2 ** e, with m around 1.
		"f_ln": {"x:f", "f", "e:i m:f w:f q:f", `x i64.reinterpret_f64 i64.const 32 i64.shr_u i32.wrap_i64 #1072079006 - #20 i32.shr_s =e
			x i64.reinterpret_f64 e i64.extend_i32_s i64.const 52 i64.shl i64.sub f64.reinterpret_i64 =m
			m f64.const 1 d- m f64.const 1 d+ d/ =m m m d* =w
			` + terms("w", "1.000000000004463", "0.3333333259310679", "0.20000197466910655", "0.14267250006729926", "0.11812814151346271") + ` m m d+ d*
			e f64.convert_i32_s f64.const 0.6931471805599453 d* d+`},
		"f_log":   {"x:f", "f", "", usual + "! if x $Math.log return end x $f_ln"},
		"f_log2":  {"x:f", "f", "", usual + "! if x $Math.log2 return end x $f_ln f64.const 1.4426950408889634 d*"},
		"f_log10": {"x:f", "f", "", usual + "! if x $Math.log10 return end x $f_ln f64.const 0.4342944819032518 d*"},
		"f_pow":   {"x:f y:f", "f", "", usual + "y y d- f64.const 0 f64.eq & ! if x y $Math.pow return end x $f_ln y d* $f_exp"},
		"f_atan": {"x:f", "f", "a:f b:f w:f q:f", `x f64.abs =a
			a f64.const 2.414213562373095 f64.gt if f64.const -1 a d/ =a f64.const 1.5707963267948966 =b else
			a f64.const 0.41421356237309503 f64.gt if a f64.const 1 d- a f64.const 1 d+ d/ =a f64.const 0.7853981633974483 =b end end
			a a d* =w ` + terms("w", "0.9999999999836446", "-0.33333332302943525", "0.19999897063305744", "-0.14281903389279244", "0.11043908201895626", "-0.08473431229726805", "0.04740100777100395") + ` a d* b d+ x f64.copysign`},
		"f_atan2": {"y:f x:f", "f", "a:f", `y x d/ :a a f64.ne x f64.const 0 f64.eq | if y x $Math.atan2 return end
			a f64.abs $f_atan =a f64.const 3.141592653589793 a d- a x f64.const 0 f64.lt select y f64.copysign`},
	}
	for name, k := range all {
		k.body = doubles.Replace(k.body)
		floatKernels[name] = k
	}
}

// floatCall calls one of them. Its arguments are on the stack as numbers.
func (g *generator) floatCall(name string) {
	g.op("call", g.kernel("f_"+name))
	g.demote()
	g.op("f64.promote_f32")
}

// power32 emits **; both sides are on the stack as numbers, or only the left one if the right
// one is 2.
func (g *generator) power32(r Expr) {
	if v, ok := constant(r); ok && v == 2 {
		x := g.temp(single)
		g.demote()
		g.op("local.tee", x)
		g.op("local.get", x)
		g.op("f32.mul")
		g.op("f64.promote_f32")
		g.release(single, x)
		return
	}
	g.single(r)
	g.op("f64.promote_f32")
	g.floatCall("pow")
}
