package compiler

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Operations on whole matrices on the graphics card
//
// In a program that multiplies matrices or has chants with @gpu, operations on vectors and
// matrices can go to the card as well. Nobody waits for them: the host sends the work and goes
// on, and the result is a list that is newer on the card; see cards.go. The program only waits
// when it needs a number from there.
//
// The kernel "c0:name" does the same as "name"; bits of the number say which operands nobody
// needs afterwards. A multiplication asks the host whether the card
// would be faster. The others go there if the card has something newer of their operands,
// because then the numbers need not come back, or if they are large. Otherwise the processor does it, after it has
// made sure that its operands are up to date.
//
// What the shader needs is in 32 words of memory; gpu/shader/work.wgsl says what they are.

const (
	workWords = 32
	workLists = 3 // where the addresses of the lists are
	workFlags = 7
	workOwn   = 8
	workLeast = 1 << 18 // see host/works.go
)

type workJSON struct {
	Code    string `json:"code"`
	At      int    `json:"at"`
	Lists   int    `json:"lists"`             // how many operands
	Big     bool   `json:"big,omitempty"`     // it may start on the card
	Changes int    `json:"changes,omitempty"` // how many more it changes, instead of making a new one
	Uses    uint32 `json:"uses"`              // see cards.go
}

// work is an operation that the card can do.
type work struct {
	lists   string // the operands, by the names of the parameters
	changes string // more of them, which it changes; then it makes no new one
	early   string // code before everything, also for the processor
	locals  string
	first   string   // code before everything
	fits    string   // code for whether the card can do it, if that is not certain
	made    string   // code that makes the result
	given   []string // code for the words from 8 on
	flags   string   // code for word 7
	count   string   // code for the number of rounds
	cost    string   // code for how many steps each has
	end     string   // code after it, if the result is not c
	code    string   // of the shader
	quick   string   // the same if "even" is not 0
	even    string
	big     bool
}

// carded reports whether there is a kernel for the card.
func carded(name string) bool {
	part := strings.Split(name, ":")
	arg := func(i int) int { return atoi(part[i]) }
	switch part[0] {
	case "copyf", "reshapef", "rowf", "slicef": // those of floats
		return true
	case "descend", "adam":
		return Type(part[1]).isFloats()
	case "sum_to":
		return arg(1) <= 6
	case "der", "back_softmax", "back_log_softmax", "back_entropy", "unreduce", "filled", "like_shape", "cut", "patches", "unpatch", "packed", "cumsum", "add_to_it", "add_at", "add_rows":
		return true
	case "bin", "matmul", "un", "softmax", "log_softmax", "clamp", "leaky", "pow", "reduce", "join", "take", "transpose", "sum", "mean", "max", "min", "cross_entropy", "argmax":
		return true
	case "permute":
		return arg(1) <= 6
	case "where":
		return max(arg(1), arg(2), arg(3)) <= 6
	}
	return false
}

// shaderFunctions are those of "functions" in tensors.go.
var shaderFunctions = map[string]string{
	"neg": "-x", "abs": "abs(x)", "sqrt": "sqrt(x)", "exp": "exp(x)", "log": "log(x)", "tanh": "high_tanh(x)", "floor": "floor(x)", "round": "even(x)",
	"sin": "sin(x)", "cos": "cos(x)", "erf": "erf(x)", "sign": "sign(x)", "relu": "max(x, 0f)", "sigmoid": "sigmoid(x)", "silu": "x * sigmoid(x)",
	"softplus": "max(x, 0f) + log(1f + exp(-abs(x)))", "elu": "select(exp(x) - 1f, x, x > 0f)", "gelu": "x * 0.5f * (1f + erf(x * 0.70710678118654752f))",
}

var shaderOperators = map[string]string{
	"add": "x + y", "sub": "x - y", "mul": "x * y", "div": "x / y", "lt": "select(0f, 1f, x < y)", "gt": "select(0f, 1f, x > y)",
	"le": "select(0f, 1f, x <= y)", "ge": "select(0f, 1f, x >= y)", "eq": "select(0f, 1f, x == y)",
}

// shaderOf writes a shader in which each round makes number i of the result, or whatever body does.
func shaderOf(lists int, body string) string {
	return shaderWith(lists, body, "to")
}

// shaderWith is the same with names for what it changes.
func shaderWith(lists int, body string, changes ...string) string {
	out := ""
	for i := range lists {
		out += fmt.Sprintf("@group(0) @binding(%d) var<storage, read> %c: array<f32>;\n", 2+i, 'a'+i)
	}
	for i, name := range changes {
		out += fmt.Sprintf("@group(0) @binding(%d) var<storage, read_write> %s: array<f32>;\n", 2+lists+i, name)
	}
	return out + fmt.Sprintf(`@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u) {
  let i = id.x + w(0u);
  if (i >= w(1u)) { return; }
  %s
}
`, body)
}

