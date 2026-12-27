package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

// Kernels that combine, reduce and rearrange matrices of any number of
// directions. The notation is explained in kernels.go.

// functions work number by number. The argument is on the stack; there are two
// spare locals, "one", which is 1, and "t".
var functions = map[string]string{
	"neg": "f32x4.neg", "abs": "f32x4.abs", "sqrt": "f32x4.sqrt", "exp": "$v_exp", "log": "$v_log", "tanh": "$v_tanh",
	"floor": "f32x4.floor", "round": "=t t f32x4.floor t t f32x4.floor f- f32.const 0.5 f32x4.splat f32x4.ge one v128.and f+",
	"sin": "#0 $v_sin", "cos": "#2 $v_sin", "erf": "$v_erf",
	"sign":     "=t t f32.const 0 f32x4.splat f32x4.gt one v128.and t f32.const 0 f32x4.splat f32x4.lt one v128.and f-",
	"relu":     "f32.const 0 f32x4.splat f32x4.max",
	"sigmoid":  "f32x4.neg $v_exp one f+ =t one t f/",
	"silu":     "=t t one t f32x4.neg $v_exp one f+ f/ f*",
	"softplus": "=t t f32.const 0 f32x4.splat f32x4.max one t f32x4.abs f32x4.neg $v_exp f+ $v_log f+",
	"elu":      "=t t t $v_exp one f- t f32.const 0 f32x4.splat f32x4.gt v128.bitselect",
	"gelu":     "=t t f32.const 0.5 f32x4.splat f* one t f32.const 0.70710678118654752 f32x4.splat f* $v_erf f+ f*",
}

// operators of two numbers. A and B are the operands.
var operators = map[string]string{
	"add": "A B f+", "sub": "A B f-", "mul": "A B f*", "div": "A B f/",
	"lt": "A B f32x4.lt one v128.and", "gt": "A B f32x4.gt one v128.and",
	"le": "A B f32x4.le one v128.and", "ge": "A B f32x4.ge one v128.and", "eq": "A B f32x4.eq one v128.and",
}

// repeat runs body n times, counting down in the local i.
func repeat(i, n, body string) string {
	return fmt.Sprintf(" %s =%s block loop %s ! br_if 1 %s %s #1 - =%s br 0 end end ", n, i, i, body, i, i)
}

