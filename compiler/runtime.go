package compiler

// Memory layout
//
//	string: [length i32] [UTF-16 code units...]
//	array:  [length i32] [capacity i32] [data pointer i32], 8-byte elements,
//	        except float (4 bytes), half (2), byte and tiny (1)
//	grid:   like an array, and then its sizes, i32 each; see kernels.go
//	archetype:  8 bytes for each field
//
// Address 0 holds a zero header, so a null pointer reads as an empty string
// or array. Addresses 16 to 47 are for rituals that falter, have a deadline or get stuck;
// 48 to 63 are for loops that free memory; see waiting.go and regions.go, the former also for the frames of rituals that wait. Strings are
// immutable. Global 0 is the heap top; allocating
// only ever moves it up. The loader (or package host) frees memory while nothing runs: it copies
// what is still reachable to the start of the heap, clears the rest, and moves
// global 0 back. So fresh memory is always zero.

const dataStart = 64

type runtimeFunc struct {
	name, params, results, locals string // i = i32, l = i64, f = f64
	body                          string
}

// Imports from the "env" module that every program has.
var runtimeImports = []runtimeFunc{
	{name: "log", params: "i"},
	{name: "num_to_str", params: "f", results: "i"},
	{name: "val_to_str", params: "ii", results: "i"}, // array or archetype, index of its type in the metadata
	{name: "to_words", params: "ii", results: "i"},   // the same for `${value}`, where archetypes have a line for every field
	{name: "str_to_num", params: "i", results: "f"},
	{name: "split", params: "ii", results: "i"},
	{name: "to_json", params: "ii", results: "i"},    // address of any value, index of its type
	{name: "parse_json", params: "ii", results: "i"}, // words, index of the type; gives the address of the value or falters
	{name: "fmod", params: "ff", results: "f"},
	{name: "doom", params: "i"},     // does not return
	{name: "slumber", params: "fi"}, // milliseconds, leaf to complete
	{name: "now", results: "f"},     // milliseconds
	{name: "turn", results: "f"},    // like now, but first runs rituals whose slumber is over; see checkTime
	{name: "done", params: "i"},     // a frame without a parent has finished
	{name: "fail", params: "ff"},    // index, length; does not return. Length -1: pop from empty array; -2: archetype not made yet
}

// Imports for TOML and CSV, if the program uses them. They are like to_json and
// parse_json, and take the separator, or 0.
// formatOrder is the order of formatImports in a module.
var formatOrder = []string{"TOML", "CSV", "HEX", "FLOAT", "HALF", "SAFETENSORS", "MIRROR"}

var formatImports = map[string][]runtimeFunc{
	"TOML": {{name: "to_toml", params: "iii", results: "i"}, {name: "parse_toml", params: "iii", results: "i"}},
	"CSV":  {{name: "to_csv", params: "iii", results: "i"}, {name: "parse_csv", params: "iii", results: "i"}},
	"HEX":  {{name: "parse_hex", params: "iii", results: "i"}},

	"SAFETENSORS": {{name: "to_safetensors", params: "ii", results: "i"}, {name: "parse_safetensors", params: "ii", results: "i"}}, // byte[], not words

	"MIRROR": {{name: "mirror", params: "ii", results: "i"}}, // address, index of its type; gives the address of the copy

	"FLOAT": {{name: "float_to_str", params: "f", results: "i"}},
	"HALF":  {{name: "half_to_str", params: "f", results: "i"}},
}