// shaderSlopes are the "derivatives" in gradients.go: x is the argument, o the result and g
// what comes back for it.
var shaderSlopes = map[string]string{
	"abs": "g * sign(x)", "sqrt": "g * 0.5f / o", "exp": "g * o", "log": "g / x", "tanh": "g * (1f - o * o)", "sigmoid": "g * o * (1f - o)",
	"relu": "select(0f, g, x > 0f)", "sin": "g * cos(x)", "cos": "-g * sin(x)", "erf": "g * 1.1283791670955126f * exp(-x * x)",
	"gelu": "g * (0.5f * (1f + erf(x * 0.70710678118654752f)) + x * 0.3989422804014327f * exp(-0.5f * x * x))",
	"silu": "g * (sigmoid(x) + o * (1f - sigmoid(x)))", "softplus": "g * sigmoid(x)", "elu": "select(g * (o + 1f), g, x > 0f)",
	"leaky": "select(g * f(8u), g, x > 0f)", "clamp": "select(0f, g, x == o)",
}

// stepsOf pushes how far apart neighbours in each of R directions are in x.
func stepsOf(x string, r, R int) []string {
	var out []string
	for d := range R {
		if d < R-r {
			out = append(out, "#0")
			continue
		}
		i := d - (R - r)
		out = append(out, dim(x, i, r)+" #1 == if:i32 #0 else "+product(x, i+1, r, r)+" end")
	}
	return out
}

func sizesOf(x string, r int) (out []string) {
	for i := range r {
		out = append(out, dim(x, i, r))
	}
	return out
}

const bitsOf = " f32.demote_f64 i32.reinterpret_f32"