func tensorKernels(g *generator, part []string, rank int) (kernel, bool) {
	arg := func(i int) int { return atoi(part[i]) }
	number := func(x string) string { return x + " f64.convert_i32_u $num_to_str" }
	switch part[0] {
	case "bin": // bin:op:rank:rank (left, right, flags); rank 0 is a number
		// Flags: 1 if left can hold the result, 2 if right can, 4 if left has to.
		ra, rb := arg(2), arg(3)
		apply := func(a, b string) string {
			return strings.NewReplacer("A", a, "B", b).Replace(operators[part[1]])
		}
		const one = "f32.const 1 f32x4.splat =one "
		if ra == 0 || rb == 0 {
			params, own, r := "a:i x:f f:i", "1", ra
			if ra == 0 {
				params, own, r = "x:f a:i f:i", "2", rb
			}
			return kernel{params, "i", "c:i n:i p:i r:i s:v one:v", one + `f #` + own + ` & if:i32 a else a $like:2:` + strconv.Itoa(r) + ` end =c
				x f32.demote_f64 f32x4.splat =s a .data =p c .data =r a .len =n` +
				each("n", "p r", "r", func(load string) string {
					if ra == 0 {
						return apply("s", "p "+load)
					}
					return apply("p "+load, "s")
				}) + "c"}, true
		}
		// The big one has all directions, and the small one goes with every row of it.
		big, small, own, R := "a", "b", "1", max(ra, rb)
		if rb > ra {
			big, small, own = "b", "a", "2"
		}
		r := min(ra, rb)
		fits := "#1"
		for i := range r {
			fits += fmt.Sprintf(" %s %s == &", dim(big, R-r+i, R), dim(small, i, r))
		}
		must := "a b $misfit:" + part[1] + ":" + part[2] + ":" + part[3] + " unreachable" // the left one cannot grow
		if ra == R {
			same := "#1"
			for i := range R {
				same += fmt.Sprintf(" %s %s == &", dim("w", i, R), dim("a", i, R))
			}
			must = same + " ! if " + must + " end"
		}
		spare := ""
		if ra == rb {
			spare = " f #2 & if:i32 b else a $like:2:" + strconv.Itoa(R) + " end"
		} else {
			spare = " " + big + " $like:2:" + strconv.Itoa(R)
		}
		return kernel{"a:i b:i f:i", "i", "c:i n:i p:i q:i r:i i:i rows:i w:i one:v", one + fits + fmt.Sprintf(` ! if
				a b $wide:%s:%d:%d =w
				f #4 & if %s else w a $expand:%d:%d =a end
				w b $expand:%d:%d =b f #3 | =f
			end`, part[1], ra, rb, must, ra, R, rb, R) + `
			f #` + own + ` & if:i32 ` + big + ` else` + spare + ` end =c
			` + big + ` .data =p c .data =r ` + small + ` .len if ` + big + ` .len ` + small + ` .len i32.div_u =rows end` +
			repeat("i", "rows", small+" .data =q "+small+" .len =n"+
				each("n", "p q r", "r", func(load string) string {
					if big == "a" {
						return apply("p "+load, "q "+load)
					}
					return apply("q "+load, "p "+load)
				})) + "c"}, true
	case "wide": // wide:verb:rank:rank -> an empty grid that both fit in
		ra, rb := arg(2), arg(3)
		R := max(ra, rb)
		body := ""
		for i := range R {
			x, y := "#1", "#1"
			if i >= R-ra {
				x = dim("a", i-R+ra, ra)
			}
			if i >= R-rb {
				y = dim("b", i-R+rb, rb)
			}
			body += fmt.Sprintf(` %s =x %s =y x y == y #1 == | if:i32 x else x #1 == if:i32 y else a b $misfit:%s:%d:%d unreachable end end`, x, y, part[1], ra, rb)
		}
		return kernel{"a:i b:i", "i", "x:i y:i", body + " " + makeOf("2", R)}, true
	case "expand": // expand:rank:rank (w, a) -> a, repeated so that it is as large as w
		r, R := arg(1), arg(2)
		return kernel{"w:i a:i", "i", "c:i", fmt.Sprintf("w $like:2:%d =c %s #%d c .data %s #%d a .data #0 $spread c", R, sizesAt("c", R), R, sizesAt("a", r), r)}, true
	case "sum_to": // sum_to:rank:rank (g, a) -> the opposite: g, added up until it is as large as a
		R, r := arg(1), arg(2)
		same := "#1"
		for i := range r {
			same += fmt.Sprintf(" %s %s == &", dim("g", R-r+i, R), dim("a", i, r))
		}
		out := ""
		if r == R {
			out = "g return"
		} else { // the most common case, such as a vector that was added to every row
			out = "g .data =p a .len if g .len a .len i32.div_u =rows end" +
				repeat("i", "rows", "c .data =r a .len =n"+each("n", "p r", "r", func(load string) string { return "r " + load + " p " + load + " f+" })) + " c return"
		}
		return kernel{"g:i a:i", "i", "c:i p:i r:i n:i i:i rows:i", fmt.Sprintf(`a $like:2:%d =c %s if %s end
			%s #%d g .data %s #%d c .data #1 $spread c`, r, same, out, sizesAt("g", R), R, sizesAt("c", r), r)}, true
	case "spread": // (sizes, how many, data, smaller sizes, how many, data, 1 to add the first to the second)
		return kernel{"dd:i dr:i d:i sd:i sr:i s:i back:i", "", "n:i i:i ds:i ss:i same:i", `
			dr sr == =same
			dd i32.load =n
			dd #4 + dr #1 - $prod #2 << =ds
			same if sd i32.load #1 != if sd #4 + sr #1 - $prod #2 << =ss end end
			dr #1 == if` +
			repeat("i", "n", `back if s s f32.load d f32.load f32.add f32.store else d s f32.load f32.store end d ds + =d s ss + =s`) + `
			else` +
			repeat("i", "n", `dd #4 + dr #1 - d same if:i32 sd #4 + else sd end same if:i32 sr #1 - else sr end s back $spread d ds + =d s ss + =s`) + `end`}, true
	case "prod": // (address, count): multiplies sizes
		return kernel{"p:i n:i", "i", "x:i i:i", "#1 =x" + repeat("i", "n", "x p i32.load * =x p #4 + =p") + "x"}, true

	case "where": // where:rank:rank:rank (mask, a, b): a where the mask is not 0
		rm, ra, rb := arg(1), arg(2), arg(3)
		r := max(rm, ra)
		R := max(r, rb)
		return kernel{"m:i a:i b:i", "i", "w:i n:i p:i q:i s:i r:i c:i", fmt.Sprintf(`m a $wide:where:%d:%d b $wide:where:%d:%d =w
			w m $expand:%d:%d =m w a $expand:%d:%d =a w b $expand:%d:%d =b`, rm, ra, r, rb, rm, R, ra, R, rb, R) + `
			m .data =p a .data =q b .data =s m .data =r w .len =n` +
			each("n", "p q s r", "r", func(load string) string {
				return "q " + load + " s " + load + " p " + load + " f32.const 0 f32x4.splat f32x4.ne v128.bitselect"
			}) + "m"}, true
	case "one": // a vector with one number, which fits everything
		return kernel{"x:f", "i", "c:i", "#1 $vector:2 =c c .data x f32.demote_f64 f32.store c"}, true
	case "clamp": // clamp:rank (a, low, high, 1 if a can hold the result)
		return kernel{"a:i l:f h:f f:i", "i", "c:i n:i p:i r:i lo:v hi:v", `l f32.demote_f64 f32x4.splat =lo h f32.demote_f64 f32x4.splat =hi
			f if:i32 a else a $like:2:` + part[1] + ` end =c a .data =p c .data =r a .len =n` +
			each("n", "p r", "r", func(load string) string { return "p " + load + " lo f32x4.max hi f32x4.min" }) + "c"}, true
	case "leaky": // leaky:rank (a, slope, 1 if a can hold the result)
		return kernel{"a:i x:f f:i", "i", "c:i n:i p:i r:i s:v t:v", `x f32.demote_f64 f32x4.splat =s
			f if:i32 a else a $like:2:` + part[1] + ` end =c a .data =p c .data =r a .len =n` +
			each("n", "p r", "r", func(load string) string {
				return "p " + load + " :t t s f* t f32.const 0 f32x4.splat f32x4.gt v128.bitselect"
			}) + "c"}, true
	case "pow": // pow:rank (a, exponent, 1 if a can hold the result)
		// Small whole exponents multiply; others go through exp and log.
		return kernel{"a:i y:f f:i", "i", "c:i n:i p:i r:i s:v e:i whole:i t:v", `y f32.demote_f64 f32x4.splat =s
			y f64.abs i32.trunc_sat_f64_u =e y f64.abs e f64.convert_i32_u f64.eq e #64 < & =whole
			f if:i32 a else a $like:2:` + part[1] + ` end =c a .data =p c .data =r a .len =n` +
			each("n", "p r", "r", func(load string) string {
				return "p " + load + ` =t whole if
					t e $v_powi =t y f64.const 0 f64.lt if f32.const 1 f32x4.splat t f/ =t end
				else t $v_log s f* $v_exp =t end t`
			}) + "c"}, true

	// ---- Along one direction ----

	case "axis": // (direction, how many there are): counts from the end if negative
		return kernel{"x:f n:i", "i", "y:f", `x x f64.const 0 f64.lt if:f64 n f64.convert_i32_u else f64.const 0 end f64.add =y
			y y f64.floor f64.ne y f64.const 0 f64.lt | y n f64.convert_i32_u f64.ge |
			if ` + g.words("there is no direction ") + ` x $num_to_str $concat ` + g.words(" in something with ") + ` $concat ` + number("n") + ` $concat $doom unreachable end
			y i32.trunc_sat_f64_u`}, true
	case "reduce": // reduce:op:rank (a, direction) -> one direction less
		op, start := map[string]string{"sum": "f+", "mean": "f+", "max": "f32x4.max", "min": "f32x4.min"}[part[1]], map[string]string{"max": "-Inf", "min": "Inf"}[part[1]]
		sizes := ""
		for i := range rank - 1 {
			sizes += fmt.Sprintf(" a #12 + #%d #%d axis >= + #2 << + i32.load", i, i)
		}
		fill, end, whole := "", "", "$r_"+part[1]
		if start != "" {
			fill = "c f64.const " + start + " $fill:2"
		}
		if part[1] == "mean" {
			whole = "$r_sum"
			end = fmt.Sprintf(" c m f64.convert_i32_u #1 $bin:div:%d:0 drop", rank-1)
		}
		return kernel{"a:i x:f", "i", "axis:i c:i outer:i m:i inner:i i:i j:i p:i r:i q:i n:i", `x #` + part[2] + ` $axis =axis` + sizes + " " + makeOf("2", rank-1) + ` =c
			a #12 + axis $prod =outer a #12 + axis #2 << + i32.load =m a #16 + axis #2 << + #` + strconv.Itoa(rank-1) + ` axis - $prod =inner
			` + fill + ` a .data =p c .data =r
			inner #1 == if` +
			repeat("i", "outer", "r p m "+whole+" f32.demote_f64 f32.store p m #2 << + =p r #4 + =r") + `
			else` +
			repeat("i", "outer", repeat("j", "m", "r =q inner =n"+
				each("n", "p q", "q", func(load string) string { return "q " + load + " p " + load + " " + op }))+
				" r inner #2 << + =r") + "end" + end + " c"}, true
	case "unreduce": // unreduce:rank (g, a, direction) -> as large as a: g again and again in that direction
		return kernel{"g:i a:i x:f", "i", "axis:i c:i outer:i m:i inner:i i:i j:i p:i r:i", `x #` + part[1] + ` $axis =axis a $like:2:` + part[1] + ` =c
			a #12 + axis $prod =outer a #12 + axis #2 << + i32.load =m a #16 + axis #2 << + #` + strconv.Itoa(rank-1) + ` axis - $prod #2 << =inner
			g .data =p c .data =r` +
			repeat("i", "outer", repeat("j", "m", "r p inner memory.copy r inner + =r")+" p inner + =p") + " c"}, true
	case "cumsum": // cumsum:rank (a, direction, 1 to start at the end) -> each number with all before it in that direction
		at := sizesAt("a", rank)
		return kernel{"a:i x:f back:f", "i", "axis:i c:i outer:i m:i inner:i i:i j:i p:i r:i u:i v:i q:i n:i turn:i", `x #` + part[1] + ` $axis =axis a $like:2:` + part[1] + ` =c back f64.const 0 f64.ne =turn
			` + at + ` axis $prod =outer ` + at + ` axis #2 << + i32.load =m ` + at + ` #4 + axis #2 << + #` + strconv.Itoa(rank-1) + ` axis - $prod =inner a .data =p c .data =r` +
			repeat("i", "outer", count("j", "m", ` p turn if:i32 m #1 - j - else j end inner * #2 << + =u r u p - + =q inner =n j if
				q turn if:i32 inner #2 << else #0 inner #2 << - end + =v`+each("n", "u v q", "q", func(load string) string { return "u " + load + " v " + load + " f+" })+`
				else q u inner #2 << memory.copy end`)+" p m inner * #2 << + =p r m inner * #2 << + =r") + "c"}, true
	case "patches", "unpatch":
		return patches(part[0] == "unpatch"), true
	case "packed", "unpacked":
		return packedKernel(g, part[0] == "packed"), true
	case "join": // join:rank (a, b, direction)
		check, sizes := "#1", ""
		for i := range rank {
			x, y := dim("a", i, rank), dim("b", i, rank)
			check += fmt.Sprintf(" %s %s == axis #%d == | &", x, y, i)
			sizes += fmt.Sprintf(" %s axis #%d == if:i32 %s else #0 end +", x, i, y)
		}
		at := func(x string) string { return sizesAt(x, rank) }
		return kernel{"a:i b:i x:f", "i", "axis:i c:i outer:i na:i nb:i i:i p:i q:i r:i", `x #` + part[1] + ` $axis =axis ` + check + ` ! if a b $misfit:join:` + part[1] + `:` + part[1] + ` unreachable end
			` + sizes + " " + makeOf("2", rank) + ` =c ` + at("a") + ` axis $prod =outer
			` + at("a") + ` axis #2 << + #` + part[1] + ` axis - $prod #2 << =na ` + at("b") + ` axis #2 << + #` + part[1] + ` axis - $prod #2 << =nb
			a .data =p b .data =q c .data =r` +
			repeat("i", "outer", "r p na memory.copy r na + =r p na + =p r q nb memory.copy r nb + =r q nb + =q") + "c"}, true
	case "take": // take:rank (a, number[]) -> those rows, or elements of a vector
		sizes := "k .len"
		for i := 1; i < rank; i++ {
			sizes += " " + dim("a", i, rank)
		}
		return kernel{"a:i k:i", "i", "c:i w:i i:i r:i", sizes + " " + makeOf("2", rank) + " =c " + product("a", 1, rank, rank) + " #2 << =w c .data =r" +
			count("i", "k .len", "r a .data k .data i #3 << + f64.load "+dim("a", 0, rank)+" $bounds w * + w memory.copy r w + =r") + "c"}, true
	case "transpose": // transpose:rank: swaps the last two
		sizes := ""
		for i := range rank - 2 {
			sizes += " " + dim("a", i, rank)
		}
		return kernel{"a:i", "i", "c:i i:i j:i b:i rows:i cols:i p:i q:i to:i", dim("a", rank-2, rank) + " =rows " + dim("a", rank-1, rank) + " =cols" + sizes + " cols rows " + makeOf("2", rank) + " =c a .data =p c .data =to" +
			repeat("b", product("a", 0, rank-2, rank), count("i", "rows", "to i #2 << + =q"+
				count("j", "cols", "q p f32.load f32.store p #4 + =p q rows #2 << + =q"))+" to rows cols * #2 << + =to") + "c"}, true
	case "permute": // permute:rank (a, directions...)
		params, body, sizes := "a:i", "#"+strconv.Itoa(4*rank)+" $alloc =s", ""
		for i := range rank {
			params += fmt.Sprintf(" x%d:f", i)
			body += fmt.Sprintf(` x%d #%d $axis =k seen #1 k << & if `+g.words("every direction can only be there once")+` $doom unreachable end seen #1 k << | =seen
				s a #16 + k #2 << + #%d k - $prod #2 << i32.store %d`, i, rank, rank-1, 4*i)
			sizes += fmt.Sprintf(" a #12 + x%d #%d $axis #2 << + i32.load", i, rank)
		}
		return kernel{params, "i", "c:i k:i seen:i s:i", body + sizes + " " + makeOf("2", rank) + " =c " + sizesAt("c", rank) + " s #" + part[1] + " a .data c .data $walk drop c"}, true
	case "walk": // (sizes, steps, how many, from, to) -> where it stopped
		return kernel{"d:i s:i r:i p:i q:i", "i", "i:i", "r ! if q p f32.load f32.store q #4 + return end" +
			repeat("i", "d i32.load", `r #1 == if q p f32.load f32.store q #4 + =q else d #4 + s #4 + r #1 - p q $walk =q end p s i32.load + =p`) + "q"}, true

	// ---- Matrices ----

	case "matmul": // matmul:rank:rank
		ra, rb := arg(1), arg(2)
		k, cols, rows := dim("a", ra-1, ra), dim("b", rb-1, rb), dim("a", ra-2, ra)
		check := k + " " + dim("b", rb-2, rb) + " !="
		sizes, batches := "", "#1"
		for i := range ra - 2 {
			sizes += " " + dim("a", i, ra)
			if rb > 2 {
				check += fmt.Sprintf(" %s %s != |", dim("a", i, ra), dim("b", i, rb))
				batches += " " + dim("a", i, ra) + " *"
			}
		}
		if rb == 2 { // all rows at once
			rows = product("a", 0, ra-1, ra)
		}
		return kernel{"a:i b:i", "i", "c:i i:i p:i q:i r:i k:i rows:i cols:i", check + fmt.Sprintf(` if a b $misfit:@:%d:%d unreachable end`, ra, rb) + `
			` + k + ` =k ` + rows + ` =rows ` + cols + ` =cols` + sizes + " " + dim("a", ra-2, ra) + " cols " + makeOf("2", ra) + ` =c a .data =p b .data =q c .data =r` +
			repeat("i", batches, "p q r rows k cols $mm_into p rows k * #2 << + =p q k cols * #2 << + =q r rows cols * #2 << + =r") + "c"}, true

	// ---- Chance ----

	// Every number comes from the seed and its place alone, so it is the same on
	// all machines.
	case "mix": // splitmix64
		return kernel{"x:l", "l", "", `x x i64.const 30 i64.shr_u i64.xor i64.const -4658895280553007687 i64.mul =x
			x x i64.const 27 i64.shr_u i64.xor i64.const -7723592293110705685 i64.mul =x x x i64.const 31 i64.shr_u i64.xor`}, true
	case "bits": // (seed, i)
		return kernel{"seed:f i:i", "l", "", "seed i64.reinterpret_f64 $mix i i64.extend_i32_u i64.const 1 i64.add i64.const -7046029254386353131 i64.mul i64.add $mix"}, true
	case "uniform": // (grid, seed): fills it with numbers from 0 to 1
		return kernel{"a:i seed:f", "i", "i:i", count("i", "a .len", `a .data i #2 << +
			seed i $bits i64.const 40 i64.shr_u i32.wrap_i64 f64.convert_i32_u f64.const 5.9604644775390625e-8 f64.mul f32.demote_f64 f32.store`) + "a"}, true
	case "normal": // the same with the normal distribution
		return kernel{"a:i seed:f", "i", "i:i b:l u:f v:f", count("i", "a .len", `seed i $bits =b
			b i64.const 40 i64.shr_u i32.wrap_i64 #1 + f64.convert_i32_u f64.const 5.9604644775390625e-8 f64.mul =u
			b i32.wrap_i64 #8 >> f64.convert_i32_u f64.const 3.7450702829239286e-7 f64.mul =v
			a .data i #2 << + u f32.demote_f64 f32x4.splat $v_log f32.const -2 f32x4.splat f* f32x4.sqrt
			v f32.demote_f64 f32x4.splat #2 $v_sin f* f32x4.extract_lane 0 f32.store`) + "a"}, true
	case "drops": // drops:rank (a, rate, seed) -> 0 or 1 / (1 - rate), to multiply a with
		return kernel{"a:i rate:f seed:f", "i", "", `rate f64.const 0 f64.ge rate f64.const 1 f64.lt & ! if ` + g.words("a rate has to be from 0 to 1, not ") + ` rate $num_to_str $concat $doom unreachable end
			a $like:2:` + part[1] + ` seed $uniform rate #1 $bin:ge:` + part[1] + `:0 f64.const 1 rate f64.sub #1 $bin:div:` + part[1] + `:0`}, true

	// ---- Rows of chances ----

	case "log_softmax": // log_softmax:rank (a, 1 if it can hold the result)
		return kernel{"a:i f:i", "i", "c:i n:i p:i r:i i:i w:i s:v start:i x:v sum:v", `f if:i32 a else a $like:2:` + part[1] + ` end =c
			a .data =p c .data =r ` + dim("a", rank-1, rank) + " =w" +
			repeat("i", product("a", 0, rank-1, rank), `p w $r_max f32.demote_f64 f32x4.splat =s w =n r =start f32.const 0 f32x4.splat =sum`+
				each("n", "p r", "r", func(load string) string { return "p " + load + " s f-" })+
				`start w $r_expsum f32.demote_f64 f32x4.splat $v_log =s w =n start =r`+
				each("n", "r", "r", func(load string) string { return "r " + load + " s f-" })) + "c"}, true
	case "r_expsum": // (data, count)
		return kernel{"p:i n:i", "f", "s:v x:v", each("n", "p", "", func(load string) string {
			if load == "v128.load" {
				return "p v128.load $v_exp =x s x f64x2.promote_low_f32x4 f64x2.add x x i64x2.high_twice f64x2.promote_low_f32x4 f64x2.add =s"
			}
			return "s p v128.load32_splat $v_exp f32x4.extract_lane 0 f64.promote_f32 f64x2.splat #0 f64.convert_i32_u f64x2.replace_lane 1 f64x2.add =s"
		}) + "s f64x2.extract_lane 0 s f64x2.extract_lane 1 f64.add"}, true
	case "cross_entropy": // (rows of scores, number[] with the right place in each)
		return kernel{"a:i b:i", "f", "l:i i:i s:f", `a .d0 b .len != if a b $misfit:compare:2:1 unreachable end a #0 $log_softmax:2 =l` +
			count("i", "b .len", "s l .data i a .d1 * b .data i #3 << + f64.load a .d1 $bounds + #2 << + f32.load f64.promote_f32 f64.sub =s") +
			"s a .d0 f64.convert_i32_u f64.div"}, true
	}
	return kernel{}, false
}

