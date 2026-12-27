package compiler

import (
	"encoding/binary"
	"math"
	"strconv"
	"strings"
)

// ---- Binary encoding ----

func uleb(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func sleb(b []byte, v int64) []byte {
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

func wasmName(b []byte, s string) []byte { return append(uleb(b, uint64(len(s))), s...) }

const (
	valI32  = 0x7f
	valI64  = 0x7e
	valF32  = 0x7d
	valF64  = 0x7c
	valV128 = 0x7b
)

func valType(t Type) byte {
	if t == single {
		return valF32
	}
	if t.num() == Number {
		return valF64
	}
	if t.isVec() {
		return valV128
	}
	return valI32 // booleans, and pointers to strings and arrays
}

// ---- Instructions ----

type immKind int

const (
	immNone    immKind = iota
	immIndex           // unsigned: locals, globals, functions, labels
	immInt             // signed constant
	immFloat           // f64 constant
	immBlock           // block type, empty unless given
	immMem             // memory access; the immediate is the offset
	immRaw             // fixed trailing bytes
	immLane            // one byte
	immMemLane         // memory access, a lane and the offset
)

type opcode struct {
	code []byte
	kind immKind
	raw  []byte // immMem: alignment; immRaw: trailing bytes
}

var opcodes = map[string]opcode{
	"block": {[]byte{0x02}, immBlock, nil}, "loop": {[]byte{0x03}, immBlock, nil}, "if": {[]byte{0x04}, immBlock, nil},
	"br": {[]byte{0x0c}, immIndex, nil}, "br_if": {[]byte{0x0d}, immIndex, nil}, "call": {[]byte{0x10}, immIndex, nil},
	"local.get": {[]byte{0x20}, immIndex, nil}, "local.set": {[]byte{0x21}, immIndex, nil}, "local.tee": {[]byte{0x22}, immIndex, nil},
	"global.get": {[]byte{0x23}, immIndex, nil}, "global.set": {[]byte{0x24}, immIndex, nil},
	"i32.load": {[]byte{0x28}, immMem, []byte{2}}, "f64.load": {[]byte{0x2b}, immMem, []byte{3}},
	"i32.load16_u": {[]byte{0x2f}, immMem, []byte{1}}, "i32.store": {[]byte{0x36}, immMem, []byte{2}},
	"f32.load": {[]byte{0x2a}, immMem, []byte{2}}, "f32.store": {[]byte{0x38}, immMem, []byte{2}},
	"f64.store": {[]byte{0x39}, immMem, []byte{3}}, "i32.store16": {[]byte{0x3b}, immMem, []byte{1}},
	"memory.size": {[]byte{0x3f}, immRaw, []byte{0}}, "memory.grow": {[]byte{0x40}, immRaw, []byte{0}},
	"memory.copy": {[]byte{0xfc, 10}, immRaw, []byte{0, 0}},
	"i32.const":   {[]byte{0x41}, immInt, nil}, "i64.const": {[]byte{0x42}, immInt, nil}, "f64.const": {[]byte{0x44}, immFloat, nil},
	"memory.fill": {[]byte{0xfc, 11}, immRaw, []byte{0}},
	"i32.load8_u": {[]byte{0x2d}, immMem, []byte{0}}, "i32.store8": {[]byte{0x3a}, immMem, []byte{0}}, "f32.const": {[]byte{0x43}, immFloat, nil},
	"v128.load": {[]byte{0xfd, 0}, immMem, []byte{2}}, "v128.store": {[]byte{0xfd, 11}, immMem, []byte{2}},
	"v128.load32_splat": {[]byte{0xfd, 9}, immMem, []byte{2}}, "v128.load32_zero": {[]byte{0xfd, 0x5c}, immMem, []byte{2}},
	"v128.store32_lane":   {[]byte{0xfd, 0x5a}, immMemLane, []byte{2}},
	"f32x4.extract_lane":  {[]byte{0xfd, 0x1f}, immLane, nil},
	"f64x2.extract_lane":  {[]byte{0xfd, 0x21}, immLane, nil},
	"f64x2.replace_lane":  {[]byte{0xfd, 0x22}, immLane, nil},
	"i64x2.high_twice":    {[]byte{0xfd, 0x0d}, immRaw, []byte{8, 9, 10, 11, 12, 13, 14, 15, 8, 9, 10, 11, 12, 13, 14, 15}}, // a shuffle
	"i32.trunc_sat_f64_s": {[]byte{0xfc, 2}, immNone, nil}, "i32.trunc_sat_f64_u": {[]byte{0xfc, 3}, immNone, nil},
	"i64.trunc_sat_f64_s": {[]byte{0xfc, 6}, immNone, nil},
	"i32.trunc_sat_f32_s": {[]byte{0xfc, 0}, immNone, nil}, "i32.trunc_sat_f32_u": {[]byte{0xfc, 1}, immNone, nil},
	"i64.trunc_sat_f32_s": {[]byte{0xfc, 4}, immNone, nil}, "i64.trunc_sat_f32_u": {[]byte{0xfc, 5}, immNone, nil}, "i64.trunc_sat_f64_u": {[]byte{0xfc, 7}, immNone, nil},
	"i32x4.replace_lane": {[]byte{0xfd, 0x1c}, immLane, nil},
	"i32.load8_s":        {[]byte{0x2c}, immMem, []byte{0}},
	"v128.load16x4_u":    {[]byte{0xfd, 4}, immMem, []byte{1}},
	"v128.store64_lane":  {[]byte{0xfd, 0x5b}, immMemLane, []byte{3}},
	"i32x4.extract_lane": {[]byte{0xfd, 0x1b}, immLane, nil},
	"f32x4.replace_lane": {[]byte{0xfd, 0x20}, immLane, nil},
	"v128.load64_zero":   {[]byte{0xfd, 0x5d}, immMem, []byte{2}},
	"i8x16.shuffle":      {[]byte{0xfd, 0x0d}, immNone, nil}, // the 16 places follow; see lanes.go
	"v128.zero":          {[]byte{0xfd, 0x0c}, immRaw, make([]byte, 16)},
	"f32x4.zip_low":      {[]byte{0xfd, 0x0d}, immRaw, []byte{0, 1, 2, 3, 16, 17, 18, 19, 4, 5, 6, 7, 20, 21, 22, 23}},
	"f32x4.zip_high":     {[]byte{0xfd, 0x0d}, immRaw, []byte{8, 9, 10, 11, 24, 25, 26, 27, 12, 13, 14, 15, 28, 29, 30, 31}},
	"i64x2.lows":         {[]byte{0xfd, 0x0d}, immRaw, []byte{0, 1, 2, 3, 4, 5, 6, 7, 16, 17, 18, 19, 20, 21, 22, 23}},
	"i64x2.highs":        {[]byte{0xfd, 0x0d}, immRaw, []byte{8, 9, 10, 11, 12, 13, 14, 15, 24, 25, 26, 27, 28, 29, 30, 31}},
}

func init() {
	for name, code := range map[string]byte{
		"unreachable": 0x00, "else": 0x05, "end": 0x0b, "return": 0x0f, "drop": 0x1a, "select": 0x1b,
		"i32.eqz": 0x45, "i32.eq": 0x46, "i32.ne": 0x47, "i32.lt_s": 0x48, "i32.lt_u": 0x49, "i32.gt_s": 0x4a,
		"i32.gt_u": 0x4b, "i32.le_s": 0x4c, "i32.ge_s": 0x4e, "i32.ge_u": 0x4f, "i64.eqz": 0x50, "i32.div_u": 0x6e, "i64.eq": 0x51, "i32.extend8_s": 0xc0,
		"i32.clz": 0x67, "i32.ctz": 0x68, "i32.popcnt": 0x69, "i32.le_u": 0x4d, "i32.rotl": 0x77, "i32.rotr": 0x78, "i32.extend16_s": 0xc1,
		"i64.ne": 0x52, "i64.lt_s": 0x53, "i64.lt_u": 0x54, "i64.gt_s": 0x55, "i64.gt_u": 0x56, "i64.le_s": 0x57, "i64.le_u": 0x58, "i64.ge_s": 0x59, "i64.ge_u": 0x5a,
		"i64.clz": 0x79, "i64.ctz": 0x7a, "i64.popcnt": 0x7b, "i64.sub": 0x7d, "i64.and": 0x83, "i64.or": 0x84, "i64.shl": 0x86, "i64.shr_s": 0x87,
		"i64.rotl": 0x89, "i64.rotr": 0x8a, "i64.extend_i32_s": 0xac, "f32.nearest": 0x90, "f32.copysign": 0x98, "f64.nearest": 0x9e,
		"f32.convert_i32_s": 0xb2, "f32.convert_i32_u": 0xb3, "f32.convert_i64_s": 0xb4, "f32.convert_i64_u": 0xb5, "f64.convert_i64_u": 0xba,
		"i32.reinterpret_f32": 0xbc, "f32.reinterpret_i32": 0xbe, "f64.reinterpret_i64": 0xbf,
		"i64.add": 0x7c, "i64.mul": 0x7e, "i64.xor": 0x85, "i64.shr_u": 0x88, "i64.extend_i32_u": 0xad, "i64.reinterpret_f64": 0xbd,
		"f64.eq": 0x61, "f64.ne": 0x62, "f64.lt": 0x63, "f64.gt": 0x64, "f64.le": 0x65, "f64.ge": 0x66,
		"i32.add": 0x6a, "i32.sub": 0x6b, "i32.mul": 0x6c, "i32.and": 0x71, "i32.or": 0x72, "i32.xor": 0x73,
		"i32.shl": 0x74, "i32.shr_s": 0x75, "i32.shr_u": 0x76, "i64.rem_s": 0x81,
		"f32.demote_f64": 0xb6, "f64.promote_f32": 0xbb,
		"f64.abs": 0x99, "f64.neg": 0x9a, "f64.ceil": 0x9b, "f64.floor": 0x9c, "f64.trunc": 0x9d, "f64.sqrt": 0x9f,
		"f64.add": 0xa0, "f64.sub": 0xa1, "f64.mul": 0xa2, "f64.div": 0xa3, "f64.min": 0xa4, "f64.max": 0xa5,
		"f64.copysign": 0xa6, "i32.wrap_i64": 0xa7, "i32.div_s": 0x6d, "i32.rem_s": 0x6f,
		"f32.eq": 0x5b, "f32.ne": 0x5c, "f32.lt": 0x5d, "f32.gt": 0x5e, "f32.le": 0x5f, "f32.ge": 0x60,
		"f32.abs": 0x8b, "f32.neg": 0x8c, "f32.ceil": 0x8d, "f32.floor": 0x8e, "f32.trunc": 0x8f, "f32.sqrt": 0x91,
		"f32.add": 0x92, "f32.sub": 0x93, "f32.mul": 0x94, "f32.div": 0x95, "f32.min": 0x96, "f32.max": 0x97,
		"f64.convert_i32_s": 0xb7, "f64.convert_i32_u": 0xb8, "f64.convert_i64_s": 0xb9,
	} {
		opcodes[name] = opcode{code: []byte{code}}
	}
	for name, code := range map[string]uint64{
		"v128.not": 0x4d, "v128.andnot": 0x4f, "v128.any_true": 0x53, "i32x4.all_true": 0xa3, "i32x4.abs": 0xa0, "i32x4.neg": 0xa1,
		"i32x4.ne": 0x38, "i32x4.lt_s": 0x39, "i32x4.gt_s": 0x3b, "i32x4.le_s": 0x3d, "i32x4.ge_s": 0x3f, "i32x4.mul": 0xb5,
		"i32x4.min_s": 0xb6, "i32x4.min_u": 0xb7, "i32x4.max_s": 0xb8, "i32x4.max_u": 0xb9, "f32x4.ceil": 0x67, "f32x4.trunc": 0x69, "f32x4.nearest": 0x6a,
		"f32x4.pmin": 0xea, "f32x4.pmax": 0xeb, "i32x4.trunc_sat_f32x4_u": 0xf9, "f32x4.convert_i32x4_u": 0xfb,
		"i32x4.splat": 0x11, "f32x4.splat": 0x13, "f32x4.eq": 0x41, "f32x4.ne": 0x42, "f32x4.lt": 0x43, "f32x4.gt": 0x44, "f32x4.le": 0x45, "f32x4.ge": 0x46, "i32x4.eq": 0x37, "i32x4.gt_u": 0x3c, "v128.xor": 0x51,
		"i16x8.narrow_i32x4_u": 0x86, "i16x8.extend_low_i8x16_s": 0x87, "i16x8.extend_low_i8x16_u": 0x89,
		"i32x4.extend_low_i16x8_s": 0xa7, "i32x4.extend_low_i16x8_u": 0xa9,
		"v128.and": 0x4e, "v128.or": 0x50, "v128.bitselect": 0x52, "f64x2.promote_low_f32x4": 0x5f, "f32x4.floor": 0x68,
		"i32x4.bitmask": 0xa4, "i32x4.shl": 0xab, "i32x4.shr_s": 0xac, "i32x4.shr_u": 0xad, "i32x4.add": 0xae, "i32x4.sub": 0xb1,
		"f32x4.abs": 0xe0, "f32x4.neg": 0xe1, "f32x4.sqrt": 0xe3, "f32x4.add": 0xe4, "f32x4.sub": 0xe5, "f32x4.mul": 0xe6,
		"f32x4.div": 0xe7, "f32x4.min": 0xe8, "f32x4.max": 0xe9, "f64x2.add": 0xf0, "f64x2.splat": 0x14,
		"i32x4.trunc_sat_f32x4_s": 0xf8, "f32x4.convert_i32x4_s": 0xfa,
	} {
		opcodes[name] = opcode{code: uleb([]byte{0xfd}, code)}
	}
}

// code is a function body under construction.
type code struct {
	buf   []byte
	depth int // number of open blocks

	converts   string // the last instruction that made a number of 32 bits, see undo
	start, end int    // where it is
}

// undo takes back a conversion if it is the last instruction, and reports whether it did.
func (c *code) undo(name string) bool {
	if c.converts != name || c.end != len(c.buf) {
		return false
	}
	c.buf, c.converts = c.buf[:c.start], ""
	return true
}

func (c *code) op(name string, imm ...int) {
	o, ok := opcodes[name]
	if !ok {
		panic("unknown instruction " + name)
	}
	c.buf = append(c.buf, o.code...)
	switch name {
	case "f64.convert_i32_s", "f64.convert_i32_u", "f64.promote_f32":
		c.converts, c.start, c.end = name, len(c.buf)-1, len(c.buf)
	}
	arg := func(def int) int {
		if len(imm) > 0 {
			return imm[0]
		}
		return def
	}
	switch o.kind {
	case immIndex:
		c.buf = uleb(c.buf, uint64(imm[0]))
	case immInt:
		c.buf = sleb(c.buf, int64(imm[0]))
	case immBlock:
		c.buf = append(c.buf, byte(arg(0x40)))
		c.depth++
	case immMem:
		c.buf = uleb(append(c.buf, o.raw...), uint64(arg(0)))
	case immRaw:
		c.buf = append(c.buf, o.raw...)
	case immLane:
		c.buf = append(c.buf, byte(imm[0]))
	case immMemLane:
		offset := 0
		if len(imm) > 1 {
			offset = imm[1]
		}
		c.buf = append(uleb(append(c.buf, o.raw...), uint64(offset)), byte(imm[0]))
	case immFloat:
		panic("use code.f64")
	}
	if name == "end" {
		c.depth--
	}
}

func (c *code) f64(v float64) {
	c.buf = append(c.buf, opcodes["f64.const"].code...)
	c.buf = binary.LittleEndian.AppendUint64(c.buf, math.Float64bits(v))
}

func (c *code) f32(v float32) {
	c.buf = append(c.buf, opcodes["f32.const"].code...)
	c.buf = binary.LittleEndian.AppendUint32(c.buf, math.Float32bits(v))
}

// asm assembles whitespace-separated instructions; "$name" is a function
// index, and "name:type" gives a block a result type.
func (c *code) asm(text string, funcs map[string]int) {
	words := strings.Fields(text)
	for i := 0; i < len(words); i++ {
		name := words[i]
		if base, res, ok := strings.Cut(name, ":"); ok {
			c.op(base, int(map[string]byte{"i32": valI32, "f64": valF64}[res]))
			continue
		}
		var arg string
		if i+1 < len(words) && opcodes[words[i+1]].code == nil && !strings.Contains(words[i+1], ":") {
			i++
			arg = words[i]
		}
		switch {
		case arg == "":
			c.op(name)
		case arg[0] == '$':
			idx, ok := funcs[arg[1:]]
			if !ok {
				panic("unknown function " + arg)
			}
			c.op(name, idx)
		case name == "f32.const":
			v, err := strconv.ParseFloat(arg, 32)
			if err != nil {
				panic(err)
			}
			c.buf = binary.LittleEndian.AppendUint32(append(c.buf, opcodes[name].code...), math.Float32bits(float32(v)))
		case name == "f64.const":
			v, err := strconv.ParseFloat(arg, 64)
			if err != nil {
				panic(err)
			}
			c.f64(v)
		default:
			v, err := strconv.Atoi(arg)
			if err != nil {
				panic(err)
			}
			c.op(name, v)
		}
	}
}

// ---- Module ----

type signature struct{ params, results string } // strings of valtype bytes

type wasmFunc struct {
	name   string
	sig    signature
	locals []byte // valtypes, without the parameters
	body   []byte // without the final end
}

type wasmImport struct {
	module, name string
	sig          signature
}

type wasmExport struct {
	name string
	fn   int
}

type module struct {
	imports []wasmImport
	funcs   []wasmFunc
	globals []byte // valtypes; initialized to zero, except for global 0
	exports []wasmExport
	shared  []int  // globals that the loader uses, exported as "$.0" and so on
	data    []byte // placed at address 0
	heap    int    // initial value of global 0
	meta    []byte // contents of the "ritual" custom section

	cores        []byte // the module for other cores, in a custom section
	bare         bool   // no custom sections
	sharedMemory bool   // imported as env.memory, for several threads
}

func (m *module) encode() []byte {
	out := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, body []byte) {
		out = append(uleb(append(out, id), uint64(len(body))), body...)
	}
	count := func(n int) []byte { return uleb(nil, uint64(n)) }

	var types []signature
	index := map[signature]int{}
	typeOf := func(s signature) uint64 {
		i, ok := index[s]
		if !ok {
			i = len(types)
			index[s] = i
			types = append(types, s)
		}
		return uint64(i)
	}
	imports := count(len(m.imports))
	if m.sharedMemory {
		imports = append(append([]byte{1}, "\x03env\x06memory\x02\x03\x01"...), uleb(nil, 65536)...)
	}
	for _, im := range m.imports {
		imports = append(wasmName(wasmName(imports, im.module), im.name), 0x00)
		imports = uleb(imports, typeOf(im.sig))
	}
	decls, bodies := count(len(m.funcs)), count(len(m.funcs))
	for _, f := range m.funcs {
		decls = uleb(decls, typeOf(f.sig))
		b := count(len(f.locals))
		for _, l := range f.locals {
			b = append(b, 1, l)
		}
		b = append(append(b, f.body...), 0x0b)
		bodies = append(uleb(bodies, uint64(len(b))), b...)
	}
	sigs := count(len(types))
	for _, s := range types {
		sigs = wasmName(append(sigs, 0x60), s.params) // a name and a vec(byte) encode alike
		sigs = wasmName(sigs, s.results)
	}
	section(1, sigs)
	section(2, imports)
	section(3, decls)
	if !m.sharedMemory {
		section(5, append([]byte{1, 0}, uleb(nil, uint64(m.heap/65536+1))...))
	}

	globals := count(len(m.globals))
	for i, g := range m.globals {
		var init code
		if g == valF64 {
			init.f64(0)
		} else if g == valV128 {
			init.op("v128.zero")
		} else if i == 0 {
			init.op("i32.const", m.heap)
		} else {
			init.op("i32.const", 0)
		}
		globals = append(append(append(globals, g, 1), init.buf...), 0x0b)
	}
	section(6, globals)

	exports := count(len(m.exports) + len(m.shared) + 1)
	exports = append(wasmName(exports, "memory"), 0x02, 0)
	for _, e := range m.exports {
		exports = uleb(append(wasmName(exports, e.name), 0x00), uint64(e.fn))
	}
	for _, i := range m.shared {
		exports = uleb(append(wasmName(exports, "$."+strconv.Itoa(i)), 0x03), uint64(i))
	}
	section(7, exports)
	section(10, bodies)
	if m.bare {
		return out
	}
	section(11, append(uleb([]byte{1, 0, 0x41, 0, 0x0b}, uint64(len(m.data))), m.data...))
	if m.cores != nil {
		section(0, append(wasmName(nil, "ritual-cores"), m.cores...))
	}
	section(0, append(wasmName(nil, "ritual"), m.meta...))

	// Function names, for readable stack traces.
	names := count(len(m.imports) + len(m.funcs))
	for i, im := range m.imports {
		names = wasmName(uleb(names, uint64(i)), im.module+"."+im.name)
	}
	for i, f := range m.funcs {
		names = wasmName(uleb(names, uint64(len(m.imports)+i)), f.name)
	}
	section(0, append(uleb(append(wasmName(nil, "name"), 1), uint64(len(names))), names...))
	return out
}