func (g *generator) workFor(name string) work {
	part := strings.Split(name, ":")
	arg := func(i int) int { return atoi(part[i]) }
	rank := 0
	if len(part) > 1 {
		rank = atoi(part[len(part)-1])
	}
	like := "a $like:2:" + strconv.Itoa(rank)
	simple := func(locals, value string, given ...string) work { // from one number to another
		return work{lists: "a", made: like, given: given, count: "a .len", cost: "#1", code: shaderOf(1, "let x = a[i];\n  to[i] = "+value+";")}
	}
	switch part[0] {
	// ---- For gradients ----

	case "der":
		return work{lists: "g a o", made: like, given: []string{"x" + bitsOf}, count: "a .len", cost: "#1",
			code: shaderOf(3, "let g = a[i];\n  let x = b[i];\n  let o = c[i];\n  to[i] = "+shaderSlopes[part[1]]+";")}
	case "back_softmax", "back_log_softmax":
		first, value := "a[at + j] * b[at + j]", "b[at + j] * (a[at + j] - sum)"
		if part[0] == "back_log_softmax" {
			first, value = "a[at + j]", "a[at + j] - exp(b[at + j]) * sum"
		}
		return work{lists: "g o", made: "g $like:2:" + strconv.Itoa(rank), given: []string{dim("g", rank-1, rank)}, count: product("g", 0, rank-1, rank), cost: dim("g", rank-1, rank) + " #1 <<",
			code: shaderOf(2, "let n = w(8u);\n  let at = i * n;\n  var sum = 0f;\n  for (var j = 0u; j < n; j++) { sum += "+first+"; }\n  for (var j = 0u; j < n; j++) { to[at + j] = "+value+"; }")}
	case "back_entropy": // like "cross_entropy"
		return work{lists: "a k", locals: "k:i i:i", first: "b .len $vector:2 =k " + count("i", "b .len", "k .data i #2 << + b .data i #3 << + f64.load i32.trunc_sat_f64_u i32.store"),
			made: "a $like:2:2", given: []string{"a .d1", "g a .d0 f64.convert_i32_u f64.div" + bitsOf}, count: "a .d0", cost: "a .d1 #2 <<",
			code: shaderOf(2, "let n = w(8u);\n  let at = i * n;\n  var most = a[at];\n  for (var j = 1u; j < n; j++) { most = max(most, a[at + j]); }\n  var sum = 0f;\n  for (var j = 0u; j < n; j++) { sum += exp(a[at + j] - most); }\n  let right = bitcast<u32>(b[i]);\n  for (var j = 0u; j < n; j++) { to[at + j] = (exp(a[at + j] - most) / sum - select(0f, 1f, j == right)) * f(9u); }")}
	case "unreduce":
		return work{lists: "g", locals: "axis:i", first: "x #" + part[1] + " $axis =axis", made: like,
			given: []string{"a #12 + axis #2 << + i32.load", "a #16 + axis #2 << + #" + strconv.Itoa(rank-1) + " axis - $prod"}, count: "c .len", cost: "#1",
			code: shaderOf(1, "let inner = w(9u);\n  let row = i / inner;\n  to[i] = a[row / w(8u) * inner + i - row * inner];")}
	case "filled":
		return work{lists: "a", made: like, given: []string{"x" + bitsOf}, count: "a .len", cost: "#1", code: shaderOf(1, "to[i] = select(a[i], f(8u), w(1u) > 0u);")}
	case "like_shape":
		return work{lists: "g", made: like, count: "g .len", cost: "#1", code: shaderOf(1, "to[i] = a[i + w(8u)];")}
	case "cut":
		inner := func(x string) string {
			return sizesAt(x, rank) + " axis #2 << + #" + strconv.Itoa(rank) + " axis - $prod"
		}
		return work{lists: "g", locals: "axis:i", first: "x #" + strconv.Itoa(rank) + " $axis =axis", made: like,
			given: []string{inner("a"), inner("g"), "last if:i32 " + inner("g") + " " + inner("a") + " - else #0 end"}, count: "c .len", cost: "#1",
			code: shaderOf(1, "let row = i / w(8u);\n  to[i] = a[row * w(9u) + w(10u) + i - row * w(8u)];")}
	case "cumsum":
		at := sizesAt("a", rank)
		return work{lists: "a", locals: "axis:i", first: "x #" + strconv.Itoa(rank) + " $axis =axis", made: like,
			given: []string{at + " axis #2 << + i32.load", at + " #4 + axis #2 << + #" + strconv.Itoa(rank-1) + " axis - $prod", "back f64.const 0 f64.ne"},
			count: "a .len if:i32 a .len " + at + " axis #2 << + i32.load i32.div_u else #0 end", cost: at + " axis #2 << + i32.load #1 <<",
			code: shaderOf(1, "let m = w(8u);\n  let inner = w(9u);\n  let start = i / inner * inner * m + i % inner;\n  var sum = 0f;\n  for (var j = 0u; j < m; j++) {\n    let at = start + select(j, m - 1u - j, w(10u) > 0u) * inner;\n    sum += a[at];\n    to[at] = sum;\n  }")}
	case "packed":
		return work{lists: "a b d", made: "a .d0 wide i32.trunc_sat_f64_u $grid:2:2", given: []string{"height i32.trunc_sat_f64_u", "wide i32.trunc_sat_f64_u", "bits i32.trunc_sat_f64_u"},
			count: "a .d0 wide i32.trunc_sat_f64_u #7 + #3 >> *", cost: "height i32.trunc_sat_f64_u #4 <<", code: strings.Replace(shaderOf(3, packedShader), "b: array<f32>", "b: array<u32>", 1)}
	case "patches", "unpatch":
		given := []string{"C", "h", "w", "A", "B", "T", "Z", "H", "W"}
		const locals = "A:i B:i T:i Z:i C:i h:i w:i H:i W:i"
		if part[0] == "patches" {
			return work{lists: "a", locals: locals, first: patchSizes, made: "a .d0 H * W * C A * B * $grid:2:2", given: given, count: "c .len", cost: "#1", code: shaderOf(1, patchesShader)}
		}
		return work{lists: "g", locals: locals, first: patchSizes, made: "a $like:2:4", given: given, count: "c .len", cost: "A B *", code: shaderOf(1, unpatchShader)}
	case "sum_to":
		R, r := arg(1), arg(2)
		if r == R {
			same := "#1"
			for i := range r {
				same += fmt.Sprintf(" %s %s == &", dim("g", i, R), dim("a", i, r))
			}
			like = same + " if g return end"
		} else {
			like = ""
		}
		var sizes []string // of the directions that stay, and then of those that go
		var gone []string
		for i := range R {
			d := dim("g", i, R)
			if i < R-r {
				sizes, gone = append(sizes, "#1"), append(gone, d)
				continue
			}
			x := dim("a", i-R+r, r)
			sizes, gone = append(sizes, x), append(gone, x+" "+d+" == if:i32 #1 else "+d+" end")
		}
		steps := make([]string, R)
		for i := range R {
			steps[i] = product("g", i+1, R, R)
		}
		return work{lists: "g", early: like, made: "a $like:2:" + part[2], given: slices.Concat(sizes, gone, steps), count: "c .len", cost: "c .len if:i32 g .len c .len i32.div_u else #0 end",
			code: shaderOf(1, fmt.Sprintf("var sum = 0f;\n  let start = place(i, %du, %du);\n  let rounds = w(2u);\n  for (var j = 0u; j < rounds; j++) { sum += a[start + spot(j, %du, %du, %du)]; }\n  to[i] = sum;", R, 8+2*R, R, 8+R, 8+2*R))}
	case "add_to_it":
		return work{lists: "h", changes: "v", count: "h .len", cost: "#1", code: shaderOf(1, "to[i] += a[i];")}
	case "add_at":
		return work{lists: "g", changes: "v", given: []string{"at"}, count: "g .len", cost: "#1", code: shaderOf(1, "to[i + w(8u)] += a[i];")}
	case "add_rows": // each row looks through all places, because two may be the same
		return work{lists: "g b", changes: "v", locals: "b:i i:i", fits: "v .len f64.convert_i32_u k .len f64.convert_i32_u f64.mul f64.const 1e9 f64.lt",
			first: "k .len $vector:2 =b " + count("i", "k .len", "b .data i #2 << + k .data i #3 << + f64.load i32.trunc_sat_f64_u i32.store"),
			given: []string{product("v", 1, rank, rank), "k .len"}, count: "v .len", cost: "k .len",
			code: shaderOf(2, "let wide = w(8u);\n  let row = i / wide;\n  var sum = 0f;\n  for (var j = 0u; j < w(9u); j++) {\n    if (bitcast<u32>(b[j]) == row) { sum += a[j * wide + i - row * wide]; }\n  }\n  to[i] += sum;")}
	case "descend":
		return work{lists: "g", changes: "w", fits: "w .len g .len ==", given: []string{"rate" + bitsOf}, count: "w .len", cost: "#1", code: shaderOf(1, "to[i] -= a[i] * f(8u);")}
	case "adam":
		var given []string
		for _, x := range []string{"s f64.load", "s f64.load 8", "f64.const 1 s f64.load 8 f64.sub", "s f64.load 16", "f64.const 1 s f64.load 16 f64.sub", "s f64.load 24", "s f64.load 32", "s f64.load 40", "s f64.load 48"} {
			given = append(given, x+bitsOf)
		}
		return work{lists: "g", changes: "w m v", fits: "w .len g .len == w .len m .len == & w .len v .len == &", given: given, count: "w .len", cost: "#4",
			code: shaderWith(1, "let g = a[i];\n  let first = m[i] * f(9u) + g * f(10u);\n  let second = v[i] * f(11u) + g * g * f(12u);\n  m[i] = first;\n  v[i] = second;\n  to[i] -= (to[i] * f(14u) + first / f(15u) / (sqrt(second / f(16u)) + f(13u))) * f(8u);", "to", "m", "v")}

	// ---- For everything ----

	case "bin":
		ra, rb := arg(2), arg(3)
		value := shaderOperators[part[1]]
		if rb == 0 {
			return work{lists: "a", made: "a $like:2:" + part[2], given: []string{"x" + bitsOf}, count: "a .len", cost: "#1", code: shaderOf(1, "let x = a[i];\n  let y = f(8u);\n  to[i] = "+value+";")}
		}
		if ra == 0 {
			return work{lists: "a", made: "a $like:2:" + part[3], given: []string{"x" + bitsOf}, count: "a .len", cost: "#1", code: shaderOf(1, "let x = f(8u);\n  let y = a[i];\n  to[i] = "+value+";")}
		}
		R := max(ra, rb)
		at := func(x string, bit, steps int) string {
			return fmt.Sprintf("%s[select(place(i, %du, %du), i, (w(7u) & %du) != 0u)]", x, R, steps, bit)
		}
		return work{lists: "a b", made: "a b $wide:" + part[1] + ":" + part[2] + ":" + part[3], given: slices.Concat(sizesOf("c", R), stepsOf("a", ra, R), stepsOf("b", rb, R)),
			flags: "a .len c .len == b .len c .len == #1 << |", count: "c .len", cost: "#1",
			code: shaderOf(2, "let x = "+at("a", 1, 8+R)+";\n  let y = "+at("b", 2, 8+2*R)+";\n  to[i] = "+value+";")}
	case "un":
		return simple("", shaderFunctions[part[1]])
	case "clamp":
		return simple("", "min(max(x, f(8u)), f(9u))", "l"+bitsOf, "h"+bitsOf)
	case "leaky":
		return simple("", "select(x * f(8u), x, x > 0f)", "x"+bitsOf)
	case "pow":
		return simple("", "power(x, f(8u))", "y"+bitsOf)
	case "copyf":
		return work{lists: "a", made: like, count: "a .len", cost: "#1", code: shaderOf(1, "to[i] = a[i + w(8u)];")}
	case "reshapef":
		sizes, product := "", "#1"
		for i := range rank {
			sizes += fmt.Sprintf("d%d ", i)
			product += fmt.Sprintf(" d%d *", i)
		}
		return work{lists: "a", fits: product + " a .len ==", made: sizes + makeOf("2", rank), count: "a .len", cost: "#1", code: shaderOf(1, "to[i] = a[i + w(8u)];")}
	case "rowf":
		sizes := ""
		for i := 1; i < rank; i++ {
			sizes += dim("a", i, rank) + " "
		}
		return work{lists: "a", locals: "at:i", first: "x a .d0 $bounds =at", made: sizes + makeOf("2", rank-1), given: []string{product("a", 1, rank, rank) + " at *"},
			count: "c .len", cost: "#1", code: shaderOf(1, "to[i] = a[i + w(8u)];")}
	case "slicef":
		clamp := func(x string) string {
			return x + " f64.const 0 f64.max " + dim("a", 0, rank) + " f64.convert_i32_u f64.min i32.trunc_sat_f64_u"
		}
		made := makeOf("2", rank)
		for i := rank - 1; i > 0; i-- {
			made = dim("a", i, rank) + " " + made
		}
		return work{lists: "a", locals: "at:i n:i", first: clamp("from") + " =at " + clamp("to") + " =n", fits: "n at i32.gt_u", made: "n at - " + made,
			given: []string{product("a", 1, rank, rank) + " at *"}, count: "c .len", cost: "#1", code: shaderOf(1, "to[i] = a[i + w(8u)];")}
	case "transpose":
		sizes := ""
		for i := range rank - 2 {
			sizes += dim("a", i, rank) + " "
		}
		return work{lists: "a", made: sizes + dim("a", rank-1, rank) + " " + dim("a", rank-2, rank) + " " + makeOf("2", rank), given: []string{dim("a", rank-2, rank), dim("a", rank-1, rank)},
			count: product("a", 0, rank-2, rank) + " " + dim("a", rank-2, rank) + " #7 + #3 >> * " + dim("a", rank-1, rank) + " #7 + #3 >> * #6 <<", cost: "#1", code: shaderOf(1, transposeBody)}
	case "permute":
		sizes, first := "", ""
		var steps []string
		for i := range rank {
			first += fmt.Sprintf("x%d #%d $axis =k%d seen #1 k%d << | =seen ", i, rank, i, i)
			sizes += fmt.Sprintf("a #12 + k%d #2 << + i32.load ", i)
			steps = append(steps, fmt.Sprintf("a #16 + k%d #2 << + #%d k%d - $prod", i, rank-1, i))
		}
		locals := "seen:i"
		for i := range rank {
			locals += fmt.Sprintf(" k%d:i", i)
		}
		return work{lists: "a", locals: locals, first: "#0 =seen " + first, fits: fmt.Sprintf("seen #%d ==", 1<<rank-1), made: sizes + makeOf("2", rank), given: append(sizesOf("c", rank), steps...),
			count: "a .len", cost: "#1", code: shaderOf(1, fmt.Sprintf("to[i] = a[place(i, %du, %du)];", rank, 8+rank))}
	case "where":
		rm, ra, rb := arg(1), arg(2), arg(3)
		r := max(rm, ra)
		R := max(r, rb)
		at := func(x string, bit, steps int) string {
			return fmt.Sprintf("%s[select(place(i, %du, %du), i, (w(7u) & %du) != 0u)]", x, R, steps, bit)
		}
		if R > 5 { // there is no room for more
			return work{}
		}
		return work{lists: "m a b", made: fmt.Sprintf("m a $wide:where:%d:%d b $wide:where:%d:%d", rm, ra, r, rb),
			given: slices.Concat(sizesOf("c", R), stepsOf("m", rm, R), stepsOf("a", ra, R), stepsOf("b", rb, R)),
			flags: "m .len c .len == a .len c .len == #1 << | b .len c .len == #2 << |", count: "c .len", cost: "#1",
			code: shaderOf(3, "let x = "+at("b", 2, 8+2*R)+";\n  let y = "+at("c", 4, 8+3*R)+";\n  to[i] = select(y, x, "+at("a", 1, 8+R)+" != 0f);")}
	case "join":
		check, sizes := "#1", ""
		for i := range rank {
			x, y := dim("a", i, rank), dim("b", i, rank)
			check += fmt.Sprintf(" %s %s == axis #%d == | &", x, y, i)
			sizes += fmt.Sprintf(" %s axis #%d == if:i32 %s else #0 end +", x, i, y)
		}
		part := func(x string) string {
			at := sizesAt(x, rank)
			return at + " axis #2 << + #" + strconv.Itoa(rank) + " axis - $prod"
		}
		return work{lists: "a b", locals: "axis:i", first: "x #" + strconv.Itoa(rank) + " $axis =axis", fits: check, made: sizes + " " + makeOf("2", rank), given: []string{part("a"), part("b")},
			count: "c .len", cost: "#1", code: shaderOf(2, "let one = w(8u);\n  let two = w(9u);\n  let row = i / (one + two);\n  let at = i - row * (one + two);\n  if (at < one) { to[i] = a[row * one + at]; } else { to[i] = b[row * two + at - one]; }")}
	case "take": // the places go along as whole numbers
		sizes := "k .len"
		for i := 1; i < rank; i++ {
			sizes += " " + dim("a", i, rank)
		}
		return work{lists: "a b", locals: "b:i i:i", first: "k .len $vector:2 =b " + count("i", "k .len", "b .data i #2 << + k .data i #3 << + f64.load "+dim("a", 0, rank)+" $bounds i32.store"),
			made: sizes + " " + makeOf("2", rank), given: []string{product("a", 1, rank, rank)}, count: "c .len", cost: "#1",
			code: shaderOf(2, "let wide = w(8u);\n  let row = i / wide;\n  to[i] = a[bitcast<u32>(b[row]) * wide + i - row * wide];")}
	case "reduce":
		sizes := ""
		for i := range rank - 1 {
			sizes += fmt.Sprintf(" a #12 + #%d #%d axis >= + #2 << + i32.load", i, i)
		}
		step, end := map[string]string{"sum": "sum += x;", "mean": "sum += x;", "max": "sum = max(sum, x);", "min": "sum = min(sum, x);"}[part[1]], ""
		if part[1] == "mean" {
			end = " / f32(m)"
		}
		start := "a[at]"
		return work{lists: "a", locals: "axis:i", first: "x #" + part[2] + " $axis =axis", made: sizes + " " + makeOf("2", rank-1),
			given: []string{"a #12 + axis #2 << + i32.load", "a #16 + axis #2 << + #" + strconv.Itoa(rank-1) + " axis - $prod"}, count: "c .len", cost: "a #12 + axis #2 << + i32.load",
			code: shaderOf(1, "let m = w(8u);\n  let inner = w(9u);\n  let outer = i / inner;\n  let at = outer * inner * m + i - outer * inner;\n  var sum = "+start+";\n  for (var j = 1u; j < m; j++) {\n    let x = a[at + j * inner];\n    "+step+"\n  }\n  to[i] = sum"+end+";")}
	case "softmax", "log_softmax":
		value := "exp(a[at + j] - most) / sum"
		if part[0] == "log_softmax" {
			value = "a[at + j] - most - log(sum)"
		}
		return work{lists: "a", made: like, given: []string{dim("a", rank-1, rank)}, count: product("a", 0, rank-1, rank), cost: dim("a", rank-1, rank) + " #1 <<",
			code: shaderOf(1, "let n = w(8u);\n  let at = i * n;\n  var most = a[at];\n  for (var j = 1u; j < n; j++) { most = max(most, a[at + j]); }\n  var sum = 0f;\n  for (var j = 0u; j < n; j++) { sum += exp(a[at + j] - most); }\n  for (var j = 0u; j < n; j++) { to[at + j] = "+value+"; }")}
	case "sum", "mean", "max", "min": // the card does 1024 at a time, and the processor the rest
		step, last := "sum += x;", "sum"
		if part[0] == "max" || part[0] == "min" {
			step, last = "sum = "+part[0]+"(sum, x);", part[0]
		}
		end := "c #1 $current c $" + last + ":1"
		if part[0] == "mean" {
			end += " a .len f64.convert_i32_u f64.div"
		}
		return work{lists: "a", made: "a .len #1023 + #10 >> $vector:2", given: []string{"a .len"}, count: "c .len", cost: "#1024", end: end,
			code: shaderOf(1, "let n = min(w(8u) - i * 1024u, 1024u);\n  var sum = a[i * 1024u];\n  for (var j = 1u; j < n; j++) {\n    let x = a[i * 1024u + j];\n    "+step+"\n  }\n  to[i] = sum;")}
	case "argmax":
		width, rows := dim("a", rank-1, rank), product("a", 0, rank-1, rank)
		end := "c #1 $current rows $new_array =n " + count("i", "rows", "n .data i #3 << + c .data i #2 << + f32.load f64.promote_f32 f64.store") + " n"
		if rank == 1 {
			end = "c #1 $current c .data f32.load f64.promote_f32"
		}
		return work{lists: "a", locals: "n:i i:i rows:i", first: rows + " =rows", made: "rows $vector:2", given: []string{width}, count: "rows", cost: width, end: end,
			code: shaderOf(1, "let n = w(8u);\n  var best = 0u;\n  for (var j = 1u; j < n; j++) {\n    if (a[i * n + j] > a[i * n + best]) { best = j; }\n  }\n  to[i] = f32(best);")}
	case "cross_entropy": // (rows of scores, number[] with the right place in each)
		return work{lists: "a k", locals: "k:i i:i", fits: "a .d0 b .len ==", first: "b .len $vector:2 =k a .d0 b .len == if " +
			count("i", "b .len", "k .data i #2 << + b .data i #3 << + f64.load a .d1 $bounds i32.store") + " end", made: "a .d0 $vector:2", given: []string{"a .d1"}, count: "c .len", cost: "a .d1 #1 <<",
			end:  "c #1 $current c $sum:1 a .d0 f64.convert_i32_u f64.div",
			code: shaderOf(2, "let n = w(8u);\n  let at = i * n;\n  var most = a[at];\n  for (var j = 1u; j < n; j++) { most = max(most, a[at + j]); }\n  var sum = 0f;\n  for (var j = 0u; j < n; j++) { sum += exp(a[at + j] - most); }\n  to[i] = most + log(sum) - a[at + bitcast<u32>(b[i])];")}
	case "matmul":
		ra, rb := arg(1), arg(2)
		k, cols, rows, batches := dim("a", ra-1, ra), dim("b", rb-1, rb), dim("a", ra-2, ra), product("a", 0, ra-2, ra)
		check, sizes := k+" "+dim("b", rb-2, rb)+" ==", ""
		for i := range ra - 2 {
			sizes += dim("a", i, ra) + " "
			if rb > 2 {
				check += fmt.Sprintf(" %s %s == &", dim("a", i, ra), dim("b", i, rb))
			}
		}
		if rb == 2 { // all rows at once
			rows, batches = product("a", 0, ra-1, ra), "#1"
		}
		return work{lists: "a b", big: true, fits: check, made: sizes + dim("a", ra-2, ra) + " " + cols + " " + makeOf("2", ra), given: []string{rows, k, cols},
			count: rows + " #3 + #2 >> " + cols + " #3 + #2 >> * " + batches + " *", cost: k + " #4 <<", even: k + " " + cols + " | #3 & !",
			code: matmulShader, quick: matmulQuick}
	}
	panic("the card cannot do " + name)
}

