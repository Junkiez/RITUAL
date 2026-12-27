package compiler

import (
	"os"
	"strings"
	"testing"
)

const particle = `archetype Particle { mass: number, pos: float3, uv: float2, vel: float3, name: words }
ritual particle(n): Particle { give evoke Particle { mass: n, pos: float3(n, 2, 3), uv: [5, 6], vel: float3(0.5), name: "p" }; }
`

func TestSmallVectors(t *testing.T) {
	expect(t, particle, []struct{ src, want string }{
		// Values.
		{`immortal v = float3(1, 2.5, -3); tell(v); tell("" + v); tell([v, v]); tell(v.x, v.y, v.z, v.zyx, v.rg, v.xxxx);`, "1,2.5,-3\n1,2.5,-3\n1,2.5,-3,1,2.5,-3\n1 2.5 -3 -3,2.5,1 1,2.5 1,1,1,1"},
		{`mortal a = float3(1); mortal b = a; b.x = 9; b.y += 2; b.z--; tell(a, b, b.x++, ++b.x, b.x -= 0.5);`, "1,1,1 9,3,0 9 11 10.5"},
		{`tell(float4(float2(1, 2), float2(3, 4)), float4(0, float3(1, 2, 3)), float4(float3(1, 2, 3), 4), float4(1, float2(2, 3), 4), float2(7));`, "1,2,3,4 0,1,2,3 1,2,3,4 1,2,3,4 7,7"},
		{`immortal a = float2(1, 2); tell(a + 1, 1 - a, a * a, 2 / a, a / 2, -a, a + [3, 4], [3, 4] - a);`, "2,3 0,-1 1,4 2,1 0.5,1 -1,-2 4,6 2,2"},
		{`immortal a = float3(0.1, 0.2, 0.3); tell(a * 3, a.x, a.x * 2, a @ a, a @ [1, 0, 0]);`, "0.3,0.6,0.90000004 0.1 0.2 0.14000002 0.1"},
		{`tell(float3(1, 2, 3) === float3(1, 2, 3), float2(1, 2) === float2(1, 3), float2(1, 2) !== float2(1, 3), float2(0 / 0) === float2(0 / 0), (float2(1, 0) / 0) === float2(1 / 0, 0 / 0));`, "true false true false false"},
		{`immortal a = float3(1, 0, 0) / float3(0, 1, 1); tell(a.yz === float2(0), a * 0);`, "true NaN,0,0"},

		// In archetypes and arrays.
		{`immortal p = particle(1); p.pos += p.vel * 2; p.uv.y = 7; p.vel.z *= 4; p.pos.x++; tell(p.mass, p.pos, p.uv, p.vel, p.name);`, "1 3,3,4 5,7 0.5,0.5,2 p"},
		{`tell(particle(1));`, "mass = 1\npos = [1, 2, 3]\nuv = [5, 6]\nvel = [0.5, 0.5, 0.5]\nname = \"p\""},
		{"tell(`${particle(1)}`);", "Particle\nmass = 1\npos = [1, 2, 3]\nuv = [5, 6]\nvel = [0.5, 0.5, 0.5]\nname = \"p\""},
		{`immortal list: float3[] = [[1, 2, 3]]; list.push(float3(4)); list[2] = list[0] * 2; list[0].y = 9; list[1].x += 1; tell(list[1].x--, list, list.length, list.pop(), list);`, "5 1,9,3,4,4,4,2,4,6 3 2,4,6 1,9,3,4,4,4"},
		{`immortal list = [float2(1, 2), float2(3, 4)]; list.push(list[0]); tell(list, list.indexOf(float2(3, 4)), list.map(v => v * 2), list.filter(v => v.x > 1), list.reduce((a, b) => a + b, float2(0)), list.slice(1, 2));`, "1,2,3,4,1,2 1 2,4,6,8,2,4 3,4 5,8 3,4"},
		{`immortal list = range(5).map(i => float3(i, 0, 1)); mortal sum = float3(0); chant (immortal i, v := list) sum += v * i; tell(sum);`, "30,0,10"},
		{`immortal d: tome<words, float3> = {}; d["a"] = float3(1, 2, 3); d["a"] += 1; tell(d["a"], d.get("b", float3(0)), d);`, "2,3,4 0,0,0 { \"a\": [2, 3, 4] }"},
		{`immortal a = particle(1); immortal b = mirror(a); b.pos.x = 7; immortal l = [float3(1)]; immortal m = mirror(l); m[0].x = 2; tell(a.pos, b.pos, b.name, l, m);`, "1,2,3 7,2,3 p 1,1,1 2,1,1"},
		{`mortal at = 0; ritual next(): number { give at++; } immortal l = [float2(0), float2(0)]; l[next()].x += 5; tell(l, at);`, "5,0,0,0 1"},
		{`immortal l = [float2(0)]; ritual grow(): number { chant (mortal i = 0; i < 9; i++) l.push(float2(1)); give 3; } l[0].y = grow(); tell(l[0], l.length);`, "0,3 10"},

		// Rituals.
		{`ritual swap(v: float2): float2 { give v.yx; } ritual late(a: float3, n, b: float3): float3 { slumber(1); give a * n + b; } tell(swap(float2(1, 2)), late(float3(1), 2, float3(3)));`, "2,1 5,5,5"},
		{`ritual late(n): float3 { mortal v = float3(n); chant (mortal i = 0; i < 3; i++) { slumber(1); v.x += i; v = v + float3(0, 0, 1); } give v; }
			coven { immortal a = late(1); immortal b = late(2); }
			tell(a, b); immortal all = coven { late(3); late(4) }; tell(all); tell(late(5).x);`, "4,1,4 5,2,5\n6,3,6,7,4,7\n8"},
		{`ritual twice<T>(x: T): T { give x + x; } tell(twice(float3(1, 2, 3)), twice(float2(1)), twice(4));`, "2,4,6 2,2 8"},
		{`ritual bad(v: float2): float2 falters words { ask (v.x < 0) falter "no"; give v; } tell(bad(float2(1)) salvage float2(9), bad(float2(-1)) salvage float2(9));`, "1,1 9,9"},
		{`mortal v = float3(0); curse (v.y > 1) tell("high", v); v.y = 1; v.y++; v += 1; v.y = 0; v = float3(5);`, "high 0,2,0\nhigh 5,5,5"},
		{`immortal p = particle(1); curse (p.pos.x > 5) tell("far", p.pos); p.pos.x = 6; p.pos = p.pos + 1;`, "far 6,2,3"},
		{`archetype A { v: float3, n: number } archetype B { v: float3, w: float4 } spirit S { A, B }; immortal s: S[] = [evoke A { v: float3(1), n: 2 }, evoke B { v: float3(3), w: float4(4) }];
			chant (immortal x of s) { x.v.x += 1; tell(x.v, x); }`, "2,1,1 A { v: [2, 1, 1], n: 2 }\n4,3,3 B { v: [4, 3, 3], w: [4, 4, 4, 4] }"},
		{`sigil *(p: Particle, k: float3): float3 { give p.pos * k; } tell(particle(2) * float3(1, 2, 3));`, "2,4,9"},

		// Formats.
		{`immortal p: Particle = reveal(json, imprint(json, particle(0.1))) salvage (why) { doom why; }; tell(imprint(json, p), imprint(json, [float2(1, 2)]));`, `{"mass":0.1,"pos":[0.1,2,3],"uv":[5,6],"vel":[0.5,0.5,0.5],"name":"p"} [[1,2]]`},
		{`immortal p: Particle = reveal(toml, imprint(toml, particle(3))) salvage (why) { doom why; }; tell(p.pos, p.name);`, "3,2,3 p"},
		{`immortal v: float2[] = reveal(json, "[[1,2],[3]]") salvage (why) { doom why; }; tell(v);`, "Doom: [1]: a float2 has 2 numbers, got 1"},

		// The ready-made rituals.
		{`tell(dot(float3(1, 2, 3), float3(4, 5, 6)), length(float2(3, 4)), distance(float2(0), float2(3, 4)), normalize(float3(0, 5, 0)), cross(float3(1, 0, 0), float3(0, 1, 0)), mix(float2(0), float2(10), 0.5), reflect(float2(1, -1), float2(0, 1)));`, "32 5 5 0,1,0 0,0,1 5,5 1,1"},
	})
}

