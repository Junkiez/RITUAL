package compiler

import (
	"os"
	"slices"
	"strings"
	"testing"
)

const particles = `archetype Particle { place: float3, speed: float3, mass: float, id }
immortal gravity = 9.81;
immortal all = range(4).map(i => evoke Particle { place: [i, 1, 0], speed: float3(0), mass: 1, id: i });
immortal other = range(4).map(i => evoke Particle { place: [i, 1, 0], speed: float3(0), mass: 1, id: i });
immortal out = float[8];
immortal picture = float[4, 4];
mortal total = 0;
`

var uncountable = []string{"8:1: " + uncounted}

// line 8 is the first one of each program.
func gpuWarnings(t *testing.T, src string) []string {
	t.Helper()
	out, err := build("", particles+src, "", false)
	if err != nil {
		t.Fatalf("%s\n%v", src, err)
	}
	for i, w := range out.Warnings {
		out.Warnings[i] = strings.Replace(w, ", so this chant runs on the processor", "", 1)
	}
	return out.Warnings
}

func TestGPUChants(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	for _, tt := range []struct {
		src  string
		want []string
	}{
		// What can go to the graphics card.
		{`ritual bounce(p: Particle) { ask (p.place.y < 0) p.speed.y *= -1; }
ritual step(dt: float) {
  @gpu
  chant (immortal p of all) { p.speed.y -= gravity * dt; p.place += p.speed * dt; bounce(p); }
}
step(0.1);`, nil},
		{`@gpu chant (immortal i, p of all) { out[i] = length(p.place) + Math.sqrt(p.mass); total += p.mass; }`, nil},
		{`@gpu chant (immortal i := range(4)) { chant (immortal j := range(4)) { picture[i, j] = i * j; } }`, nil},
		{`@gpu chant (immortal i := range(4)) { out[i * 2] = i; out[i * 2 + 1] = picture[i, 0]; }`, nil},
		{`@gpu chant (immortal i, p of all) { chant (immortal q of other) { ask (q === q || yes) continue; } }`, []string{"8:74: comparing archetypes cannot run on the graphics card"}},
		{`@gpu chant (immortal p of all) { chant (immortal q of other) { immortal d = q.place - p.place; p.speed += d * (q.mass / (d @ d + 1)); } }`, nil},
		{`@gpu chant (immortal i, p of all) { p.place = other[3 - i].place; }`, nil},
		{`@gpu chant (immortal p of all.filter(p => p.mass > 0)) { p.mass = 2; }`, nil},
		{`@gpu chant (immortal i := range(4).map(i => i * 2)) { out[i] = 1; }`, nil},
		{`archetype Hit { at: float3, far: thuth } ritual hit(p: Particle): Hit { give evoke Hit { at: p.place, far: p.place.x > 2 }; }
@gpu chant (immortal p of all) { immortal h = hit(p); ask (h.far) p.place = h.at; mortal n = 3; chant (n > 0) { n -= 1; ask (n === 1) banish; } }`, nil},
		{`archetype World { cells: float[], size: float, all: Particle[] } immortal w = evoke World { cells: float[4], size: 3, all };
@gpu chant (immortal i, p of w.all) { w.cells[i] = w.size + w.cells.length; p.mass = 1; }`, nil},
		{`glyph Kind { Water, Oil } archetype Cell { kind: Kind, wet: thuth } immortal cells = [evoke Cell { kind: Kind.Oil, wet: no }];
@gpu chant (immortal c of cells) { c.wet = c.kind === Kind.Water; }`, nil},
		{`@gpu chant (immortal i := range(4)) { immortal n = range(i).reduce((s, x) => s + x, 0); out[i] = n; }`, nil},

		// What cannot. Each piece gets its own warning.
		{`@gpu
chant (immortal p of all) {
  tell(p.id);
  immortal name = "a" + "b";
  p.mass = 2;
}`, []string{"10:3: tell() cannot run on the graphics card", "11:23: words cannot go to the graphics card"}},
		{`ritual greet(p: Particle) { tell(p.mass); }
ritual deep(p: Particle) { greet(p); }
@gpu chant (immortal p of all) { deep(p); greet(p); }`,
			[]string{"10:34: in ritual 'greet', tell() cannot run on the graphics card", "10:43: in ritual 'greet', tell() cannot run on the graphics card"}},
		{`@gpu chant (immortal p of all) { p.id = 3; }`, []string{"8:35: 'id' holds numbers with 64 bits, but the graphics card only has 32: make it a float or an int"}},
		{`@gpu chant (immortal n of [1, 2]) { total += n; }`, []string{"8:27: 'list' holds numbers with 64 bits, but the graphics card only has 32: make it a float or an int"}},
		{`@gpu chant (immortal n of ["a"]) { total += 1; }`, []string{"8:27: words cannot go to the graphics card"}},
		{`@gpu chant (immortal k, v of { "a": 1 }) { total += v; }`, []string{"8:30: a tome cannot go to the graphics card"}},
		{`mortal last = 0; @gpu chant (immortal p of all) { last = p.mass; }`, []string{"8:51: every round would change 'last'; they can only add to it, as in x += 1"}},
		{`@gpu chant (immortal i, p of all) { total += 1; out[i] = total; }`, []string{"8:58: 'total' has its value only after the last round"}},
		{`@gpu chant (immortal i, p of all) { p.mass = all[3 - i].mass; }`, []string{"8:56: other rounds change 'all.mass' at the same time; read from one list and change another"}},
		{`@gpu chant (immortal p of all) { all[0].mass = 1; out[2] = 1; }`, []string{"8:40: a round can only change its own element of 'all'", "8:54: a round can only change its own place in 'out'"}},
		{`@gpu chant (mortal i := range(4)) { i = 2; out[i] = 1; }`, []string{"8:47: a round can only change its own place in 'out'"}},
		{`@gpu chant (immortal i := range(9)) { out[i % 3] += out[i]; }`, []string{"8:56: 'out' has its value only after the last round"}},
		{`@gpu chant (immortal i := range(9)) { out[i % 3] += 1; out[i] = 2; }`, []string{"8:59: 'out' has its value only after the last round"}},
		{`@gpu chant (immortal i := range(9)) { out[i % 3] *= 2; }`, []string{"8:42: a round can only change its own place in 'out'"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky[0, 3] = float4(i); }`, []string{"8:71: a round can only change its own place in 'sky.pixels'"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.dot(float2(i), 3, float4(1), "cover"); sky[i, 0] = float4(1); }`, nil},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.dot(float2(i), 3, float4(1), "cover"); sky[i, 0].x = 1; }`, []string{"8:111: changing a pixel like this, where shapes are drawn as well, cannot go to the graphics card"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.text(float2(i), 3, "a" + i, float4(1)); immortal t = i > 3 ? "b" : "c"; sky.text(float2(i), 3, t, float4(1)); }`, nil},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) sky.text(float2(i), 3, ` + "`${i / 2}`" + `, float4(1));`, []string{"8:96: a number in words that may have a fraction cannot go to the graphics card"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) sky.text(float2(i), 3, "abc".split("")[i], float4(1));`, []string{"8:94: split() cannot run on the graphics card", "8:104: words cannot go to the graphics card"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) sky.stamp(sky, float2(i), float2(3));`, []string{"8:69: other rounds change 'sky.pixels' at the same time; read from one list and change another"}},
		{`immortal v = range(4).map(_ => vision(2, 2)); immortal a = v[0]; immortal b = v[1]; immortal c = v[2]; immortal d = v[3]; immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.stamp(a, float2(i), float2(3)); sky.stamp(b, float2(i), float2(3)); sky.stamp(c, float2(i), float2(3)); sky.stamp(d, float2(i), float2(3)); }`, []string{"8:329: stamping more than 3 pictures in one chant cannot go to the graphics card"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.dot(float2(i), 3, sky[i, i], "cover"); }`, []string{"8:93: other rounds change 'sky.pixels' at the same time; read from one list and change another"}},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { chant (immortal k := range(i)) sky.circle(float2(i, k), 3, float4(1)); }`, nil},
		{`immortal sky = vision(9, 9); @gpu chant (immortal i := range(9)) { sky.dot(float2(i), 3, sky[i, i]); }`, []string{"8:93: 'sky.pixels' has its value only after the last round"}},
		{`@gpu chant (immortal i := range(4)) { out[i * 2] = 1; out[i] = 2; }`, []string{"8:58: two rounds could change the same place in 'out'"}},
		{`@gpu chant (immortal i, p of all.filter(p => p.mass > 0)) { out[i] = 1; }`, []string{"8:22: the index after filter() depends on the rounds before"}},
		{`@gpu chant (immortal p of all) { ask (p.mass > 2) banish; ask (p.mass > 3) doom "heavy"; }`, []string{"8:51: 'banish' would end the chant early", "8:81: doom cannot run on the graphics card"}},
		{`ritual f() { @gpu chant (immortal p of all) { give; } } f();`, []string{"8:47: 'give' would end the chant early"}},
		{`ritual down(n: float): float { give n > 0 ? down(n - 1) : 0; } @gpu chant (immortal p of all) { p.mass = down(3); }`, []string{"8:106: in ritual 'down', 'down' calls itself, which cannot run on the graphics card"}},
		{`@gpu chant (immortal p of all) { p.mass = Math.random(); immortal l = [1, 2]; immortal m = out + 1; }`,
			[]string{"8:47: Math.random() cannot run on the graphics card", "8:71: a new list cannot go to the graphics card", "8:96: calculating with a whole list cannot run on the graphics card"}},
		{`curse (all[0].mass > 5) { tell("heavy"); } @gpu chant (immortal p of all) { p.mass = 2; }`, []string{"8:78: a curse watches 'mass' after every change"}},
		{`ward light(m: float) { ask (m > 9) doom "heavy"; } @light archetype Stone { m: float } immortal stones = [evoke Stone { m: 1 }];