const packedShader = `let k = w(8u);
  let cols = w(9u);
  let panels = (cols + 7u) / 8u;
  let row = i / panels;
  let panel = i - row * panels;
  let groups = (k + 31u) / 32u;
  var x = vec4f();
  var y = vec4f();
  for (var g = 0u; g < groups; g++) {
    var m = vec4f();
    var n = vec4f();
    let end = min(k, g * 32u + 32u);
    for (var j = g * 32u; j < end; j++) {
      let v = a[row * k + j];
      if (w(10u) == 4u) {
        let q = vec4u(b[panel * k + j]);
        m += v * vec4f(vec4i(q << vec4u(28u, 24u, 20u, 16u)) >> vec4u(28u));
        n += v * vec4f(vec4i(q << vec4u(12u, 8u, 4u, 0u)) >> vec4u(28u));
      } else {
        let at = (panel * k + j) * 2u;
        m += v * vec4f(vec4i(vec4u(b[at]) << vec4u(24u, 16u, 8u, 0u)) >> vec4u(24u));
        n += v * vec4f(vec4i(vec4u(b[at + 1u]) << vec4u(24u, 16u, 8u, 0u)) >> vec4u(24u));
      }
    }
    let s = (panel * groups + g) * 8u;
    x += m * vec4f(c[s], c[s + 1u], c[s + 2u], c[s + 3u]);
    y += n * vec4f(c[s + 4u], c[s + 5u], c[s + 6u], c[s + 7u]);
  }
  let start = row * cols + panel * 8u;
  let many = min(8u, cols - panel * 8u);
  for (var j = 0u; j < many; j++) {
    if (j < 4u) { to[start + j] = x[j]; } else { to[start + j] = y[j - 4u]; }
  }`

