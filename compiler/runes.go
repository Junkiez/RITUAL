package compiler

import (
	"math"
	"strconv"
	"strings"
)

// Runes are rituals in WebAssembly:
//
//	runes ones(x: int): int { local.get x  i32.popcnt }
//
// They only calculate: there are no instructions for memory, jumps, calls or divisions of
// whole numbers, which can end the program. So nothing that they do can damage it, and
// they always end. The parser checks the types and gives code for "asm"; for the rest of
// the compiler they are rituals with an empty body.
//
// Numbers are f64 outside. Inside, the parameters are what their types say: locals after
// the real ones, which get their values first.

// runeOps has the instructions by what they take and give: i = i32, l = i64, s = f32,
// f = f64 and v = v128.
const runeOps = `i>i i32.eqz i32.clz i32.ctz i32.popcnt i32.extend8_s i32.extend16_s
ii>i i32.eq i32.ne i32.lt_s i32.lt_u i32.gt_s i32.gt_u i32.le_s i32.le_u i32.ge_s i32.ge_u
ii>i i32.add i32.sub i32.mul i32.and i32.or i32.xor i32.shl i32.shr_s i32.shr_u i32.rotl i32.rotr
l>i i64.eqz i32.wrap_i64
l>l i64.clz i64.ctz i64.popcnt
ll>i i64.eq i64.ne i64.lt_s i64.lt_u i64.gt_s i64.gt_u i64.le_s i64.le_u i64.ge_s i64.ge_u
ll>l i64.add i64.sub i64.mul i64.and i64.or i64.xor i64.shl i64.shr_s i64.shr_u i64.rotl i64.rotr
i>l i64.extend_i32_s i64.extend_i32_u
s>s f32.abs f32.neg f32.ceil f32.floor f32.trunc f32.nearest f32.sqrt
ss>s f32.add f32.sub f32.mul f32.div f32.min f32.max f32.copysign
ss>i f32.eq f32.ne f32.lt f32.gt f32.le f32.ge
f>f f64.abs f64.neg f64.ceil f64.floor f64.trunc f64.nearest f64.sqrt
ff>f f64.add f64.sub f64.mul f64.div f64.min f64.max f64.copysign
ff>i f64.eq f64.ne f64.lt f64.gt f64.le f64.ge
s>i i32.trunc_sat_f32_s i32.trunc_sat_f32_u i32.reinterpret_f32
f>i i32.trunc_sat_f64_s i32.trunc_sat_f64_u
s>l i64.trunc_sat_f32_s i64.trunc_sat_f32_u
f>l i64.trunc_sat_f64_s i64.trunc_sat_f64_u i64.reinterpret_f64
i>s f32.convert_i32_s f32.convert_i32_u f32.reinterpret_i32
l>s f32.convert_i64_s f32.convert_i64_u
f>s f32.demote_f64
i>f f64.convert_i32_s f64.convert_i32_u
l>f f64.convert_i64_s f64.convert_i64_u f64.reinterpret_i64
s>f f64.promote_f32
i>v i32x4.splat
s>v f32x4.splat
v>v v128.not i32x4.abs i32x4.neg f32x4.abs f32x4.neg f32x4.sqrt f32x4.ceil f32x4.floor f32x4.trunc f32x4.nearest
v>v i32x4.trunc_sat_f32x4_s i32x4.trunc_sat_f32x4_u f32x4.convert_i32x4_s f32x4.convert_i32x4_u
vv>v v128.and v128.andnot v128.or v128.xor
vv>v i32x4.eq i32x4.ne i32x4.lt_s i32x4.gt_s i32x4.le_s i32x4.ge_s i32x4.add i32x4.sub i32x4.mul i32x4.min_s i32x4.min_u i32x4.max_s i32x4.max_u
vv>v f32x4.eq f32x4.ne f32x4.lt f32x4.gt f32x4.le f32x4.ge f32x4.add f32x4.sub f32x4.mul f32x4.div f32x4.min f32x4.max f32x4.pmin f32x4.pmax
vvv>v v128.bitselect
vi>v i32x4.shl i32x4.shr_s i32x4.shr_u
v>i v128.any_true i32x4.all_true i32x4.bitmask
v>s f32x4.extract_lane
v>i i32x4.extract_lane
vs>v f32x4.replace_lane
vi>v i32x4.replace_lane`

var runeSigs = func() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(runeOps, "\n") {
		words := strings.Fields(line)
		for _, op := range words[1:] {
			out[op] = words[0]
		}
	}
	return out
}()

var (
	runeLetters = map[string]string{"i32": "i", "i64": "l", "f32": "s", "f64": "f", "v128": "v"}
	runeWords   = map[byte]string{'i': "i32", 'l': "i64", 's': "f32", 'f': "f64", 'v': "v128"}
)

// runeType is the type inside of runes for one outside, or "".
func runeType(t Type) string {
	switch t {
	case Number:
		return "f"
	case Float:
		return "s"
	case Int, Boolean:
		return "i"
	case "float4":
		return "v"
	}
	return ""
}

func runeStack(s string) string {
	if s == "" {
		return "nothing"
	}
	var out []string
	for i := range s {
		out = append(out, runeWords[s[i]])
	}
	return strings.Join(out, ", ")
}

