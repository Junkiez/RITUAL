package compiler

import (
	"strings"
	"testing"
)

func TestRunes(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	const all = `reveal runes ones(x: int): int { local.get x  i32.popcnt } // counts the bits
runes hash(a: int, b: int): int {
  local h i64
  local.get a i64.extend_i32_s i64.const -7046029254386353 i64.mul local.tee h
  i64.const 32 i64.shr_u local.get b i64.extend_i32_u i64.xor i32.wrap_i64
}
runes near(a: float4, b: float4): thuth { local.get a local.get b f32x4.sub f32x4.abs f32.const 0.01 f32x4.splat f32x4.lt i32x4.all_true }
runes turn(x, y: float): number { local.get x f64.const -1.5e3 f64.mul local.get y f64.promote_f32 f64.add f64.const -0 f64.add }
runes third(v: float4, w: float4): float { local.get v local.get w i32.const 1 select f32x4.extract_lane 2 i32.const 0xFFFFFFFF drop }
runes yes_(x: thuth): thuth { i32.const 6 local.get x i32.mul }
`
	got := run(t, all+`tell(ones(255), ones(-1), hash(3, 4), near(float4(1), float4(1.001)), near(float4(1), float4(1, 1, 1, 2)), turn(2, 0.5), third([1, 2, 3, 4], float4(9)), yes_(yes), yes_(no));
tell([1, 2, 3].map(ones));`, "")
	if want := "8 32 -4921599 true false -2999.5 3 true false\n1,1,2"; got != want {
		t.Errorf("%q instead of %q", got, want)
	}
	for _, tt := range []struct{ src, want string }{
		{all, ""},
		{`runes Phase { Dawn, Dusk }`, "1:1: an enum is spelled 'glyph' in ritual; runes are instructions of WebAssembly"},
		{`runes f(x: words): int { }`, "1:9: runes work with number, int, float, float4 and thuth, not with words"},
		{`runes f(x: int): float2 { }`, "1:18: runes work with number, int, float, float4 and thuth, not with float2"},
		{`runes f(x: int) { }`, "runes have to say what they give"},
		{`runes f(x: int): int { }`, "1:24: runes 'f' have to leave i32, but leave nothing"},
		{`runes f(x: int): int { local.get x local.get x }`, "have to leave i32, but leave i32, i32"},
		{`runes f(x: int): int { local.get y }`, "1:34: 'y' is not declared"},
		{`runes f(x: int): int { local.get x f64.abs }`, "1:36: 'f64.abs' takes f64, but there is i32"},
		{`runes f(x: int): int { i32.add }`, "'i32.add' takes i32, i32, but there is nothing"},
		{`runes f(x: int): int { local.get x i32.load }`, "runes have no instruction 'i32.load'; they only calculate, without memory, jumps and calls"},
		{`runes f(x: int): int { local.get x local.get x i32.div_s }`, "runes have no instruction 'i32.div_s'"},
		{`runes f(x: int): int { loop end }`, "runes have no instruction 'loop'"},
		{`runes f(x: int): int { i32.const 1.5 }`, "1:34: i32.const needs a whole number from -2147483648 to 4294967295"},
		{`runes f(x: int): int { i32.const x }`, "i32.const needs a number"},
		{`runes f(x: int): number { f64.const 1e999 }`, "this number is too large"},
		{`runes f(x: int): int { local x i32 local.get x }`, "'x' is already declared"},
		{`runes f(x: int): int { local y int }`, "a local is i32, i64, f32, f64 or v128"},
		{`runes f(x: float4): float { local.get x f32x4.extract_lane 4 }`, "'f32x4.extract_lane' needs a lane from 0 to 3"},
		{`runes f(x: int): int { drop }`, "'drop' needs a value, but there is nothing"},
		{`runes f(x: int): int { i32.const 1 f32.const 1 i32.const 1 select }`, "'select' takes f32, f32, but there is i32, f32"},
		{`runes f(x: int): int { local.get x`, "expected '}', found end of file"},
		{`{ runes f(x: int): int { local.get x } }`, "runes can only be declared at the top level"},
		{`runes f(x): number { local.get x } runes f(x): number { local.get x }`, "'f' is already declared"},
		{`runes f(x): number { local.get x } tell(gradient(f(2)));`, "a gradient cannot follow 'f': it is made of runes"},
		{`immortal a: float[] = [1, 2]; runes f(x: float): float { local.get x } @gpu chant (immortal i := range(2)) a[i] = f(a[i]);`, ""},
	} {
		_, err := Compile(tt.src)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v", tt.src, err)
		}
		if err := compareCompilers(self, []selfFile{{"", tt.src}}, false); err != nil {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
}
