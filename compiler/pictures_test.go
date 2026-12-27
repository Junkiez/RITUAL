package compiler

import (
	"strings"
	"testing"
)

func TestPictures(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	for _, tt := range []struct{ src, want string }{
		{`immortal sky = vision(9, 9); sky[1] = float4(1);`, "1:33: a vision needs 2 indices: sky[y, x]"},
		{`vision(9, 9)[1, 2] = float4(1);`, "1:13: put the vision in a variable first"},
		{`archetype vision { x }`, "1:11: the name 'vision' is reserved for pictures"},
		{`immortal sky = vision(9, 9); sky.dot(1, 2, 3);`, "1:38: expected float2, got number"},
		{`immortal sky = vision(9, 9); sky.dot(float2(1), 2);`, "wrong number of arguments: expected 3, got 2"},
		{`immortal sky = vision(9, 9); sky.blur(1);`, "vision has no method 'blur'"},
		{`immortal sky = vision(9, 9); sky[1, 1] = 3;`, "cannot assign number to float4"},
		{`behold(3);`, "behold() needs vision here, got number"},
		{`$behold(3, 4);`, "$behold"},
		{`reveal ritual showOn() { } behold(vision(2, 2));`, "1:28: a program with behold() gives JavaScript a showOn(canvas) already"},
		{`ritual vision(x): number { give x; } ritual behold(x) { tell(x); } behold(vision(3));`, ""},
		{`archetype Eye { sky: vision, all: vision[] } reveal ritual f(e: Eye): vision { e.sky[1, 2].x += 1; e.all[0][1, 2]--; give e.all[0]; }`, "expected number, got float4"},
		{`archetype Eye { sky: vision, all: vision[] } reveal ritual f(e: Eye): vision { e.sky[1, 2].x += 1; e.all[0][1, 2] *= 2; behold(e.sky); give e.all[0]; }`, ""},
		{`immortal sky = vision(9, 9); sky.line(float2(1), float2(2), 1, float4(1), "over");`, "'over' is not a way to blend; there are \"cover\", \"add\", \"multiply\" and \"lighten\""},
		{`immortal sky = vision(9, 9); sky.circle(float2(1), 2);`, "wrong number of arguments: expected 4, got 2"},
		{`immortal sky = vision(9, 9); sky.rectangle(float2(1), 2, 3);`, "expected float2, got number"},
		{`immortal sky = vision(9, 9); sky.text(float2(1), 2, 3, float4(1));`, "expected words, got number"},
		{`immortal sky = vision(9, 9); sky.stamp(sky, float2(1), float2(2), "add"); tell(sky.at(1, 2).x, sky.textWide("a", 9));`, ""},
		{`immortal sky = vision(9, 9); sky.at(1);`, "wrong number of arguments: expected 2, got 1"},
		{`reveal ritual f(sky: vision, all: vision[]) { }`, ""},
		{`reveal ritual f(): vision { give evoke vision { wide: 1, high: 1, pixels: [float4(1)] }; }`, ""},
	} {
		_, err := Compile(tt.src)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: %v", tt.src, err)
		}
		if err := compareCompilers(self, []selfFile{{"", tt.src}}, false); err != nil {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
	// A program without pictures has nothing of them.
	if wasm, err := Compile(`tell(sum([1, 2].map(x => x + 1)));`); err != nil || strings.Contains(string(wasm), "vision") || strings.Contains(string(wasm), "behold") {
		t.Errorf("%v", err)
	}
}