@gpu chant (immortal s of stones) { s.m += 1; }`, []string{"9:41: in ritual 'light', doom cannot run on the graphics card"}},
		{`archetype Node { x: float, next: Node? } immortal nodes = [evoke Node { x: 1, next: void }];
@gpu chant (immortal n of nodes) { ask (immortal m := n.next) n.x = m.x; }`, []string{"9:56: something that may be void cannot go to the graphics card"}},
		{`spirit Thing { Particle } immortal things: Thing[] = [all[0]]; @gpu chant (immortal x of things) { x.mass = 1; }`, []string{"8:90: a spirit such as Thing cannot go to the graphics card"}},
		{`@gpu chant (mortal i = 0; i < 4; i++) { out[i] = 1; }`, nil},
		{`@gpu chant (mortal i: int = out.length - 1; i >= 0; i -= 1) { out[i] = all.length; }`, nil},
		{`@gpu chant (mortal i = 0; i < 8; i += 4) { out[i] = 1; out[i + 3] = 1; }`, nil},
		{`@gpu chant (immortal i := range(0, 8, 2)) { out[i] = 1; out[i + 1] = 1; }`, nil},
		{`@gpu chant (mortal i = 0; i < 8; i += 2) { out[i] = 1; out[i + 2] = 1; }`, []string{"8:59: a round can only change its own place in 'out'"}},
		{`@gpu chant (mortal i = 0; i < total; i++) { total += 1; }`, []string{"8:31: 'total' has its value only after the last round"}},
		{`@gpu chant (mortal i = 0; i < 4; i++) { ask (i === 2) i = 3; }`, uncountable},
		{`@gpu chant (mortal i = 1; i < 8; i *= 2) { out[i] = 1; }`, uncountable},
		{`@gpu chant (mortal i = 0; total < 8; i++) { total += 1; }`, uncountable},
		{`mortal n = 0; @gpu chant (; n < 4; n++) { out[n] = 1; }`, []string{strings.Replace(uncountable[0], "8:1:", "8:15:", 1)}},
		{`mortal n = 0; @gpu chant (n < 4) n++;`, []string{strings.Replace(uncountable[0], "8:1:", "8:15:", 1)}},
	} {
		if got := gpuWarnings(t, tt.src); !slices.Equal(got, tt.want) {
			t.Errorf("%s\ngot:\n%s\nwant:\n%s", tt.src, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
		if err := compareCompilers(self, []selfFile{{"", particles + tt.src}}, false); err != nil {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
}

// Without a graphics card, @gpu does not change what a program does. Package gpu has tests
// with one.
func TestGPUSame(t *testing.T) {
	const src = `ritual f(): number { %chant (immortal i, p of all) { p.mass += i; total += i; out[i] = i; } give total; } tell(f(), out, all[3].mass);`
	for _, before := range []string{"", "@gpu\n"} {
		if got := run(t, particles+strings.Replace(src, "%", before, 1), ""); got != "6 0,1,2,3,0,0,0,0 4" {
			t.Error(got)
		}
	}
	// The card only gets what it can do.
	for src, want := range map[string]int{src: 1, `@gpu chant (immortal i := range(4)) out[0] = i;`: 0, `chant (immortal i := range(4)) out[i] = i;`: 0} {
		wasm, err := Compile(particles + strings.Replace(src, "%", "@gpu ", 1))
		if got := strings.Count(string(wasm), "fn turn("); err != nil || got != want {
			t.Errorf("%s: %d shaders, %v", src, got, err)
		}
	}
}

// Both compilers write the same shaders.
func TestSelfChants(t *testing.T) {
	self := loadSelf(t, "../self/compiler.rit")
	text, err := os.ReadFile("../gpu/testdata/chants.txt")
	if err != nil {
		t.Fatal(err)
	}
	world, rest, _ := strings.Cut(strings.ReplaceAll(string(text), "\r", ""), "\n==== ")
	for _, part := range strings.Split(rest, "\n==== ") {
		_, part, _ = strings.Cut(part, "\n")
		for _, src := range strings.Split(part, "\n--\n") {
			for _, killable := range []bool{false, true} {
				if err := compareCompilers(self, []selfFile{{"", world + "\n" + src}}, killable); err != nil {
					t.Errorf("%s: %v", src, err)
				}
			}
			if _, warnings, _, _ := compileSelf(self, []selfFile{{"", world + "\n" + src}}, false); len(warnings) > 0 {
				t.Errorf("%s: %q", src, warnings)
			}
		}
	}
}

func TestGPUMistakes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`ritual f() { @gpu tell(1); }`, "1:14: inside of a block, only a chant can have an @: @gpu chant (immortal i := range(n)) { }"},
		{`@gpu ritual f() { }`, "1:1: no enchantment or ward is named 'gpu'"},
		{`@gpu tell(1);`, "only a ritual or an archetype can be enchanted or warded"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
	// A chant can also be marked if there is an enchantment with that name.
	if got := run(t, `enchantment gpu { tell("hi"); give unleash(); } @gpu ritual f(): number { give 1; } mortal n = 0; @gpu chant (immortal i := range(3)) n += i; tell(f(), n);`, ""); got != "hi\n1 3" {
		t.Error(got)
	}
}

// An editor shows the warnings also while there is a mistake somewhere else.
func TestGPUStudy(t *testing.T) {
	s := Examine("", particles+"@gpu chant (immortal p of all) {\n  tell(p.mass);\n  p.mass = 1;\n}\nnowhere();", nil)
	if len(s.Mistakes) != 1 || len(s.Warnings) != 1 || s.Warnings[0].Relic || !strings.HasPrefix(s.Warnings[0].Error(), "9:3: tell()") {
		t.Error(s.Mistakes, s.Warnings)
	}
	src := particles + "@g"
	for _, end := range []string{" chant (immortal p of all) { }", ""} {
		if offers := Complete("", src+end, len(src), nil); !slices.ContainsFunc(offers, func(o Offer) bool { return o.Name == "gpu" }) {
			t.Error("gpu is not offered:", offers)
		}
	}
}