func TestSmallMatrices(t *testing.T) {
	expect(t, "", []struct{ src, want string }{
		{`immortal m: float4x4 = [[1, 2, 3, 4], [5, 6, 7, 8], [9, 10, 11, 12], [13, 14, 15, 16]]; tell(m[1, 2], m.row(2), m @ float4(1, 0, 0, 1), float4(1, 0, 0, 1) @ m, sum((m @ m).copy()), transpose(m).row(0));`, "7 9,10,11,12 5,13,21,29 14,16,18,20 4944 1,5,9,13"},
		{`immortal m = float4x4(float4(1), float4(2), float4(3), float4(4)); tell((m + m * 2 - m / 2)[3, 3], (2 * m)[0, 0], (-m)[1, 1], (1 - m)[2, 0]);`, "10 2 -2 -2"},
		{`mortal m = scaling(float3(2)); immortal before = m; m *= 2; m = translation(float3(1, 2, 3)) @ m; tell(before[0, 0], m @ float4(1, 1, 1, 1)); tell(m);`, "2 6,8,10,2\n4,0,0,2\n0,4,0,4\n0,0,4,6\n0,0,0,2"},
		{`immortal a = float[4, 4] + 1; immortal m = float4x4(a); a[0, 0] = 5; immortal b = m.copy(); b[0, 0] = 7; tell(m[0, 0], b[0, 0]); tell(float4x4(float[3, 4])[0, 0]);`, "1 7\nDoom: a float4x4 needs a matrix with 4 rows and 4 columns"},
		{`immortal v = rotation(float3(0, 0, 2), Math.PI / 2) @ float4(1, 0, 0, 0); tell(Math.round(v.x), Math.round(v.y)); immortal c = lookAt(float3(0, 0, 5), float3(0), float3(0, 1, 0)) @ float4(1, 2, 0, 1); tell(c); immortal p = perspective(Math.PI / 2, 2, 1, 3); immortal a = p @ float4(0, 0, -1, 1); immortal b = p @ float4(4, 2, -3, 1); tell(a.z / a.w, b.z / b.w, Math.round(b.x), b.w);`, "0 1\n1,2,-5,1\n0 1 2 3"},
		{`archetype View { m: float4x4, n: number } immortal v: View = reveal(json, imprint(json, evoke View { m: scaling(float3(1, 2, 3)), n: 1 })) salvage (why) { doom why; }; tell(imprint(json, v)); immortal bad: float4x4 = reveal(json, "[[1]]") salvage (why) { doom why; };`, "{\"m\":[[1,0,0,0],[0,2,0,0],[0,0,3,0],[0,0,0,1]],\"n\":1}\nDoom: a float4x4 has 4 rows with 4 numbers each"},
		{`immortal m = scaling(float3(1)); tell(m[4, 0]);`, "RangeError: index 4 is beyond the end (length 4)"},
	})
}