const patchStart = `let channels = w(8u);
  let high = w(9u);
  let wide = w(10u);
  let tall = w(11u);
  let across = w(12u);
  let stride = w(13u);
  let padding = w(14u);
  let rows = w(15u);
  let cols = w(16u);
  let size = channels * tall * across;
  `

// Places before the start of a picture are far behind its end, because they wrap around.
const patchesShader = patchStart + `let row = i / size;
  let cell = i % size;
  let y = row / cols % rows * stride + cell / across % tall - padding;
  let x = row % cols * stride + cell % across - padding;
  if (y < high && x < wide) {
    to[i] = a[((row / (rows * cols) * channels + cell / (tall * across)) * high + y) * wide + x];
  } else {
    to[i] = 0f;
  }`

const unpatchShader = patchStart + `let picture = i / (channels * high * wide);
  let channel = i / (high * wide) % channels;
  var sum = 0f;
  for (var l = 0u; l < tall; l++) {
    let y = i / wide % high + padding - l;
    if (y % stride != 0u || y / stride >= rows) { continue; }
    for (var m = 0u; m < across; m++) {
      let x = i % wide + padding - m;
      if (x % stride != 0u || x / stride >= cols) { continue; }
      sum += a[((picture * rows + y / stride) * cols + x / stride) * size + (channel * tall + l) * across + m];
    }
  }
  to[i] = sum;`