// patches makes patches(a, height, width, stride, padding): a row for every place where a part
// of that size fits into a picture, with the numbers there. With back, unpatch(g, a, ...) adds
// up such rows to pictures like a.
func patches(back bool) kernel {
	params, start := "a:i kh:f kw:f s:f z:f", "a .d0 H * W * C A * B * $grid:2:2 =c c .data =q a .data =p"
	move := "q p at m + #2 << + f32.load f32.store"
	if back {
		params, start = "g:i "+params, "a $like:2:4 =c c .data =p g .data =q"
		move = "p at m + #2 << + =u u u f32.load q f32.load f32.add f32.store"
	}
	return kernel{params, "i", "c:i A:i B:i T:i Z:i C:i h:i w:i H:i W:i i:i y:i x:i ch:i l:i m:i row:i at:i p:i q:i u:i", patchSizes + start +
		count("i", "a .d0", count("y", "H", count("x", "W", count("ch", "C", count("l", "A", `y T * l + Z - =row row h < if
			i C * ch + h * row + w * x T * + Z - =at`+count("m", "B", "x T * m + Z - w < if "+move+" end q #4 + =q")+
			"else q B #2 << + =q end"))))) + "c"}
}

// packedKernel makes packed(a, places, scales, height, width, bits), which multiplies a with
// a matrix in few bits, or unpacked(places, scales, ...), which makes the matrix. In memory
// there are 8 columns after another: a number for each of the 8 in every row, and after 32
// rows other scales. For many rows of a, it multiplies with 64 columns at a time.
func packedKernel(g *generator, times bool) kernel {
	spare := "#" + strconv.Itoa(g.reserve(32))
	shifts := ""
	for i := range 8 {
		shifts += fmt.Sprintf(" %s #%d i32.store %d", spare, 1<<(28-4*i), 4*i)
	}
	params, start, end := "b:i d:i height:f wide:f bits:f", "k cols $grid:2:2 =c #8 =step k #5 << =room", ""
	if times {
		params, start = "a:i "+params, "a .d0 =rows rows cols $grid:2:2 =c rows #8 < if:i32 #8 else #64 end =step k rows + step * #2 << =room"
		end = "t #0 rows span * #2 << memory.fill a .data p t rows k span #0 $mm " + count("i", "rows", "c .data i cols * j + #2 << + t i span * #2 << + many memory.copy")
	} else {
		end = count("i", "k", "c .data i cols * j + #2 << + p i #5 << + many memory.copy")
	}
	bytes := func(at string) string {
		return "q v128.load32_zero " + at + " i16x8.extend_low_i8x16_s i32x4.extend_low_i16x8_s"
	}
	part := func(scale string) string { return " f32x4.convert_i32x4_s " + scale + " f*" }
	return kernel{params, "i", "c:i k:i cols:i rows:i room:i start:i p:i t:i u:i q:i s:i i:i j:i l:i many:i step:i span:i m:v n:v x:v y:v v:v",
		"height i32.trunc_sat_f64_u =k wide i32.trunc_sat_f64_u =cols " + start + ` k ! cols ! | if c return end
		room f64.convert_i32_u $room top =start room $alloc =p p k step * #2 << + =t b .data =q d .data =s` + shifts + " " + spare + " v128.load =m " + spare + ` v128.load 16 =n
		loop
			cols j - #7 + #-8 & =span span step > if step =span end
			p =u ` + count("l", "span #3 >>", count("i", "k", `i #31 & ! if s v128.load =x s v128.load 16 =y s #32 + =s end
			bits f64.const 4 f64.eq if
				q v128.load32_splat =v q #4 + =q
				u v m i32x4.mul #28 i32x4.shr_s`+part("x")+` v128.store
				u v n i32x4.mul #28 i32x4.shr_s`+part("y")+` v128.store 16
			else
				u `+bytes("0")+part("x")+` v128.store
				u `+bytes("4")+part("y")+` v128.store 16
				q #8 + =q
			end
			u #32 + =u`)) + ` cols j - =many many span > if span =many end many #2 << =many ` + end + `
			$now drop
			j span + =j j cols < br_if 0
		end
		start #0 top start - memory.fill start =top c`}
}