// runes parses a ritual that is written in instructions.
func (p *parser) runes(exported bool) {
	start := p.advance()
	if p.toks[p.i+1].text == "{" {
		fail(start.pos, "an enum is spelled 'glyph' in ritual; runes are instructions of WebAssembly")
	}
	name := p.ident()
	p.declare(name)
	f := &Func{Name: name.text, Pos: name.pos, Exported: exported && name.pos.File == 0, Result: Void, kind: "runes"}
	f.Params = p.params()
	locals, types := map[string]int{}, ""
	var code []string
	const only = "runes work with number, int, float, float4 and thuth, not with %s"
	for i, prm := range f.Params {
		t := runeType(prm.Type)
		if t == "" {
			fail(prm.Pos, only, prm.Type)
		}
		if _, ok := locals[prm.Name]; ok {
			fail(prm.Pos, "'%s' is already declared", prm.Name)
		}
		locals[prm.Name] = len(f.Params) + i
		types += t
		code = append(code, "local.get "+strconv.Itoa(i))
		if prm.Type == Float {
			code = append(code, "f32.demote_f64")
		} else if prm.Type == Int {
			code = append(code, "i32.trunc_sat_f64_s")
		}
		code = append(code, "local.set "+strconv.Itoa(locals[prm.Name]))
	}
	if !p.accept(":") {
		fail(p.cur().pos, "runes have to say what they give, such as: runes ones(x: int): int { local.get x i32.popcnt }")
	}
	at := p.cur().pos
	f.Result, f.explicitResult = p.typeName(), true
	result := runeType(f.Result)
	if result == "" {
		fail(at, only, f.Result)
	}
	p.expect("{")
	stack := ""
	for !p.at("}") {
		t := p.cur()
		if t.kind == tEOF {
			fail(t.pos, "expected '}', found end of file")
		}
		op := p.property().text
		if op == "local" && !p.at(".") {
			n := p.ident()
			if _, ok := locals[n.text]; ok {
				fail(n.pos, "'%s' is already declared", n.text)
			}
			kind := p.ident()
			letter := runeLetters[kind.text]
			if letter == "" {
				fail(kind.pos, "a local is i32, i64, f32, f64 or v128, such as: local sum f64")
			}
			locals[n.text] = len(f.Params) + len(types)
			types += letter
			continue
		}
		if p.accept(".") {
			op += "." + p.property().text
		}
		take := func(want string) {
			if !strings.HasSuffix(stack, want) {
				fail(t.pos, "'%s' takes %s, but there is %s", op, runeStack(want), runeStack(stack[max(0, len(stack)-len(want)):]))
			}
			stack = stack[:len(stack)-len(want)]
		}
		switch op {
		case "local.get", "local.set", "local.tee":
			n := p.ident()
			i, ok := locals[n.text]
			if !ok {
				fail(n.pos, "'%s' is not declared", n.text)
			}
			kind := types[i-len(f.Params) : i-len(f.Params)+1]
			if op != "local.get" {
				take(kind)
			}
			if op != "local.set" {
				stack += kind
			}
			code = append(code, op+" "+strconv.Itoa(i))
			continue
		case "i32.const", "i64.const", "f32.const", "f64.const":
			code = append(code, op+" "+p.runeNumber(op[:3]))
			stack += runeLetters[op[:3]]
			continue
		case "drop", "select":
			if op == "select" {
				take("i")
			}
			if stack == "" {
				fail(t.pos, "'%s' needs a value, but there is nothing", op)
			}
			if op == "select" {
				kind := stack[len(stack)-1:]
				take(kind + kind)
				stack += kind
			} else {
				stack = stack[:len(stack)-1]
			}
			code = append(code, op)
			continue
		}
		sig := runeSigs[op]
		if sig == "" {
			fail(t.pos, "runes have no instruction '%s'; they only calculate, without memory, jumps and calls", op)
		}
		from, to, _ := strings.Cut(sig, ">")
		take(from)
		stack += to
		if strings.HasSuffix(op, "_lane") {
			n := p.advance()
			if n.kind != tNumber || n.num != math.Trunc(n.num) || n.num > 3 {
				fail(n.pos, "'%s' needs a lane from 0 to 3", op)
			}
			op += " " + strconv.Itoa(int(n.num))
		}
		code = append(code, op)
	}
	end := p.advance()
	if stack != result {
		fail(end.pos, "runes '%s' have to leave %s, but leave %s", f.Name, runeStack(result), runeStack(stack))
	}
	switch f.Result {
	case Float:
		code = append(code, "f64.promote_f32")
	case Int:
		code = append(code, "f64.convert_i32_s")
	case Boolean:
		code = append(code, "i32.eqz i32.eqz")
	}
	f.runes, f.runeLocals = strings.Join(code, " "), types
	p.prog.Funcs = append(p.prog.Funcs, f)
}

// runeNumber parses the number of a constant.
func (p *parser) runeNumber(kind string) string {
	sign := 1.0
	if p.accept("-") {
		sign = -1
	}
	t := p.advance()
	if t.kind != tNumber {
		fail(t.pos, "%s.const needs a number", kind)
	}
	v := sign * t.num
	if kind[0] == 'f' { // also -0
		if math.IsInf(v, 0) {
			fail(t.pos, "this number is too large")
		}
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	least, most := -2147483648.0, 4294967295.0
	if kind == "i64" {
		least, most = -9007199254740991, 9007199254740991
	}
	if v != math.Trunc(v) || v < least || v > most {
		fail(t.pos, "%s.const needs a whole number from %.0f to %.0f", kind, least, most)
	}
	if kind == "i32" && v > 2147483647 {
		v -= 4294967296
	}
	return strconv.FormatInt(int64(v), 10)
}