// 64 rounds do 8 rows of 8 columns, because jumping through memory is slow.
const transposeBody = `let rows = w(8u);
  let cols = w(9u);
  let across = (rows + 7u) / 8u;
  let tile = i / 64u;
  let size = across * ((cols + 7u) / 8u);
  let start = tile / size * rows * cols;
  let col = tile % size / across * 8u + i % 64u / 8u;
  let row = tile % size % across * 8u + i % 8u;
  if (row < rows && col < cols) { to[start + col * rows + row] = a[start + row * cols + col]; }`

// A round makes 4 rows of 4 columns.
const matmulStart = `  let i = id.x + w(0u);
  if (i >= w(1u)) { return; }
  let rows = w(8u);
  let across = (w(10u) + 3u) / 4u;
  let size = (rows + 3u) / 4u * across;
  let batch = i / size;
  let row = (i - batch * size) / across * 4u;
  let col = (i - batch * size) % across;
  var sum0 = vec4f();
  var sum1 = vec4f();
  var sum2 = vec4f();
  var sum3 = vec4f();
`

const matmulShader = `@group(0) @binding(2) var<storage, read> a: array<f32>;
@group(0) @binding(3) var<storage, read> b: array<f32>;
@group(0) @binding(4) var<storage, read_write> to: array<f32>;
fn put(at: u32, n: u32, x: vec4f) { for (var j = 0u; j < n; j++) { to[at + j] = x[j]; } }
@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u) {
` + matmulStart + `  let k = w(9u);
  let cols = w(10u);
  let start = (batch * rows + row) * k;
  var at = batch * k * cols + col * 4u;
  for (var n = 0u; n < k; n++) {
    let y = vec4f(b[at], b[at + 1u], b[at + 2u], b[at + 3u]);
    sum0 += a[start + n] * y;
    sum1 += a[start + k + n] * y;
    sum2 += a[start + 2u * k + n] * y;
    sum3 += a[start + 3u * k + n] * y;
    at += cols;
  }
  let wide = min(cols - col * 4u, 4u);
  let out = (batch * rows + row) * cols + col * 4u;
  put(out, wide, sum0);
  if (row + 1u < rows) { put(out + cols, wide, sum1); }
  if (row + 2u < rows) { put(out + 2u * cols, wide, sum2); }
  if (row + 3u < rows) { put(out + 3u * cols, wide, sum3); }
}
`