func TestSmallVectorMistakes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`tell(float3(1, 2));`, "a float3 has 3 numbers, got 2"},
		{`immortal v: float2 = [1, 2, 3];`, "a float2 has 2 numbers, got 3"},
		{`immortal v: float3 = 1;`, "expected float3, got number"},
		{`tell(float3(1) + float2(1));`, "operator '+' cannot be applied to float3 and float2"},
		{`tell(float3(1) < float3(2));`, "cannot compare float3 with float3"},
		{`tell(float3(1) === float2(2));`, "cannot compare float3 with float2"},
		{`immortal v = float3(1); v.x = 2;`, "cannot change 'v': it is immortal"},
		{`mortal v = float2(1); tell(v.z);`, "float2 has no 'z', only x and y, or several of them, such as xy"},
		{`mortal v = float2(1); tell(v.xg);`, "float2 has no 'xg'"},
		{`mortal v = float2(1); v.xy = v;`, "'xy' cannot be changed, only one of them at a time"},
		{`ritual f(): float2 { give float2(1); } f().x = 2;`, "this float2 has no place where a change would stay"},
		{`immortal d: tome<words, float2> = {}; d["a"].x = 1;`, "this is a copy of what the tome has"},
		{`mortal v: float3;`, "mortal 'v' needs a value"},
		{`mortal v: float3? = void;`, "float3? does not work"},
		{`ask (float3(1)) tell(1);`, "float3 is neither yes nor no"},
		{`mortal v = float3(1); tell(v[0]);`, "the numbers of a float3 have names"},
		{`mortal m = float4x4(float[4, 4]); m[0, 0] = 1;`, "a float4x4 is a value, like a number"},
		{`mortal m = float4x4(float[4, 4]); tell(m * m);`, "to multiply matrices, use @"},
		{`mortal m = float4x4(float[4, 4]); tell(m @ float3(1));`, "a float4x4 needs a float4: use float4(v, 1)"},
		{`mortal m = float4x4(float[4, 4]); tell(m + float[4, 4]);`, "becomes a matrix with copy()"},
		{`immortal m: float4x4 = [[1, 2]];`, "a float4x4 has 4 rows with 4 numbers each, not 1 with 2"},
		{`tell(float4x4(1));`, "expected float[,], got number"},
		{`archetype float3 { x: number }`, "an archetype cannot be named 'float3'"},
		{`ritual f() falters float2 { falter float2(1); }`, "a float2 cannot be the reason of a falter"},
		{`tell(exp(float3(1)));`, "for small vectors, there are abs, sqrt, floor, round, min, max and clamp"},
		{`tell(max(float3(1), float2(1)));`, "expected float3, got float2"},
		{`tell(clamp(float3(1), 2));`, "clamp(v, low, high), with numbers or vectors"},
		{`tell(abs(float3(1), 2));`, "is used like this: abs(v)"},
		{`mortal m = scaling(float3(1)); descend(m, m, 1);`, "a float4x4 is a value, like a number"},
		{`archetype A { m: float3, v: number } archetype B { m: number, v: number } spirit S { A, B }; ritual f(s: S): number { give s.v; }`, "has to be at the same place in all of them, but what comes before it takes more room"},
	} {
		if _, err := Compile(tt.src); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s\ngot  %v\nwant %s", tt.src, err, tt.want)
		}
	}
}

