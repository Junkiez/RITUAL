package compiler

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Kernels are the functions behind vectors and matrices. Like the functions in
// runtime.go they are written by hand, but a program only gets those it uses.
// They run on 128-bit vector instructions, 4 floats at a time. What is left over
// goes through the same instructions one by one, so a value never depends on
// where in a vector it is, nor on the machine.
//
// The notation: a name reads a local, "=name" sets it and ":name" does both.
// "#1" is an i32. ".len" and so on read a field of the array on the stack.
//
//	array of floats: [length] [capacity] [data pointer], 4 bytes per element
//	array of halves: the same, 2 bytes per element; of byte or tiny: 1 byte
//	grid:            [length] [length] [data pointer] [rows] [columns], or more sizes

type kernel struct {
	params, result, locals string // "a:i b:f"; i = i32, f = f64, v = v128
	body                   string
}

var shorthand = map[string]string{
	"+": "i32.add", "-": "i32.sub", "*": "i32.mul", "&": "i32.and", "|": "i32.or",
	"<<": "i32.shl", ">>": "i32.shr_u",
	"<": "i32.lt_u", ">": "i32.gt_u", ">=": "i32.ge_u", "==": "i32.eq", "!=": "i32.ne", "!": "i32.eqz",
	".len": "i32.load 0", ".cap": "i32.load 4", ".data": "i32.load 8", ".d0": "i32.load 12", ".d1": "i32.load 16", ".d2": "i32.load 20",
	"f+": "f32x4.add", "f-": "f32x4.sub", "f*": "f32x4.mul", "f/": "f32x4.div",
	"top": "global.get 0", "=top": "global.set 0",
}

// compile makes a function; "index" finds the ones that it calls.
func (k kernel) compile(name string, index func(string) int) wasmFunc {
	locals := map[string]string{}
	parse := func(list string) string {
		types := ""
		for _, l := range strings.Fields(list) {
			n, t, _ := strings.Cut(l, ":")
			locals[n] = strconv.Itoa(len(locals))
			types += t
		}
		return valTypes(types)
	}
	sig := signature{params: parse(k.params), results: valTypes(k.result)}
	vars := parse(k.locals)
	var out []string
	funcs := map[string]int{}
	for _, w := range strings.Fields(k.body) {
		switch {
		case locals[w] != "":
			w = "local.get " + locals[w]
		case w[0] == '=' && locals[w[1:]] != "":
			w = "local.set " + locals[w[1:]]
		case w[0] == ':' && locals[w[1:]] != "":
			w = "local.tee " + locals[w[1:]]
		case w[0] == '#':
			w = "i32.const " + w[1:]
		case w[0] == '$':
			funcs[strings.ReplaceAll(w[1:], ":", "_")] = index(w[1:])
			w = "call " + strings.ReplaceAll(w, ":", "_")
		case shorthand[w] != "":
			w = shorthand[w]
		}
		out = append(out, w)
	}
	var c code
	c.asm(strings.Join(out, " "), funcs)
	return wasmFunc{"$" + name, sig, []byte(vars), c.buf}
}

// kernel returns the index of a function, which gets compiled later.
func (g *generator) kernel(name string) int {
	i, ok := g.index[name]
	if !ok {
		i = g.nextFn
		g.nextFn++
		g.index[name] = i
		g.kernels = append(g.kernels, name)
	}
	return i
}

// callLoose is callKernel for operands of which the bits say whether nobody else has them.
func (g *generator) callLoose(loose int, format string, args ...any) {
	if g.cards != nil && !g.taping {
		g.loose = loose
	}
	g.callKernel(format, args...)
	g.loose = 0
}

func (g *generator) callKernel(format string, args ...any) {
	name := fmt.Sprintf(format, args...)
	if loose := g.loose; g.cards != nil && carded(name) {
		g.loose = 0
		if _, ok := ruleOf(withoutCard(name)); ok && g.taping && !g.quiet {
			name = "t:" + withoutCard(name)
		} else {
			name = fmt.Sprintf("c%d:%s", loose, name)
		}
		g.op("call", g.kernel(name))
		g.made()
		return
	}
	if g.taping && !g.quiet {
		if _, ok := ruleOf(name); ok {
			name = "t:" + name
		}
	}
	g.op("call", g.kernel(name))
}

func (g *generator) compileKernels() {
	last := -1
	for i := 0; i < len(g.kernels) || last >= 0; i++ { // they may need more of them
		if i == len(g.kernels) { // now all kinds of records are known
			g.mod.funcs[last] = g.kernelCode("ad_run").compile("ad_run", g.kernel)
			last = -1
			i--
			continue
		}
		name := g.kernels[i]
		var f wasmFunc
		if id, ok := strings.CutPrefix(name, "tape:"); ok {
			f = g.tapeFunction(atoi(id))
		} else if id, ok := strings.CutPrefix(name, "door:"); ok {
			f = g.door(atoi(id))
		} else if id, ok := strings.CutPrefix(name, "redo:"); ok {
			f = g.redoFunction(atoi(id))
		} else if name == "ad_run" {
			last = len(g.mod.funcs)
		} else {
			f = g.kernelCode(name).compile(name, g.kernel)
		}
		g.mod.funcs = append(g.mod.funcs, f)
	}
}