// This is for multiples of 4.
const matmulQuick = `@group(0) @binding(2) var<storage, read> a: array<vec4f>;
@group(0) @binding(3) var<storage, read> b: array<vec4f>;
@group(0) @binding(4) var<storage, read_write> to: array<vec4f>;
@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u) {
` + matmulStart + `  let k = w(9u) / 4u;
  let start = (batch * rows + row) * k;
  var at = batch * k * 4u * across + col;
  for (var n = 0u; n < k; n++) {
    let x0 = a[start + n];
    let x1 = a[start + k + n];
    let x2 = a[start + 2u * k + n];
    let x3 = a[start + 3u * k + n];
    let y0 = b[at];
    let y1 = b[at + across];
    let y2 = b[at + 2u * across];
    let y3 = b[at + 3u * across];
    sum0 += x0.x * y0 + x0.y * y1 + x0.z * y2 + x0.w * y3;
    sum1 += x1.x * y0 + x1.y * y1 + x1.z * y2 + x1.w * y3;
    sum2 += x2.x * y0 + x2.y * y1 + x2.z * y2 + x2.w * y3;
    sum3 += x3.x * y0 + x3.y * y1 + x3.z * y2 + x3.w * y3;
    at += 4u * across;
  }
  let out = (batch * rows + row) * across + col;
  to[out] = sum0;
  if (row + 1u < rows) { to[out + across] = sum1; }
  if (row + 2u < rows) { to[out + 2u * across] = sum2; }
  if (row + 3u < rows) { to[out + 3u * across] = sum3; }
}
`