var runtimeFuncs = []runtimeFunc{
	// alloc(size) -> 8-byte aligned pointer
	{"alloc", "i", "i", "iii", `
		global.get 0  local.tee 1
		local.get 0  local.get 0  i32.eqz  i32.add  i32.add  i32.const 7  i32.add  i32.const -8  i32.and  local.tee 2
		local.get 1  i32.lt_u
		if unreachable end
		local.get 2  i32.const 1  i32.sub  i32.const 16  i32.shr_u  i32.const 1  i32.add
		memory.size  i32.sub  local.tee 3
		i32.const 0  i32.gt_s
		if
			local.get 3  memory.grow  i32.const -1  i32.eq
			if unreachable end
		end
		local.get 2  global.set 0
		local.get 1`},

	// concat(a, b) -> string
	{"concat", "ii", "i", "i", `
		local.get 0  i32.load  i32.eqz  if local.get 1 return end
		local.get 1  i32.load  i32.eqz  if local.get 0 return end
		local.get 0  i32.load  local.get 1  i32.load  i32.add
		i32.const 1  i32.shl  i32.const 4  i32.add  call $alloc  local.tee 2
		local.get 0  i32.load  local.get 1  i32.load  i32.add  i32.store
		local.get 2  i32.const 4  i32.add
		local.get 0  i32.const 4  i32.add
		local.get 0  i32.load  i32.const 1  i32.shl  memory.copy
		local.get 2  i32.const 4  i32.add  local.get 0  i32.load  i32.const 1  i32.shl  i32.add
		local.get 1  i32.const 4  i32.add
		local.get 1  i32.load  i32.const 1  i32.shl  memory.copy
		local.get 2`},

	// strcmp(a, b) -> negative, zero or positive; compares code units
	{"strcmp", "ii", "i", "iii", `
		local.get 0  local.get 1  i32.eq  if i32.const 0 return end
		local.get 0  i32.load  local.get 1  i32.load
		local.get 0  i32.load  local.get 1  i32.load  i32.lt_u  select  local.set 2
		block loop
			local.get 3  local.get 2  i32.ge_u  br_if 1
			local.get 0  local.get 3  i32.const 1  i32.shl  i32.add  i32.load16_u 4
			local.get 1  local.get 3  i32.const 1  i32.shl  i32.add  i32.load16_u 4
			i32.sub  local.tee 4
			if local.get 4 return end
			local.get 3  i32.const 1  i32.add  local.set 3
			br 0
		end end
		local.get 0  i32.load  local.get 1  i32.load  i32.sub`},

	// bounds(index, length) -> checked index. Adding 2 to the power of 52 puts a whole
	// number into the last bits, which is faster than converting it.
	{"bounds", "fi", "i", "i", `
		local.get 0  f64.const 4503599627370496  f64.add  i64.reinterpret_f64  i32.wrap_i64  local.tee 2
		local.get 1  i32.lt_u
		local.get 2  f64.convert_i32_u  local.get 0  f64.eq  i32.and
		if local.get 2 return end
		local.get 0  local.get 1  f64.convert_i32_u  call $fail
		unreachable`},

	// char_at(s, index) -> one-character string
	{"char_at", "if", "i", "ii", `
		local.get 1  local.get 0  i32.load  call $bounds  local.set 2
		i32.const 6  call $alloc  local.tee 3
		i32.const 1  i32.store
		local.get 3
		local.get 0  local.get 2  i32.const 1  i32.shl  i32.add  i32.load16_u 4
		i32.store16 4
		local.get 3`},

	// char_code_at(s, index) -> code unit, or NaN when out of range
	{"char_code_at", "if", "f", "", `
		local.get 1  local.get 1  f64.ne  if f64.const 0 local.set 1 end
		local.get 1  f64.trunc  local.tee 1  f64.const 0  f64.ge
		local.get 1  local.get 0  i32.load  f64.convert_i32_u  f64.lt  i32.and
		if:f64
			local.get 0  local.get 1  i32.trunc_sat_f64_u  i32.const 1  i32.shl  i32.add
			i32.load16_u 4  f64.convert_i32_u
		else
			f64.const NaN
		end`},

	// substring(s, from, to) -> string; clamps and swaps like JS
	{"substring", "iff", "i", "iiii", `
		local.get 1  f64.const 0  f64.max  local.get 0  i32.load  f64.convert_i32_u  f64.min
		i32.trunc_sat_f64_s  local.set 3
		local.get 2  f64.const 0  f64.max  local.get 0  i32.load  f64.convert_i32_u  f64.min
		i32.trunc_sat_f64_s  local.set 4
		local.get 3  local.get 4  i32.gt_s
		if local.get 3  local.get 4  local.set 3  local.set 4 end
		local.get 4  local.get 3  i32.sub  local.tee 5
		i32.const 1  i32.shl  i32.const 4  i32.add  call $alloc  local.tee 6
		local.get 5  i32.store
		local.get 6  i32.const 4  i32.add
		local.get 0  local.get 3  i32.const 1  i32.shl  i32.add  i32.const 4  i32.add
		local.get 5  i32.const 1  i32.shl  memory.copy
		local.get 6`},

	// new_array(length) -> array with uninitialized elements
	{"new_array", "i", "i", "i", `
		i32.const 12  call $alloc  local.tee 1
		local.get 0  i32.store
		local.get 1  local.get 0  i32.store 4
		local.get 1  local.get 0  i32.const 3  i32.shl  call $alloc  i32.store 8
		local.get 1`},

	// elem(array, index) -> address of an existing element
	{"elem", "if", "i", "", `
		local.get 1  local.get 0  i32.load  call $bounds  i32.const 3  i32.shl
		local.get 0  i32.load 8  i32.add`},

	// slot(array) -> address of a new element at the end
	{"slot", "i", "i", "iii", `
		local.get 0  i32.eqz  if unreachable end
		local.get 0  i32.load  local.tee 1
		local.get 0  i32.load 4  i32.eq
		if
			local.get 1  i32.const 1  i32.shl  i32.const 4  i32.add  local.tee 2
			i32.const 3  i32.shl  call $alloc  local.tee 3
			local.get 0  i32.load 8  local.get 1  i32.const 3  i32.shl  memory.copy
			local.get 0  local.get 2  i32.store 4
			local.get 0  local.get 3  i32.store 8
		end
		local.get 0  local.get 1  i32.const 1  i32.add  i32.store
		local.get 0  i32.load 8  local.get 1  i32.const 3  i32.shl  i32.add`},

	// elem_w(array, index) -> address for writing; a[a.length] = x appends
	{"elem_w", "if", "i", "", `
		local.get 1  local.get 0  i32.load  f64.convert_i32_u  f64.eq
		if local.get 0  call $slot  return end
		local.get 0  local.get 1  call $elem`},

	// pop(array) -> address of the removed element
	{"pop", "i", "i", "i", `
		local.get 0  i32.load  i32.eqz
		if f64.const 0  f64.const -1  call $fail  unreachable end
		local.get 0  local.get 0  i32.load  i32.const 1  i32.sub  local.tee 1  i32.store
		local.get 0  i32.load 8  local.get 1  i32.const 3  i32.shl  i32.add`},

	// made(archetype) -> the same archetype; fails for null
	{"made", "i", "i", "", `
		local.get 0  i32.eqz
		if f64.const 0  f64.const -2  call $fail  unreachable end
		local.get 0`},

	// limit(frame) -> its deadline, or Infinity
	{"limit", "i", "f", "f", `
		local.get 0  f32.load 4  f64.promote_f32  local.tee 1
		f64.const 0  f64.eq  if f64.const Inf  return end
		local.get 1`},

	// set_limit(frame, ms): it has that long from now, or less if its parent has
	{"set_limit", "if", "", "", `
		local.get 0
		local.get 0  call $limit  call $now  local.get 1  f64.add  f64.min
		f32.demote_f64  f32.store 4`},

	// set_deadline(time) -> the previous one
	{"set_deadline", "f", "f", "", `
		i32.const 0  f64.load 32
		i32.const 0  local.get 0  f64.store 32`},

	{"resume_timed", "i", "i", "f", `
		local.get 0  call $limit  call $set_deadline  local.set 1
		local.get 0  call $resume
		local.get 1  call $set_deadline  drop`},

	// late() -> whether the deadline has passed; looks only at every 64th call
	{"late", "", "i", "i", `
		i32.const 0  i32.const 0  i32.load 20  i32.const 1  i32.sub  local.tee 0  i32.store 20
		local.get 0  i32.const 0  i32.gt_s  if i32.const 0  return end
		i32.const 0  i32.const 64  i32.store 20
		call $turn  i32.const 0  f64.load 32  f64.ge`},

	// run(frame): resumes a frame, and its parents as long as they finish or have
	// to look again. One that is busy only gets a note; see "Turns" in waiting.go.
	{"run", "i", "", "i", `
		loop
			local.get 0  i32.load 24
			if local.get 0  i32.const 1  i32.store 16  return end
			local.get 0  i32.const 0  i32.store 16
			local.get 0  call $limit  call $set_deadline  drop
			local.get 0  call $resume  i32.eqz
			if
				loop
					local.get 0  i32.load 8  local.tee 0  i32.eqz  if return end
					local.get 0  i32.load 12  i32.eqz  local.get 0  i32.load 16  i32.const 0  i32.ne  i32.and  br_if 2
					br 0
				end
			end
			local.get 0  i32.load 8  local.tee 1  i32.eqz
			if local.get 0  call $done  return end
			local.get 1  local.set 0  br 0
		end`},

	// cancel(frame): the frame runs its cleanup instead of continuing
	{"cancel", "i", "", "fi", `
		local.get 0  i32.load 12  if return end
		local.get 0  i32.const 3  i32.store 12
		local.get 0  i32.load  i32.const 0  i32.le_s  if return end
		i32.const 0  i32.load 44  local.set 2
		f64.const Inf  call $set_deadline  local.set 1
		local.get 0  call $resume  drop
		i32.const 0  local.get 2  i32.store 44
		local.get 1  call $set_deadline  drop`},

	// kids_find(frames, count, status) -> the first frame with that status, or 0
	{"kids_find", "iii", "i", "ii", `
		block loop
			local.get 3  local.get 1  i32.ge_u  br_if 1
			local.get 0  i32.load 8  local.get 3  i32.const 3  i32.shl  i32.add  i32.load  local.tee 4
			i32.load 12  local.get 2  i32.eq  if local.get 4  return end
			local.get 3  i32.const 1  i32.add  local.set 3
			br 0
		end end
		i32.const 0`},

	// kids_active(frames, count) -> how many have not finished
	{"kids_active", "ii", "i", "ii", `
		block loop
			local.get 2  local.get 1  i32.ge_u  br_if 1
			local.get 0  i32.load 8  local.get 2  i32.const 3  i32.shl  i32.add  i32.load
			i32.load 12  i32.eqz  local.get 3  i32.add  local.set 3
			local.get 2  i32.const 1  i32.add  local.set 2
			br 0
		end end
		local.get 3`},

	{"kids_cancel", "ii", "", "i", `
		block loop
			local.get 2  local.get 1  i32.ge_u  br_if 1
			local.get 0  i32.load 8  local.get 2  i32.const 3  i32.shl  i32.add  i32.load  call $cancel
			local.get 2  i32.const 1  i32.add  local.set 2
			br 0
		end end`},

	// kids_results(frames) -> array with the result of each
	{"kids_results", "i", "i", "ii", `
		local.get 0  i32.load  call $new_array  local.set 1
		block loop
			local.get 2  local.get 0  i32.load  i32.ge_u  br_if 1
			local.get 1  i32.load 8  local.get 2  i32.const 3  i32.shl  i32.add
			local.get 0  i32.load 8  local.get 2  i32.const 3  i32.shl  i32.add  i32.load
			f64.load 16  f64.store
			local.get 2  i32.const 1  i32.add  local.set 2
			br 0
		end end
		local.get 1`},

	// mod(a, b) -> a % b; exact integer path, otherwise ask the host
	{"mod", "ff", "f", "ll", `
		local.get 0  f64.abs  f64.const 9007199254740992  f64.le
		local.get 1  f64.abs  f64.const 9007199254740992  f64.le  i32.and
		if
			local.get 0  i64.trunc_sat_f64_s  local.tee 2  f64.convert_i64_s  local.get 0  f64.eq
			local.get 1  i64.trunc_sat_f64_s  local.tee 3  f64.convert_i64_s  local.get 1  f64.eq  i32.and
			local.get 3  i64.eqz  i32.eqz  i32.and
			if
				local.get 2  local.get 3  i64.rem_s  f64.convert_i64_s
				local.get 0  f64.copysign  return
			end
		end
		local.get 0  local.get 1  call $fmod`},

	// to_int(x) -> JS ToInt32
	{"to_int", "f", "i", "", `
		local.get 0  f64.abs  f64.const 9223372036854775807  f64.lt
		if:f64 local.get 0 else local.get 0  f64.const 4294967296  call $fmod end
		i64.trunc_sat_f64_s  i32.wrap_i64`},
}

func (r runtimeFunc) signature() signature {
	return signature{valTypes(r.params), valTypes(r.results)}
}

func valTypes(s string) string {
	b := make([]byte, len(s))
	for i := range s {
		b[i] = map[byte]byte{'i': valI32, 'l': valI64, 'f': valF64, 's': valF32, 'v': valV128}[s[i]]
	}
	return string(b)
}