// dim reads size i of the array or grid x with that many directions.
func dim(x string, i, rank int) string {
	if rank == 1 {
		return x + " .len"
	}
	return fmt.Sprintf("%s i32.load %d", x, 12+4*i)
}

// dims pushes all of them.
func dims(x string, rank int) string {
	var out []string
	for i := range rank {
		out = append(out, dim(x, i, rank))
	}
	return strings.Join(out, " ")
}

// sizesAt pushes the address of the sizes.
func sizesAt(x string, rank int) string {
	if rank == 1 {
		return x
	}
	return x + " #12 +"
}

// product multiplies the sizes of x from one to another.
func product(x string, from, to, rank int) string {
	out := "#1"
	for i := from; i < to; i++ {
		out += " " + dim(x, i, rank) + " *"
	}
	return out
}

// make creates an array or grid of floats; the sizes are on the stack.
func makeOf(shift string, rank int) string {
	if rank == 1 {
		return "$vector:" + shift
	}
	return fmt.Sprintf("$grid:%s:%d", shift, rank)
}

// words returns the address of a literal, as an operand.
func (g *generator) words(s string) string {
	return fmt.Sprintf("#%d", g.intern(utf16.Encode([]rune(s))))
}

// each runs body for every group of 4 elements, and then for every single one.
// It moves the pointers along; n counts down. "body" gets the instruction that
// loads and has to leave the result, if there is a "to" to store it.
func each(n string, ptrs, to string, body func(load string) string) string {
	step := func(count int, load, store string) string {
		b := body(load)
		if to != "" {
			b = to + " " + b + " " + store
		}
		for _, p := range strings.Fields(ptrs) {
			b += fmt.Sprintf(" %s #%d + =%s", p, 4*count, p)
		}
		return fmt.Sprintf(" block loop %s #%d < br_if 1 %s %s #%d - =%s br 0 end end ", n, count, b, n, count, n)
	}
	return step(4, "v128.load", "v128.store") + step(1, "v128.load32_splat", "v128.store32_lane 0")
}

// count runs body with i from 0 to n.
func count(i, n, body string) string {
	return fmt.Sprintf(" #0 =%s block loop %s %s >= br_if 1 %s %s #1 + =%s br 0 end end ", i, i, n, body, i, i)
}

// resize makes one of the functions for arrays in runtime.go fit elements of
// another size.
func resize(name string, shift string) kernel {
	for _, r := range runtimeFuncs {
		if r.name == name {
			body := strings.ReplaceAll(r.body, "i32.const 3  i32.shl", "i32.const "+shift+"  i32.shl")
			for _, inner := range []string{"slot", "elem"} {
				body = strings.ReplaceAll(body, "call $"+inner+" ", "$"+inner+":"+shift+" ")
			}
			body = strings.ReplaceAll(body+" ", "call $elem ", "$elem:"+shift+" ")
			return kernel{r.params, r.results, r.locals, body}
		}
	}
	panic("unknown function " + name)
}

func isResized(name string) bool {
	switch name {
	case "new_array", "elem", "elem_w", "slot", "pop":
		return true
	}
	return false
}

var verbs = map[string]string{"add": "add", "sub": "subtract", "div": "divide", "mul": "multiply", "@": "multiply", "join": "join", "where": "choose from"}