func TestSmallVectorInterop(t *testing.T) {
	for _, tt := range []struct{ src, expr, want string }{
		{`reveal ritual f(a: float3, n, b: float2): float3 { give a * n + float3(b, 1); }`, `[x.f([1, 2, 3], 2, new Float32Array([4, 5])), x.f([0.1, 0, 0], 1, [0, 0])[0] === Math.fround(0.1)]`, `[[6,9,7],true]`},
		{particle + `reveal ritual move(p: Particle, by: float3): Particle { p.pos += by; give p; }`, `x.move({ mass: 1, pos: [1, 2, 3], uv: [4, 5], vel: [6, 7, 8], name: "é" }, [1, 1, 1])`, `{"mass":1,"pos":[2,3,4],"uv":[4,5],"vel":[6,7,8],"name":"é"}`},
		{`reveal ritual f(list: float3[]): float3[] { list.push(float3(1)); give list; }`, `x.f([[1, 2, 3]])`, `[[1,2,3],[1,1,1]]`},
		{`reveal ritual f(v: float3) {}`, `x.f([1, 2])`, `TypeError: a float3 has 3 numbers, got 2`},
		{`reveal ritual f(m: float4x4): float4 { give m.row(3); }`, `[x.f([[1, 2, 3, 4], [1, 2, 3, 4], [1, 2, 3, 4], [5, 6, 7, 8]]), (() => { try { x.f([[1]]) } catch (e) { return e.message } })()]`, `[[5,6,7,8],"a float4x4 has 4 rows with 4 numbers each"]`},
		{`reveal ritual f(v: float3): float3 { slumber(1); give v + 1; }`, `x.f([1, 2, 3])`, `[2,3,4]`},
	} {
		if got := run(t, tt.src, tt.expr); got != tt.want {
			t.Errorf("%s\n%s\ngot  %s\nwant %s", tt.src, tt.expr, got, tt.want)
		}
	}
}