// cardKernel makes "c0:name".
func (g *generator) cardKernel(name string, loose int) kernel {
	t := g.workFor(name)
	own, _, _ := strings.Cut(name, ":")
	name = withoutCard(name)
	k := g.kernelCode(name)
	var params []string
	for _, p := range strings.Fields(k.params) {
		n, _, _ := strings.Cut(p, ":")
		params = append(params, n)
	}
	reuse := slices.Contains(params, "f")
	second := reuse && params[0] == "x" // a number comes first
	bit := int(int32(g.cards.bit("[]float")))
	lists := strings.Fields(t.lists)
	reads, changes := len(lists), strings.Fields(t.changes)
	lists = append(lists, changes...)
	body := ""
	id := len(g.works)
	at := 0
	if t.code != "" {
		at = g.reserve(4 * workWords)
		g.works = append(g.works, workJSON{Code: t.code, At: at, Lists: reads, Big: t.big, Changes: len(changes), Uses: uint32(bit)})
		if t.quick != "" {
			g.works = append(g.works, workJSON{Code: t.quick, At: at, Lists: len(lists), Big: t.big, Uses: uint32(bit)})
		}
		put := func(word int, code string) string { return fmt.Sprintf(" #0 %s i32.store %d", code, at+4*word) }
		// Without anything newer on the card, only the big ones go there.
		cond := fmt.Sprintf("#0 i32.load %d #%d &", g.cards.at+4, bit) // kinds that have lists there
		if t.big {
			cond = "#1"
		} else {
			cond += fmt.Sprintf(" %s .len #%d i32.ge_u |", lists[0], workLeast)
		}
		if reuse {
			cond += " f #4 & ! &"
		}

		body = cond + " if "
		for i, l := range lists {
			if slices.Contains(params, l) {
				body += put(workLists+i, l)
			} else {
				body += put(workLists+i, "#0")
			}
		}
		number := "#" + strconv.Itoa(id)
		if t.even != "" {
			number += " " + t.even + " +"
			body += put(1, t.count) + put(2, t.cost)
		}
		ask := number + " #0 $work"
		if own == "matmul" {
			ask = t.fits + " if:i32 " + ask + " else #0 end"
		}
		body += " " + ask + " if " + t.first
		fits := t.fits
		if own == "matmul" || fits == "" {
			fits = "#1"
		}
		body += " " + fits + " if"
		if len(changes) == 0 {
			body += " " + t.made + " =c"
		}
		for i, l := range lists {
			body += put(workLists+i, l)
		}
		if len(changes) == 0 {
			body += put(workLists+len(lists), "c")
		}
		if t.flags != "" {
			body += put(workFlags, t.flags)
		}
		for i, code := range t.given {
			body += put(workOwn+i, code)
		}
		body += put(1, t.count) + put(2, t.cost)
		how := fmt.Sprintf("#%d", 1|loose<<2)
		if reuse { // what nobody else has can go
			how = "f #2 << #1 |"
			if second {
				how = "f #1 << #4 & #1 |"
			}
		}
		end := t.end
		if end == "" && len(changes) == 0 {
			end = "c"
		}
		body += " " + number + " " + how + " $work if " + end + " return end end end end "
	}
	for i, l := range lists {
		if !slices.Contains(params, l) {
			continue
		}
		how := "#1"
		if reuse {
			how = fmt.Sprintf("f #%d & if:i32 #3 else #1 end", []int{5, 2, 0}[i+b2i(second)])
		}
		if i >= reads {
			how = "#3"
		}
		body += " " + l + " " + how + " $current"
	}
	body += " " + strings.Join(params, " ") + " $" + name
	if t.big {
		body += fmt.Sprintf(" #%d #2 $work drop", id)
	}
	if t.early != "" {
		body = t.early + " " + body
	}
	return kernel{k.params, k.result, "c:i " + t.locals, body}
}

// unneeded is a kernel that lets the card forget a list that nobody needs anymore.
func (g *generator) unneededKernel() kernel {
	at := g.cards.at
	return kernel{"a:i", "", "", fmt.Sprintf("#0 i32.load %d if a #4 $look end", at+4)}
}

// current is a kernel that makes sure that the program can read a list, or change it with 3.
func (g *generator) currentKernel() kernel {
	at := g.cards.at
	return kernel{"a:i how:i", "", "", fmt.Sprintf("#0 i32.load %d #0 i32.load %d how #2 & #1 >> * | if a how $look end", at, at+4)}
}