const patchSizes = `kh i32.trunc_sat_f64_u =A kw i32.trunc_sat_f64_u =B s i32.trunc_sat_f64_u =T z i32.trunc_sat_f64_u =Z
	a i32.load 16 =C a i32.load 20 =h a i32.load 24 =w h Z #1 << + A - T i32.div_u #1 + =H w Z #1 << + B - T i32.div_u #1 + =W `

func init() {
	for name, k := range map[string]kernel{
		// v_powi(x, n) multiplies x with itself.
		"v_powi": {"x:v n:i", "v", "r:v", `f32.const 1 f32x4.splat =r
			block loop n ! br_if 1 n #1 & if r x f* =r end x x f* =x n #1 >> =n br 0 end end r`},
		// v_sin(x, shift): with a shift of 2 it is the cosine. After Cephes.
		"v_sin": {"x:v shift:i", "v", "a:v j:v y:v z:v s:v c:v", vec(`
			x f32x4.abs =a
			a 1.27323954473516f f* i32x4.trunc_sat_f32x4_s #1 i32x4.splat i32x4.add #-2 i32x4.splat v128.and =j
			j f32x4.convert_i32x4_s =y
			a y 0.78515625f f* f- y 2.4187564849853515625e-4f f* f- y 3.77489497744594108e-8f f* f- =a
			a a f* =z
			-1.9515295891e-4f z f* 8.3321608736e-3f f+ z f* -1.6666654611e-1f f+ z f* a f* a f+ =s
			2.443315711809948e-5f z f* -1.388731625493765e-3f f+ z f* 4.166664568298827e-2f f+ z f* z f* z 0.5f f* f- 1f f+ =c
			j shift i32x4.splat i32x4.add =j
			s c j #2 i32x4.splat v128.and #0 i32x4.splat i32x4.eq v128.bitselect
			j #4 i32x4.splat v128.and #29 i32x4.shl v128.xor
			x -0f v128.and shift ! if:i32 #-1 else #0 end i32x4.splat v128.and v128.xor`)},
		// Two approximations: near 0, and for the rest.
		"v_erf": {"x:v", "v", "a:v s:v r:v u:v near:v", vec(`
			x f32x4.abs 4f f32x4.min =a x x f* =s
			-5.96761703e-4f s f* 4.99119423e-3f f+ s f* -2.67681349e-2f f+ s f* 1.12819925e-1f f+ s f* -3.76125336e-1f f+ s f* 1.28379166e-1f f+ x f* x f+ =near
			a a f* =s
			-1.72853470e-5f a f* 3.83197126e-4f f+ =r
			-3.88396438e-3f a f* 2.42546219e-2f f+ =u
			r s f* u f+ a f* -1.06777877e-1f f+ a f* -6.34846687e-1f f+ a f* -1.28717512e-1f f+ a f* a f- =r
			near
			1f r $v_exp f- x -0f v128.and v128.or
			a 0.927734375f f32x4.le v128.bitselect =r
			x r x x f32x4.ne v128.bitselect`)},
	} {
		sharedKernels[name] = k
	}
}