// Memory that loops free, and small vectors next to what moves.
func TestSmallVectorRegions(t *testing.T) {
	got := sameWithRegions(t, `archetype Box { a: float3, m: matrix, b: float4x4, l: float3[], s: words }
		immortal x = evoke Box { a: float3(1), m: matrix[2, 2], b: scaling(float3(1)), l: [], s: "" };
		mortal view = scaling(float3(1)); mortal path: float3[] = [];
		chant (mortal i = 0; i < 50; i++) {
			immortal t = translation(float3(i, 1, 0));
			view = i % 10 === 0 ? t : view @ t;
			x.b = t @ x.b; x.m = x.m + 1; x.a += 0.5; x.l.push(x.a); x.s = "" + i;
			path = path.map(v => v + 1); path.push(float3(i));
		}
		tell(view); tell(x.b); tell(x.m); tell(x.a, x.l.length, x.l[49], x.s, path[0], path[49]);`)
	want := "1,0,0,445\n0,1,0,10\n0,0,1,0\n0,0,0,1\n1,0,0,1225\n0,1,0,50\n0,0,1,0\n0,0,0,1\n50,50\n50,50\n26,26,26 50 26,26,26 49 49,49,49 49,49,49"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// Gradients are compared with what a tiny change of each number does.
func TestSmallVectorGradients(t *testing.T) {
	const m4 = `immortal m4: float4x4 = [[1, 2, 0.5, 1], [0, 1.5, 2, 1], [3, 1, 1, 0], [0.5, 0, 1, 2]]; `
	for _, body := range []string{
		`give v.x * 2 + v.y * v.z;`,
		`give dot(v, v);`,
		`immortal a = v * 2 - v / 3 + v * v; give a.x + a.y * a.z;`,
		`immortal a = 1 / v; immortal b = 3 - a; immortal c = -b; give c @ float3(1, 2, 3);`,
		`give v / float3(2, 3, 4) @ v.zxy;`,
		`give (v * v.y).zyx @ float3(1, 2, 3);`,
		`mortal a = v; a.x = a.y * 2; a.z += a.x; a.y++; a -= v; give a @ a;`,
		`give length(v) + distance(v, float3(1)) + normalize(v).x;`,
		`give cross(v, float3(1, 2, 3)).y + mix(v, v * v, 0.3).z + reflect(v, float3(0, 1, 0)).y;`,
		`immortal a = m4 @ float4(v, 1); immortal b = float4(v.xy, v.yz) @ m4; give a @ b;`,
		`give (rotation(float3(0, 1, 0), v.x) @ float4(v, 1)).x;`,
		`immortal m = float4x4(float4(v, 1), float4(1, v), float4(v.x), float4(0)); give (m @ m)[0, 1] + (m * v.y).row(1).z + sum((transpose(m) + 1).copy());`,
		`mortal a = float3(0); chant (mortal i = 0; i < 4; i++) { a = a * 0.5 + v * i; ask (a.x > 2) a = a.yzx; } give a.x + a.y * 2;`,
		`ritual inner(a: float3, k, b: float3): float3 { give a * k + b; } `, // see below
		`immortal p = evoke P { a: v, n: v.x, b: v.xy }; p.a += p.a * p.n; p.b.y = p.a.z; p.a.x *= 2; p.a.y++; give p.a @ p.a + p.b.y;`,
		`give v.x > 1 ? (v * v).x : (v.y > 0 ? v : -v).z;`,
		`give gradientless(v) + v.x;`,
		`immortal w = v.x > 0 ? v : v * 2; give [1, 2, 3].reduce((s, i) => s + w * i, float3(0)) @ v;`,
	} {
		head := `archetype P { a: float3, n: number, b: float2 } ` + m4 + `ritual gradientless(v: float3): number { give Math.floor(v.x) * 0; } `
		if strings.HasPrefix(body, "ritual inner") {
			head += body
			body = `give inner(v * 2, v.y, v.zzz) @ inner(v, 3, v);`
		}
		src := head + `ritual f(v: float3): number { ` + body + ` }
			immortal at = float3(1.25, 0.75, 2.5); immortal g = gradient(f(at)); immortal h = 1 / 128;
			ritual near(name: words, a, b) { ask (Math.abs(a - b) > 0.02 * (1 + Math.abs(b))) tell(name, a, "instead of", b); }
			near("x", g.x, (f(at + float3(h, 0, 0)) - f(at - float3(h, 0, 0))) / (2 * h));
			near("y", g.y, (f(at + float3(0, h, 0)) - f(at - float3(0, h, 0))) / (2 * h));
			near("z", g.z, (f(at + float3(0, 0, h)) - f(at - float3(0, 0, h))) / (2 * h));
			tell("done");`
		if got := sameWithRegions(t, src); got != "done" {
			t.Errorf("%s\n%s", body, got)
		}
	}
	expect(t, `archetype Ball { name: words, pos: float3, pull: float, uv: float2, path: float3[], w: vector, n: number }
		ritual ball(): Ball { give evoke Ball { name: "b", pos: float3(1, 2, 3), pull: 2, uv: float2(4, 5), path: [float3(1), float3(2, 0, 1)], w: [1, 2], n: 1 }; }
		ritual loss(b: Ball): number { mortal s = b.pos @ b.pos * b.pull + b.uv.y * b.uv.x + sum(b.w * b.w); chant (immortal i, p := b.path) s += p @ p * (i + 1); give s + b.path[1].z; }
		`, []struct{ src, want string }{
		{`immortal g = gradient(loss(ball())); tell(g.pos, g.pull, g.uv, g.path, g.w, g.n);`, "4,8,12 14 5,4 2,2,2,8,0,5 2,4 1"},
		{`mortal kept = 0; immortal b = ball(); immortal g = gradient(kept = loss(b)); descend(b, g, 0.1); tell(kept, loss(b) < kept, b.pos, b.path, b.uv);`, "67 true 0.6,1.2,1.8 0.8,0.8,0.8,1.2,0,0.5 3.5,4.6"},
		{`immortal b = ball(); immortal m = zeros(b); immortal v = zeros(b); chant (mortal i = 1; i <= 400; i++) adam(b, gradient(loss(b)), m, v, i, 0.05); tell(m.path.length, Math.abs(b.path[0].x) < 0.01, Math.abs(b.path[1].x) < 0.01);`, "2 true true"},
		{`immortal b = ball(); immortal g = transmute(b, (w) => w * 2); tell(b.pos, b.path, b.uv, condense(b, (s, w) => s + w, 0));`, "2,4,6 2,2,2,4,0,2 8,10 52"},
		{`ritual f(b: Ball): number { b.path[0] = b.pos; give b.path[0].x; } tell(gradient(f(ball())).pos, gradient(f(ball())).path);`, "1,0,0 0,0,0,0,0,0"},
		{`ritual f(b: Ball): number { immortal a = range(3).map(i => float3(0)); a[1] = b.pos * 2; a[2] = a[1] * b.pos; a[1].y = b.pos.x; a[2].x *= 3; a[1].z++; a[0] = b.path[1]; a[0] = float3(1); give a[0].x + a[1] @ float3(1, 2, 3) + a[2].x + a[2].y; } tell(gradient(f(ball())).pos);`, "16,8,6"},
		{`ritual f(b: Ball): number { immortal a = range(2).map(i => float3(0)); a[0] = b.pos; a[2] = b.pos; give a[0].x; } tell(gradient(f(ball())).pos);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before; make a new one instead"},
		{`ritual f(b: Ball): number { b.path[0].x = 5; give b.path[0].x; } tell(gradient(f(ball())).pos);`, "0,0,0"},
		{`ritual f(b: Ball): number { b.path.fill(float3(1)); give b.path[0].x; } tell(gradient(f(ball())).pos);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before; make a new one instead"},
		{`ritual f(b: Ball): number { immortal a = [1, 2]; a.fill(b.pos.x); give a[0]; } tell(gradient(f(ball())).pos);`, "Doom: a gradient can only follow a number into an element of an array of floats, not into another array, a top-level variable, a setting or a summoned ritual"},
		{`ritual f(b: Ball): number { b.path.push(float3(1)); give b.path[0].x; } tell(gradient(f(ball())).pos);`, "Doom: a gradient cannot follow a change of a vector or matrix that was used before; make a new one instead"},
		{`ritual f(v: float2, m: float4x4): number { give v.x * m[0, 0] + (m @ float4(v, v)).y; } tell(gradient(f(float2(1, 2), scaling(float3(3)))));`, "3,3"},
		{`mortal v = float3(1); descend(v, v, 1);`, "a float3 is a value, like a number: write v = v - g * rate"},
		{`ritual f(b: Ball): number { give sum(matrix(b.path)); } tell(gradient(f(ball())).pos);`, "Doom: a gradient cannot go through a conversion"},
	})
}

func TestLaneFunctions(t *testing.T) {
	expect(t, "", []struct{ src, want string }{
		{`immortal a = [1, 2, 3]; a.fill(7); immortal b = [float3(1), float3(2)]; b.fill([1, 2, 3]); immortal c = [float2(1), float2(2), float2(3)]; c.fill(float2(4, 5)); tell(a, b[1], c[2], c.length); immortal d: float3[] = []; d.fill(float3(1)); tell(d.length);`, "7,7,7 1,2,3 4,5 3\n0"},
		{`immortal v = float3(-1.5, 2.25, 0.5); tell(abs(v), sqrt(abs(v) * 4).y, floor(v), round(v));`, "1.5,2.25,0.5 3 -2,2,0 -1,2,1"},
		{`immortal v = float3(-1.5, 2.25, 0.5); tell(max(v, 0), min(v, float3(1, 2, -3)), max(1, v), clamp(v, -1, 1), clamp(v, float3(0), float3(1, 5, 0.25)));`, "0,2.25,0.5 -1.5,2,-3 1,2.25,1 -1,1,0.5 0,2.25,0.25"},
		{`tell(max(float2(1, 5)), min(float3(3, 1, 2)), max(float4(-4, -3, -2, -1)), max(float2(NaN, 1)), min(float2(7, 8).yx));`, "5 1 -1 NaN 7"},
		{`tell(max([1, 5, 2]), max([[1, 5], [7, 2]], 1), clamp([1, 5, 2], 2, 3), max(float[2] + 1));`, "5 5,7 2,3,2 1"},
		{`immortal m = matrix([float3(1, 2, 3), float3(4, 5, 6)]); tell(m.rows, m.columns, m.row(0), m.row(1)); tell(matrix([float2(1, 2)]), matrix([float4(1, 2, 3, 4)])); immortal none: float3[] = []; tell(matrix(none).rows);`, "2 3 1,2,3 4,5,6\n1,2 1,2,3,4\n0"},
		{`immortal m = translation(float3(1, 2, 3)) @ rotation(float3(1, 2, 0), 0.7) @ scaling(float3(2, 3, 0.5)) @ perspective(1, 1.5, 0.1, 10);
			immortal one = inverse(m) @ m; tell(range(4).every(i => range(4).every(j => Math.abs(one[i, j] - (i === j ? 1 : 0)) < 0.0001)), inverse(scaling(float3(2, 4, 8))).row(2)); inverse(scaling(float3(1, 0, 1)));`,
			"true 0,0,0.125,0\nDoom: this float4x4 has no inverse: it makes everything flat"},
	})
	expect(t, `archetype S { v: float3, uv: float2[], m: float4x4, all: float4x4[], n: number }
			ritual back(f: byte[]): S falters words { give reveal(safetensors, f); }
			archetype P { v: vector, uv: matrix, m: matrix } ritual plain(f: byte[]): P falters words { give reveal(safetensors, f); }
			archetype Q { v: vector, uv: matrix, m: matrix, all: matrix[], n: number } ritual odd(f: byte[]): S falters words { give reveal(safetensors, f); }
			immortal s = evoke S { v: [1, 2, 3], uv: [float2(1, 2), float2(3, 4)], m: scaling(float3(5)), all: [translation(float3(1, 2, 3))], n: 7 };
			immortal file = imprint(safetensors, s);`, []struct{ src, want string }{
		{`immortal b = back(file) salvage (why) { doom why; }; tell(b.v, b.uv, b.m[2, 2], b.all[0].row(1), b.n);`, "1,2,3 1,2,3,4 5 0,1,0,2 7"},
		{`immortal b = plain(file) salvage (why) { doom why; }; tell(b.v, b.uv.rows, b.uv.row(1), b.m.row(1));`, "1,2,3 2 3,4 0,5,0,0"},
		{`tell((odd(imprint(safetensors, evoke Q { v: float[4], uv: float[1, 2], m: float[4, 4], all: [], n: 1 })) salvage (why) { doom why; }).n);`, "Doom: 'v' has the shape [4], which does not fit float3"},
		{`tell((odd(imprint(safetensors, evoke Q { v: float[3], uv: float[1, 3], m: float[4, 4], all: [], n: 1 })) salvage (why) { doom why; }).n);`, "Doom: 'uv' has the shape [1, 3], which does not fit float2[]"},
		{`tell((odd(imprint(safetensors, evoke Q { v: float[3], uv: float[0, 2], m: float[3, 4], all: [], n: 1 })) salvage (why) { doom why; }).n);`, "Doom: 'm' has the shape [3, 4], which does not fit float4x4"},
	})
}

func TestLearningMatrix(t *testing.T) {
	expect(t, `archetype Net { m: float4x4, more: float4x4[], same: float4x4 }
		immortal start = scaling(float3(1, 2, 3));
		ritual net(): Net { give evoke Net { m: start, more: [start], same: start }; }
		ritual loss(n: Net): number { immortal v = float4(1, 2, 3, 1); immortal a = n.m @ v; immortal b = n.more[0] @ v; give a @ a + 2 * (b @ b) + n.same[1, 1]; }
		`, []struct{ src, want string }{
		{`immortal n = net(); immortal g = gradient(loss(n)); tell(g.m.row(1), g.more[0].row(1), g.same.row(1), start.row(1));`, "8,16,24,8 16,32,48,16 0,1,0,0 0,2,0,0"},
		{`immortal n = net(); immortal kept = n.m; descend(n, gradient(loss(n)), 0.01); tell(n.m.row(1), n.more[0].row(1), n.same.row(1), kept.row(1), start.row(1));`, "-0.08,1.84,-0.24,-0.08 -0.16,1.6800001,-0.48,-0.16 0,1.99,0,0 0,2,0,0 0,2,0,0"},
		{`ritual f(m: float4x4, other: float4x4): number { give (m @ other)[0, 0]; } immortal g = gradient(f(start, start)); tell(g.row(0), g.row(1));`, "1,0,0,0 0,0,0,0"},
		{`archetype A { m: float4x4 } ritual far(a: A): number { immortal d = (a.m - rotation(float3(0, 1, 0), 1)).copy(); give sum(d * d); }
			immortal a = evoke A { m: scaling(float3(1)) }; immortal p = zeros(a); immortal q = zeros(a);
			chant (mortal i = 1; i <= 500; i++) { adam(a, gradient(far(a)), p, q, i, 0.02); immortal waste = float[1000]; }
			tell(far(a) < 0.0001, scaling(float3(1)).row(0));`, "true 1,0,0,0"},
		{`immortal n = net(); immortal g = gradient(loss(n)); tell(clip(g, 1) > 1, Math.abs(condense(g, (s, x) => s + x * x, 0) - 1) < 0.0001); immortal d = transmute(net(), x => x * 2); tell(d.m.row(1), d.more[0].row(2), start.row(1));`, "true true\n0,4,0,0 0,0,6,0 0,2,0,0"},
	})
}

// The example has to stay calm: a mistake in the vectors or in a loop makes liquids explode.
func TestLiquid(t *testing.T) {
	src, err := os.ReadFile("../examples/liquid/liquid.rit")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, string(src), []struct{ src, want string }{
		{`pour(1200); flow(8); immortal still = state(); chant (immortal _ := range(5)) stir(0, -0.4, 30, 10); immortal stirred = state();
			tell(still[0] < 3, still[1] < 1.2, still[2] > 0.7 && still[2] < 1.3, stirred[0] > still[0] + 5, picture().place.rows, picture().speed.length);`, "true true true true 1200 1200"},
		{`immortal p = float4(3, 2, 4, 1); immortal c = look(0.7, 0.2, 1.5).seen; immortal q = inverse(c) @ (c @ p); tell(distance(q, p) < 0.001);`, "true"},
	})
}

// Nothing may get lost, and the materials must neither mix nor stop.
func TestSuspension(t *testing.T) {
	src, err := os.ReadFile("../examples/suspension/suspension.rit")
	if err != nil {
		t.Fatal(err)
	}
	expect(t, string(src), []struct{ src, want string }{
		{`pour(5); chant (immortal i := range(60)) { ask (i === 30) stir(100, 80, 3, 1); flow(0.025, 13); }
			immortal s = state(); immortal m = materials();
			tell(s[0] > 0.95 && s[1] < 1.05, s[2] > 1 && s[2] < 300, min(m) >= 0 && max(m) <= 1, sum(m * (1 - m)) / sum(m) < 0.4, m.rows === cells, motion().up.length);`,
			"true true true true true 38400"},
	})
}

func TestCounters(t *testing.T) {
	expect(t, "", []struct{ src, want string }{
		{`immortal a = [1, 2, 3]; mortal s = 0; chant (mortal i = 0; i < a.length; i++) s += a[i] * i; chant (mortal i = 2; i >= 0; i--) s += a[i]; chant (mortal i = 1; i < 3; i += 2) s += a[i - 1] + a[i + 1]; tell(s);`, "18"},
		{`immortal a: number[] = []; chant (mortal i = 0; i < 5; i++) a[i] = i * i; chant (mortal i = 1; i < 5; i++) a[i] += a[i - 1]; tell(a);`, "0,1,5,14,30"},
		{`immortal a = [1, 2, 3]; chant (mortal i = 0; i < 4; i++) tell(a[i]);`, "1\n2\n3\nRangeError: index 3 is beyond the end (length 3)"},
		{`immortal a = [1, 2, 3]; chant (mortal i = 0; i < 4; i++) tell(a[i - 1]);`, "RangeError: index -1 is beyond the end (length 3)"},
		{`immortal a = [1, 2, 3]; chant (mortal i = 0.5; i < 4; i++) tell(a[i]);`, "RangeError: index 0.5 is beyond the end (length 3)"},
		{`immortal a = [1, 2, 3]; chant (mortal i = 0; i < 3; i++) { ask (i === 1) i = 1.5; tell(a[i]); }`, "1\nRangeError: index 1.5 is beyond the end (length 3)"},
		{`immortal a = [[1, 2], [3, 4]]; mortal s = 0; chant (mortal i = 0; i < 2; i++) chant (mortal j = 0; j < 2; j++) { immortal k = i; s = s * 10 + a[k][j]; a[k][j]++; } tell(s, a[1][1]);`, "1234 5"},
		{`immortal wide = 3; immortal two = wide * 2 - 1 + 1; immortal a = range(9); mortal s = 0; chant (mortal i = 3; i < 6; i++) s = s * 100 + a[i - wide] * 10 + a[i + wide]; chant (mortal i = 0; i < 3; i++) s += a[i + two]; tell(s);`, "61749"},
		{`immortal wide = 3; immortal a = range(9); chant (mortal i = 5; i < 9; i++) tell(a[i + wide]);`, "8\nRangeError: index 9 is beyond the end (length 9)"},
		{`mortal wide = 3; immortal half = 0.5; immortal a = range(9); chant (mortal i = 5; i < 7; i++) { tell(a[i - wide]); wide++; } tell(a[1 + half]);`, "2\n2\nRangeError: index 1.5 is beyond the end (length 9)"},
		{`tell(range(3).map(i => [7, 8, 9][i]), range(1, 3).map(i => [7, 8, 9][i]));`, "7,8,9 8,9"},
		{`immortal a = range(6); chant (immortal i := range(5, -1, -2)) a[i] = 0; tell(a);`, "0,0,2,0,4,0"},
	})
}