func (g *generator) kernelCode(name string) kernel {
	if name[0] == 'c' && name[2] == ':' {
		return g.cardKernel(name[3:], int(name[1]-'0'))
	}
	if name == "current" {
		return g.currentKernel()
	}
	if name == "unneeded" {
		return g.unneededKernel()
	}
	if k, ok := floatKernels[name]; ok {
		return k
	}
	if k, ok := laneKernels(g, name); ok {
		return k
	}
	part := strings.Split(name, ":")
	arg := func(i int) string { return part[i] }
	rank := 0
	if len(part) > 1 {
		rank, _ = strconv.Atoi(part[len(part)-1])
	}
	load := map[string]string{"3": "f64.load", "2": "f32.load f64.promote_f32", "1": "i32.load16_u $half_num",
		"0": "i32.load8_u f64.convert_i32_u", "i": "i32.load f64.convert_i32_s", "t": "i32.load8_s f64.convert_i32_s"}
	store := map[string]string{"3": "f64.store", "2": "f32.demote_f64 f32.store", "1": "$num_half i32.store16",
		"0": "$to_int i32.store8", "i": "$to_int i32.store", "t": "$to_int i32.store8"}

	switch part[0] {
	// ---- Making and measuring ----

	case "dim": // a size given by the program
		return kernel{"x:f", "i", "", `
			x x f64.trunc f64.eq x f64.const 0 f64.ge & x f64.const 2147483647 f64.le &
			! if ` + g.words("a size must be a whole number, not ") + ` x $num_to_str $concat $doom unreachable end
			x i32.trunc_sat_f64_u`}
	case "room": // traps if there cannot be that much memory
		return kernel{"bytes:f", "", "", `bytes f64.const 4294900000 f64.gt if unreachable end`}
	case "vector": // vector:shift (length)
		return kernel{"n:i", "i", "", `n f64.convert_i32_u f64.const ` + strconv.Itoa(1<<atoi(arg(1))) + ` f64.mul $room n $new_array:` + arg(1)}
	case "grid": // grid:shift:rank (sizes)
		sizes, bytes, set, elems := "", "f64.const "+strconv.Itoa(1<<atoi(arg(1))), "", "#1"
		for i := range rank {
			d := fmt.Sprintf("d%d", i)
			sizes += d + ":i "
			bytes += " " + d + " f64.convert_i32_u f64.mul"
			elems += " " + d + " *"
			set += fmt.Sprintf(" p %s i32.store %d", d, 12+4*i)
		}
		return kernel{sizes, "i", "p:i n:i", bytes + ` $room
			` + elems + ` =n #` + strconv.Itoa(12+4*rank) + ` $alloc =p p n i32.store p n i32.store 4 ` + set + `
			p n #` + arg(1) + ` << $alloc i32.store 8 p`}
	case "like": // like:shift:rank (array): another one of the same size
		return kernel{"a:i", "i", "", dims("a", rank) + " " + makeOf(arg(1), rank)}
	case "copy": // copy:shift:rank
		return kernel{"a:i", "i", "c:i", "a $like:" + arg(1) + ":" + arg(2) + " =c c .data a .data a .len #" + arg(1) + " << memory.copy c"}
	case "size": // size:rank (array) -> words such as 3×4
		text := "a .len f64.convert_i32_u $num_to_str"
		if rank > 1 {
			text = "a .d0 f64.convert_i32_u $num_to_str"
			for i := 1; i < rank; i++ {
				text += fmt.Sprintf(" %s $concat %s f64.convert_i32_u $num_to_str $concat", g.words("×"), dim("a", i, rank))
			}
		}
		return kernel{"a:i", "i", "", text}
	case "misfit": // misfit:verb:rank:rank
		between := " and "
		if arg(1) == "@" {
			between = " by "
		}
		verb := verbs[arg(1)]
		if verb == "" {
			verb = "compare"
		}
		return kernel{"a:i b:i", "", "", g.words("cannot "+verb+" ") + " a $size:" + arg(2) + " $concat " + g.words(between) +
			" $concat b $size:" + arg(3) + " $concat $doom unreachable"}
	case "shape":
		body := fmt.Sprintf("#%d $new_array =s", rank)
		for i := range rank {
			body += fmt.Sprintf(" s .data %s f64.convert_i32_u f64.store %d", dim("a", i, rank), 8*i)
		}
		return kernel{"a:i", "i", "s:i", body + " s"}
	case "reshape": // reshape:shift:rank before:rank (array, sizes)
		params, sizes, product := "a:i d0:i", "d0", "d0 f64.convert_i32_u"
		for i := 1; i < rank; i++ {
			params += fmt.Sprintf(" d%d:i", i)
			sizes += fmt.Sprintf(" d%d", i)
			product += fmt.Sprintf(" d%d f64.convert_i32_u f64.mul", i)
		}
		text := "d0 f64.convert_i32_u $num_to_str"
		for i := 1; i < rank; i++ {
			text += fmt.Sprintf(" %s $concat d%d f64.convert_i32_u $num_to_str $concat", g.words("×"), i)
		}
		make := "$vector:" + arg(1)
		if rank > 1 {
			make = "$grid:" + arg(1) + ":" + arg(3)
		}
		return kernel{params, "i", "c:i", product + ` a .len f64.convert_i32_u f64.ne if
			` + g.words("cannot reshape ") + ` a .len f64.convert_i32_u $num_to_str $concat ` + g.words(" values to ") + ` $concat ` + text + ` $concat $doom unreachable end
			` + sizes + " " + make + ` =c c .data a .data a .len #` + arg(1) + ` << memory.copy c`}
	case "row": // row:shift:rank (matrix, index); in a cube, it is a matrix
		sizes := ""
		for i := 1; i < rank; i++ {
			sizes += dim("a", i, rank) + " "
		}
		return kernel{"a:i x:f", "i", "i:i c:i n:i", `x a .d0 $bounds =i ` + product("a", 1, rank, rank) + ` =n ` + sizes + makeOf(arg(1), rank-1) + ` =c
			c .data a .data i n * #` + arg(1) + ` << + n #` + arg(1) + ` << memory.copy c`}
	case "slice": // slice:shift:rank (array, from, to): of elements or rows
		width, make := product("a", 1, rank, rank), makeOf(arg(1), rank)
		for i := rank - 1; i > 0; i-- {
			make = dim("a", i, rank) + " " + make
		}
		clamp := func(x string) string {
			return x + " f64.const 0 f64.max " + dim("a", 0, rank) + " f64.convert_i32_u f64.min i32.trunc_sat_f64_u"
		}
		return kernel{"a:i from:f to:f", "i", "i:i n:i c:i w:i", clamp("from") + " =i " + clamp("to") + ` =n
			n i > if:i32 n i - else #0 end =n ` + width + ` =w n ` + make + ` =c
			c .data a .data i w * #` + arg(1) + ` << + n w * #` + arg(1) + ` << memory.copy c`}
	case "at", "at_w": // at:shift:rank (grid, indices) -> address; at_w is for writing
		params, body := "a:i", "#0"
		for i := range rank {
			d := dim("a", i, rank)
			params += fmt.Sprintf(" x%d:f", i)
			body += fmt.Sprintf(" %s * x%d %s $bounds +", d, i, d)
		}
		return kernel{params, "i", "", body + " #" + arg(1) + " << a .data +"}
	case "place": // place:shift:rank (grid, whole indices) -> address
		params, body := "a:i", "#0"
		for i := range rank {
			d := dim("a", i, rank)
			params += fmt.Sprintf(" x%d:i", i)
			body += fmt.Sprintf(" %s * x%d %s $inside +", d, i, d)
		}
		return kernel{params, "i", "", body + " #" + arg(1) + " << a .data +"}
	case "inside": // (index, size) -> the index
		return kernel{"x:i n:i", "i", "", "n x i32.gt_u if:i32 x else x f64.convert_i32_s n $bounds end"}
	case "half_num": // the bits of a half -> number
		return kernel{"h:i", "f", "", "h i32x4.splat $v_from_half f32x4.extract_lane 0 f64.promote_f32"}
	case "num_half":
		return kernel{"x:f", "i", "", "x f32.demote_f64 f32x4.splat $v_to_half i32x4.extract_lane 0"}
	case "fill": // fill:code (array, value)
		switch arg(1) {
		case "3":
			return kernel{"a:i x:f", "", "i:i n:i", "a .len =n" + count("i", "n", "a .data i #3 << + x f64.store")}
		case "v3", "v4":
			store := map[string]string{"v3": "v128.store64_lane 0", "v4": "v128.store"}[arg(1)]
			return kernel{"a:i x:v", "", "i:i n:i", "a .len =n" + count("i", "n", "a .data i #"+arg(1)[1:]+" << + x "+store)}
		}
		if arg(1) == "1" {
			return kernel{"a:i x:f", "", "h:i i:i n:i", "x $num_half =h a .len =n" + count("i", "n", "a .data i #1 << + h i32.store16")}
		}
		if arg(1) == "i" {
			return kernel{"a:i x:f", "", "h:i i:i n:i", "x $to_int =h a .len =n" + count("i", "n", "a .data i #2 << + h i32.store")}
		}
		if arg(1) != "2" {
			return kernel{"a:i x:f", "", "", "a .data x $to_int a .len memory.fill"}
		}
		return kernel{"a:i x:f", "", "p:i n:i s:v", "x f32.demote_f64 f32x4.splat =s a .data =p a .len =n" +
			each("n", "p", "p", func(string) string { return "s" })}
	case "convert": // convert:code:code:rank
		size := map[string]string{"t": "0", "i": "2"}
		for _, s := range []string{"0", "1", "2", "3"} {
			size[s] = s
		}
		from, to := atoi(size[arg(1)]), atoi(size[arg(2)])
		make := "a $like:" + size[arg(2)] + ":" + arg(3)
		four := map[string]string{ // the most common ones, 4 at a time
			"12": "q p v128.load16x4_u $v_from_half v128.store",
			"02": "q p v128.load32_zero i16x8.extend_low_i8x16_u i32x4.extend_low_i16x8_u f32x4.convert_i32x4_s v128.store",
			"t2": "q p v128.load32_zero i16x8.extend_low_i8x16_s i32x4.extend_low_i16x8_s f32x4.convert_i32x4_s v128.store",
			"21": "q p v128.load $v_to_half :h h i16x8.narrow_i32x4_u v128.store64_lane 0",
		}[arg(1)+arg(2)]
		if four != "" {
			four = fmt.Sprintf("block loop n #4 < br_if 1 %s p #%d + =p q #%d + =q n #4 - =n br 0 end end", four, 4<<from, 4<<to)
		}
		return kernel{"a:i", "i", "c:i p:i q:i n:i h:v", make + ` =c a .data =p c .data =q a .len =n
			` + four + ` block loop n ! br_if 1 q p ` + load[arg(1)] + " " + store[arg(2)] + `
			p #` + strconv.Itoa(1<<from) + ` + =p q #` + strconv.Itoa(1<<to) + ` + =q n #1 - =n br 0 end end c`}
	case "gather": // gather:code (array of rows) -> matrix
		width := map[string]string{"3": "3", "2": "2", "i": "2", "1": "1"}[arg(1)]
		if width == "" {
			width = "0"
		}
		return kernel{"a:i", "i", "rows:i n:i i:i j:i c:i row:i q:i", `
			a .len =rows rows if a .data i32.load .len =n end rows n $grid:2:2 =c c .data =q` +
			count("i", "rows", `a .data i #3 << + i32.load =row
				row .len n != if `+g.words("row ")+` i f64.convert_i32_u $num_to_str $concat `+g.words(" has ")+` $concat row .len f64.convert_i32_u $num_to_str $concat
				`+g.words(" values, not ")+` $concat n f64.convert_i32_u $num_to_str $concat $doom unreachable end`+
				count("j", "n", `q row .data j #`+width+` << + `+load[arg(1)]+` f32.demote_f64 f32.store q #4 + =q`)) + " c"}
	case "words_join": // (words[], between)
		return kernel{"a:i s:i", "i", "i:i n:i t:i r:i p:i w:i", `a .len =n n if n #1 - s .len * =t end ` +
			count("i", "n", "t a .data i #3 << + i32.load .len + =t") + ` t #1 << #4 + $alloc =r r t i32.store r #4 + =p ` +
			count("i", "n", `i if p s #4 + s .len #1 << memory.copy p s .len #1 << + =p end
				a .data i #3 << + i32.load =w p w #4 + w .len #1 << memory.copy p w .len #1 << + =p`) + " r"}
	case "words_units": // of UTF-16, as numbers -> words
		return kernel{"a:i", "i", "i:i n:i r:i", "a .len =n n #1 << #4 + $alloc =r r n i32.store " +
			count("i", "n", "r i #1 << + a .data i #3 << + f64.load i32.trunc_sat_f64_s i32.store16 4") + " r"}
	case "to_hex":
		digit := func(offset int, value string) string {
			return fmt.Sprintf(" q %s :d #48 + d #9 > #39 * + i32.store16 %d", value, offset)
		}
		return kernel{"a:i", "i", "s:i n:i p:i q:i b:i d:i", `a .len =n n #2 << #4 + $alloc =s s n #1 << i32.store a .data =p s =q
			block loop n ! br_if 1 p i32.load8_u =b` + digit(4, "b #4 >>") + digit(6, "b #15 &") + ` p #1 + =p q #4 + =q n #1 - =n br 0 end end s`}

	// ---- Element by element ----

	case "un": // un:function:rank (array, 1 if it can hold the result)
		op, ok := functions[arg(1)]
		if !ok {
			panic("unknown function " + name)
		}
		return kernel{"a:i f:i", "i", "c:i n:i p:i r:i one:v t:v", "f32.const 1 f32x4.splat =one " + `f if:i32 a else a $like:2:` + arg(2) + ` end =c a .data =p c .data =r a .len =n` +
			each("n", "p r", "r", func(load string) string { return "p " + load + " " + op }) + "c"}
	case "softmax": // softmax:rank (array, reuse): each row adds up to 1
		width, rows := dim("a", rank-1, rank), product("a", 0, rank-1, rank)
		return kernel{"a:i f:i", "i", "c:i n:i p:i r:i i:i rows:i w:i s:v start:i", `f if:i32 a else a $like:2:` + arg(1) + ` end =c
			a .data =p c .data =r ` + width + ` =w ` + rows + ` =rows` +
			count("i", "rows", `p w $r_max f32.demote_f64 f32x4.splat =s w =n r =start`+
				each("n", "p r", "r", func(load string) string { return "p " + load + " s f- $v_exp" })+
				`start w $r_sum f32.demote_f64 f32x4.splat =s w =n start =r`+
				each("n", "r", "r", func(load string) string { return "r " + load + " s f/" })) + "c"}

	// ---- From many to one ----

	case "r_sum": // (data, count)
		return kernel{"p:i n:i", "f", "s:v x:v", each("n", "p", "", func(load string) string {
			if load == "v128.load" { // in 64 bits
				return "p v128.load =x s x f64x2.promote_low_f32x4 f64x2.add x x i64x2.high_twice f64x2.promote_low_f32x4 f64x2.add =s"
			}
			return "s p v128.load32_zero f64x2.promote_low_f32x4 f64x2.add =s"
		}) + "s f64x2.extract_lane 0 s f64x2.extract_lane 1 f64.add"}
	case "r_max", "r_min":
		op, start := "f32x4.max", "-Inf"
		if part[0] == "r_min" {
			op, start = "f32x4.min", "Inf"
		}
		end := "f64." + part[0][2:]
		lane := func(i int) string { return fmt.Sprintf("s f32x4.extract_lane %d f64.promote_f32 ", i) }
		return kernel{"p:i n:i", "f", "s:v", "f64.const " + start + " f32.demote_f64 f32x4.splat =s" +
			each("n", "p", "", func(load string) string { return "s p " + load + " " + op + " =s" }) +
			lane(0) + lane(1) + end + " " + lane(2) + end + " " + lane(3) + end}
	case "sum", "max", "min":
		return kernel{"a:i", "f", "", "a .data a .len $r_" + part[0]}
	case "mean":
		return kernel{"a:i", "f", "", "a .data a .len $r_sum a .len f64.convert_i32_u f64.div"}
	case "r_argmax":
		return kernel{"p:i n:i", "f", "i:i best:i x:f y:f", "f64.const -Inf =x" +
			count("i", "n", "p i #2 << + f32.load f64.promote_f32 =y y x f64.gt if y =x i =best end") + "best f64.convert_i32_u"}
	case "argmax": // argmax:rank
		if rank == 1 {
			return kernel{"a:i", "f", "", "a .data a .len $r_argmax"}
		}
		return kernel{"a:i", "i", "c:i i:i rows:i", "a .d0 =rows rows $new_array =c" +
			count("i", "rows", "c .data i #3 << + a .data i a .d1 * #2 << + a .d1 $r_argmax f64.store") + "c"}
	case "r_dot": // (data, data, count)
		four := func(f func(i int) string) string { return f(0) + f(1) + f(2) + f(3) }
		return kernel{"p:i q:i n:i", "f", "s0:v s1:v s2:v s3:v", `block loop n #16 < br_if 1 ` +
			four(func(i int) string {
				return fmt.Sprintf("s%d p v128.load %d q v128.load %d f* f+ =s%d ", i, 16*i, 16*i, i)
			}) + `p #64 + =p q #64 + =q n #16 - =n br 0 end end s0 s1 f+ s2 s3 f+ f+ =s0 #0 f64.convert_i32_u f32.demote_f64 f32x4.splat =s1 ` +
			each("n", "p q", "", func(load string) string {
				if load == "v128.load" {
					return "s0 p v128.load q v128.load f* f+ =s0"
				}
				return "s1 p v128.load32_splat q v128.load32_splat f* f+ =s1"
			}) + four(func(i int) string { return fmt.Sprintf("s0 f32x4.extract_lane %d f64.promote_f32 ", i) }) +
			"f64.add f64.add f64.add s1 f32x4.extract_lane 0 f64.promote_f32 f64.add"}

	// ---- Matrices ----

	// A big multiplication goes to several cores if there are any. Otherwise it
	// takes a break now and then, where package host can end it.

	case "dot":
		return kernel{"a:i b:i", "f", "", "a .len b .len != if a b $misfit:@:1:1 unreachable end a .data b .data a .len $r_dot"}
	case "matvec":
		return kernel{"a:i b:i", "i", "c:i i:i rows:i", "a .d1 b .len != if a b $misfit:@:2:1 unreachable end a .d0 =rows rows $vector:2 =c" +
			count("i", "rows", "c .data i #2 << + a .data i a .d1 * #2 << + b .data a .d1 $r_dot f32.demote_f64 f32.store") + "c"}
	case "vecmat":
		return kernel{"a:i b:i", "i", "c:i i:i rows:i n:i p:i q:i s:v", "a .len b .d0 != if a b $misfit:@:1:2 unreachable end b .d1 $vector:2 =c b .d0 =rows b .data =p" +
			count("i", "rows", "a .data i #2 << + v128.load32_splat =s c .data =q b .d1 =n"+
				each("n", "p q", "q", func(load string) string { return "q " + load + " s p " + load + " f* f+" })) + "c"}
	case "mm_into": // (a, b, c, rows, k, cols): adds a @ b to c; these are the data
		tmp := "#" + strconv.Itoa(g.reserve(128))
		return kernel{"a:i b:i c:i rows:i k:i cols:i", "", "start:i p:i i:i n:i", `
			rows ! k ! | cols ! | if return end
			k f64.convert_i32_u cols #7 + #3 >> f64.convert_i32_u f64.mul f64.const 32 f64.mul $room
			top =start k cols #7 + #3 >> * #5 << $alloc =p
			b p k cols $mm_pack
			rows #16 >= rows f64.convert_i32_u k f64.convert_i32_u f64.mul cols f64.convert_i32_u f64.mul f64.const ` + strconv.Itoa(coresFrom) + ` f64.ge &
			if:i32 a p c rows k cols $cores else #0 end
			! if
				f64.const 134217728 k f64.convert_i32_u cols f64.convert_i32_u f64.mul f64.div i32.trunc_sat_f64_u #-4 & =n
				n ! if #4 =n end
				loop
					rows i - n < if rows i - =n end
					a i k * #2 << + p c i cols * #2 << + n k cols ` + tmp + ` $mm
					i n + =i
					i rows < if $now drop br 1 end
				end
			end
			start #0 top start - memory.fill start =top`}
	}
	if k, ok := g.gradientKernels(part, rank); ok {
		k.body = g.withCard(k.body)
		return k
	}
	if k, ok := tensorKernels(g, part, rank); ok {
		return k
	}
	if k, ok := sharedKernels[part[0]]; ok {
		return k
	}
	if k, ok := regionKernels(g, part); ok {
		return k
	}
	if isResized(part[0]) {
		return g.resized(part[0], part[1])
	}
	panic("unknown kernel " + name)
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// resized makes one of the functions for arrays in runtime.go fit elements of
// another size. With regions, an array that grows says so.
func (g *generator) resized(name, shift string) kernel {
	k := resize(name, shift)
	number := func(from int, types string) string {
		out := ""
		for i, t := range types {
			out += fmt.Sprintf("_%d:%c ", from+i, t)
		}
		return out
	}
	k.params, k.locals = number(0, k.params), number(len(k.params), k.locals)
	words := strings.Fields(k.body)
	for i, w := range words {
		if w == "call" { // the name that follows starts with $ and becomes a call itself
			words[i] = ""
		}
	}
	k.body = strings.Join(words, " ")
	if name == "slot" && g.regions {
		k.body = strings.Replace(k.body, " end local.get 0 local.get 1 i32.const 1", " local.get 0 #-1 $escape end local.get 0 local.get 1 i32.const 1", 1)
		if !strings.Contains(k.body, "$escape") {
			panic("slot has changed")
		}
	}
	return k
}

// coresFrom is how many multiplications of two numbers it takes until several
// cores are worth the trouble.
const coresFrom = 3 << 20

// sharedKernels are also in the module that runs on other cores.
var sharedKernels = map[string]kernel{
	// mm_pack(b, p, k, cols) reorders b into panels of 8 columns, which are read
	// from start to end. The memory at p has to be zero.
	"mm_pack": {"b:i p:i k:i cols:i", "", "j:i r:i w:i x:i s:i", `
		loop
			cols j - =w w #8 > if #8 =w end
			b j #2 << + =s ` +
		count("r", "k", `
				w #8 == if p s v128.load v128.store p s v128.load 16 v128.store 16
				else `+count("x", "w", "p x #2 << + s x #2 << + f32.load f32.store")+` end
				p #32 + =p s cols #2 << + =s`) + `
			j #8 + =j j cols < br_if 0
		end`},

	// mm(a, p, c, rows, k, cols, tmp) adds a @ b to c, where p is b after mm_pack.
	// It goes over 256 rows of b at a time, so that they stay in the cache.
	"mm": {"a:i p:i c:i rows:i k:i cols:i tmp:i", "", "k0:i kn:i j:i w:i i:i pb:i q:i r:i x:i aa:i n:i", `
		loop
			k k0 - =kn kn #256 > if #256 =kn end
			#0 =j
			loop
				cols j - =w w #8 > if #8 =w end
				p j k * #2 << + k0 #5 << + =pb
				#0 =i
				loop
					a i k * k0 + #2 << + =aa
					c i cols * j + #2 << + =q
					rows i - #4 >= if:i32 #4 else #1 end =n
					w #8 == if
						n #4 == if aa k #2 << pb kn q cols #2 << $mm_4 else aa k #2 << pb kn q cols #2 << $mm_1 end
					else
						tmp #0 #128 memory.fill
						n #4 == if aa k #2 << pb kn tmp #32 $mm_4 else aa k #2 << pb kn tmp #32 $mm_1 end ` +
		count("r", "n", count("x", "w", `
							q x #2 << + q x #2 << + f32.load tmp r #3 << x + #2 << + f32.load f32.add f32.store`)+" q cols #2 << + =q") + `
					end
					i n + =i i rows < br_if 0
				end
				j #8 + =j j cols < br_if 0
			end
			k0 #256 + =k0 k0 k < br_if 0
		end`},
	"mm_4": tile(4), "mm_1": tile(1),

	// Halves are in the low 16 bits of each lane. They round to the nearest one, and
	// halfway to the even one.
	"v_from_half": {"h:v", "v", "x:v", `
		h #32767 i32x4.splat v128.and #13 i32x4.shl f32.const 5.192296858534828e33 f32x4.splat f* =x
		x f32.const 65536 f32x4.splat f32x4.ge #2139095040 i32x4.splat v128.and x v128.or
		h #32768 i32x4.splat v128.and #16 i32x4.shl v128.or`},
	"v_to_half": {"x:v", "v", "a:v bias:v b:v", `
		x f32x4.abs =a
		x #1 i32x4.shl #-16777216 i32x4.splat v128.and =bias
		bias #1895825408 i32x4.splat bias #1895825408 i32x4.splat i32x4.gt_u v128.bitselect =bias
		bias #1 i32x4.shr_u #125829120 i32x4.splat i32x4.add
		a f32.const 5.192296858534828e33 f32x4.splat f* f32.const 7.703719777548943e-34 f32x4.splat f* f+ =b
		b #13 i32x4.shr_u #31744 i32x4.splat v128.and b #4095 i32x4.splat v128.and i32x4.add =b
		#32256 i32x4.splat b x x f32x4.ne v128.bitselect
		x #16 i32x4.shr_u #32768 i32x4.splat v128.and v128.or`},

	"v_exp": {"x:v", "v", "e:v r:v i:v h:v", vec(`
		x -104f f32x4.max 89f f32x4.min =x
		x 1.44269504088896341f f* 0.5f f+ f32x4.floor =e
		x e 0.693359375f f* f- e -2.12194440e-4f f* f- =r
		1.9875691500e-4f r f* 1.3981999507e-3f f+ r f* 8.3334519073e-3f f+ r f* 4.1665795894e-2f f+
		r f* 1.6666665459e-1f f+ r f* 5.0000001201e-1f f+ r f* r f* r f+ 1f f+
		e i32x4.trunc_sat_f32x4_s =i i #1 i32x4.shr_s =h
		h #127 i32x4.splat i32x4.add #23 i32x4.shl f*
		i h i32x4.sub #127 i32x4.splat i32x4.add #23 i32x4.shl f*`)},
	"v_log": {"x:v", "v", "m:v e:v z:v low:v y:v small:v", vec(`
		x 1.17549435e-38f f32x4.lt =small
		x 8388608f f* x small v128.bitselect =m
		m #23 i32x4.shr_u #126 i32x4.splat i32x4.sub f32x4.convert_i32x4_s
		small 23f v128.and f- =e
		m #8388607 i32x4.splat v128.and 0.5f v128.or =m
		m 0.707106781186547524f f32x4.lt =low
		e low 1f v128.and f- =e
		m low m v128.and f+ 1f f- =m
		m m f* =z
		7.0376836292e-2f m f* -1.1514610310e-1f f+ m f* 1.1676998740e-1f f+ m f* -1.2420140846e-1f f+ m f* 1.4249322787e-1f f+
		m f* -1.6668057665e-1f f+ m f* 2.0000714765e-1f f+ m f* -2.4999993993e-1f f+ m f* 3.3333331174e-1f f+ m f* z f*
		e -2.12194440e-4f f* f+ z 0.5f f* f- m f+ e 0.693359375f f* f+ =y
		-Inff y x 0f f32x4.eq v128.bitselect =y
		x y x Inff f32x4.eq x x f32x4.ne v128.or v128.bitselect =y
		NaNf y x 0f f32x4.lt v128.bitselect`)},
	"v_tanh": {"x:v", "v", "a:v z:v near:v", vec(`
		x f32x4.abs =a x x f* =z
		-5.70498872745e-3f z f* 2.06390887954e-2f f+ z f* -5.37397155531e-2f f+ z f* 1.33314422036e-1f f+ z f* -3.33332819422e-1f f+ z f* x f* x f+ =near
		near
		1f 2f a a f+ $v_exp 1f f+ f/ f- x -0f v128.and v128.or
		a 0.625f f32x4.lt v128.bitselect`)},
}

// vec replaces numbers such as 0.5f with a vector of 4 of them.
func vec(body string) string {
	var out []string
	for _, w := range strings.Fields(body) {
		if n, ok := strings.CutSuffix(w, "f"); ok {
			if _, err := strconv.ParseFloat(n, 32); err == nil {
				w = "f32.const " + n + " f32x4.splat"
			}
		}
		out = append(out, w)
	}
	return strings.Join(out, " ")
}

// tile multiplies n columns of some rows of a with a panel, and adds that to 8
// columns of the result: (a, bytes per row, panel, n, result, bytes per row).
func tile(rows int) kernel {
	k := kernel{params: "a0:i as:i p:i n:i q:i qs:i", locals: "b0:v b1:v s:v"}
	inner, end := "", ""
	for r := range rows {
		k.locals += fmt.Sprintf(" x%d:v y%d:v", r, r)
		if r > 0 {
			k.locals += fmt.Sprintf(" a%d:i", r)
			k.body += fmt.Sprintf(" a%d as + =a%d", r-1, r)
		}
		inner += fmt.Sprintf(" a%d v128.load32_splat =s x%d s b0 f* f+ =x%d y%d s b1 f* f+ =y%d a%d #4 + =a%d", r, r, r, r, r, r, r)
		end += fmt.Sprintf(" q q v128.load x%d f+ v128.store q q v128.load 16 y%d f+ v128.store 16 q qs + =q", r, r)
	}
	k.body += " loop p v128.load =b0 p v128.load 16 =b1" + inner + " p #32 + =p n #1 - :n br_if 0 end" + end
	return k
}

// coresModule is a small module for multiplying a part of the rows. Package host
// gives each core its own; in JavaScript they share their memory.
func coresModule(shared bool) []byte {
	m := module{heap: 8, bare: true, sharedMemory: shared}
	index := map[string]int{"mm": 0, "mm_4": 1, "mm_1": 2}
	for _, name := range []string{"mm", "mm_4", "mm_1"} {
		m.funcs = append(m.funcs, sharedKernels[name].compile(name, func(s string) int { return index[s] }))
	}
	m.exports = []wasmExport{{"mm", 0}}
	m.globals = []byte{valI32}
	return m.encode()
}
