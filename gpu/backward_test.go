//go:build windows || !cgo

package gpu

import (
	"strings"
	"testing"
)

// Gradients through chants with @gpu: the card has to give the same as the processor, on the
// way there and back. Those that it cannot do have to stay on the processor as a whole.
func TestBackward(t *testing.T) {
	c := open(t)
	const world = `
archetype Net { w: float[], m: float[,], v: float3[], k: float, at: float3, two: float2[], four: float4[], turn: float4x4 }
archetype Spot { at: float3, size: float, many: number }
archetype Ray { from: float3, to: float3, far: number }
glyph Kind { Water, Oil }
immortal N = 700;
immortal xs = float[N]; immortal kinds: int[] = range(N).map(i => i % 3); immortal places: float3[] = range(N).map(i => float3(i / N, 1 - i / N, 0.5));
chant (immortal i := range(N)) xs[i] = Math.sin(i) + i / N;
immortal net = evoke Net { w: float[8], m: float[4, 5], v: range(6).map(i => float3(i / 5, 0.3, 1 - i / 7)), k: 0.7, at: float3(0.2, 0.4, -0.3),
  two: range(4).map(i => float2(i, 1)), four: range(4).map(i => float4(i, 1, 2, 0.5)), turn: rotation(float3(0, 1, 0), 0.5) };
chant (immortal i := range(8)) net.w[i] = 0.3 + i / 10;
chant (immortal i := range(20)) net.m[i / 5 | 0, i % 5] = Math.cos(i);
ritual soft(x): number { ask (x > 2) give x * 0.1 + 1.8; ask (x < -2) give 0; give x; }
ritual ray(p: float3, q: float3): Ray { give evoke Ray { from: p, to: q * 2, far: distance(p, q) }; }
ritual shown(m: float4x4, p: float3): float3 { immortal q = m @ float4(p, 1); give q.xyz / (q.w + m[3, 3]); }
ritual turnedBy(m: float4x4, by: float): float4x4 { ask (by > 100) give m; mortal out = m * by; out = out - m; give out @ m; }
ritual turned(v: float3, by: float): float3 { immortal c = Math.cos(by); immortal s = Math.sin(by); give float3(c * v.x + s * v.z, v.y, c * v.z - s * v.x); }
`
	const loop = "@gpu chant (immortal i := range(N)) "
	const moving = `immortal all = range(50).map(i => evoke Spot { at: float3(i, 1, 2), size: i / 50, many: i });`
	for _, tt := range []struct {
		head, body string
		jobs       int // of the card, there and back
	}{
		{"", loop + `s += (xs[i] * net.w[0] + net.w[1]) ** 2;`, 2},
		{"", loop + `s += xs[i] * net.k - net.at.x * net.at.y + net.at @ net.at;`, 2},
		{"", loop + `{ mortal x = xs[i]; chant (immortal j := range(4)) x = Math.sin(x * net.w[j] + net.w[j + 4]) + x / 3; s += x * x; }`, 2},
		{"", loop + `{ mortal x = net.w[i % 8]; mortal n = 0; chant (x < 3 && n < 20) { x = x * 1.3 + 0.1; n++; } s += x; s -= Math.sqrt(x) * 0.1; }`, 2},
		{"", loop + `s += soft(xs[i] * net.w[i % 8] * 4);`, 2},
		{"", loop + `{ immortal r = ray(net.at * xs[i], net.v[i % 6]); s += r.from @ r.to + r.far; }`, 2},
		{"", loop + `{ mortal r = ray(net.at, places[i]); r.from = r.from + r.to; r.from.y *= 2; r.far -= r.from.x; s += r.far + r.from.y; }`, 2},
		{"", loop + `{ immortal q = turned(places[i], net.k); s += (q - net.at) @ (q - net.at) + length(q.zy) * net.w[2]; }`, 2},
		{"", loop + `{ mortal a = net.v[i % 6]; a.x = a.y * 2; a.z += a.x; a -= net.at; a *= xs[i]; s += a @ a.zxy + (a / 3).z; }`, 2},
		{"", loop + `{ immortal a = cross(net.v[i % 6], net.at) + mix(net.at, places[i], 0.3) + reflect(net.v[1], normalize(places[i])); s += a.x * 2 + a.y - a.z; }`, 2},
		{"", loop + `s += Math.max(xs[i], net.w[1]) * Math.min(xs[i], net.w[2], 0.8) + max(net.at * xs[i]) + min(net.v[2], places[i]).x + clamp(net.at.x + xs[i], 0, 1);`, 2},
		{"", loop + `s += Math.abs(net.at.z + xs[i]) + Math.exp(net.k * xs[i]) + Math.log(net.w[3]) + Math.log2(net.w[4]) + Math.log10(net.w[5]) + Math.tan(net.w[0] * 0.5) + Math.atan(net.w[1]) + Math.cbrt(net.w[2]) + Math.hypot(net.w[3], xs[i]);`, 2},
		{"", loop + `s += net.w[3] ** xs[i] + (net.w[0] + 1) ** 3 + net.w[5] / (2 + xs[i]) + 3 / net.w[6] - -net.w[7] + (net.w[2] * 5) % 2 + 7 % (net.w[1] * 3);`, 2},
		{"", loop + `s += Math.floor(net.w[1] * 9) + Math.round(xs[i]) + (kinds[i] === 1 ? net.w[1] : net.w[2] * xs[i]) + (xs[i] > 0.2 ? net.at : net.v[i % 6]).y;`, 2},
		{"", loop + `{ immortal p = net.turn @ float4(net.at, 1); s += p.x; }`, 2},
		{"", loop + `{ immortal p = float4(places[i], 1) @ net.turn; immortal q = net.turn @ p; s += q.x * xs[i] + q.w - net.turn[1, i % 4] * net.k + net.turn[2, 0]; }`, 2},
		{"", loop + `{ immortal p = shown(net.turn, places[i]); s += p.x + p.y * p.z; }`, 2},
		{"", loop + `{ immortal p = (i % 2 === 0 ? net.turn : still) @ float4(net.at, 1); s += p.x; }`, 2},
		{"", loop + `{ immortal p = still @ float4(places[i] * net.k, 1); s += p.x * p.y; immortal q = float4(net.at, 2) @ still; s += q.z; }`, 2},
		{"", loop + `s += net.m[i % 4, i % 5] * net.m[1, 2] * xs[i];`, 2},
		{"", loop + `s += net.two[i % 4].x * net.four[i % 4].w + net.two[1] @ net.two[i % 4];`, 2},
		{"", loop + `{ d += net.at * xs[i]; s += net.w[0]; } s += d.x * 2 + d.y - d.z;`, 2},
		{"", loop + `{ d.y += net.w[1]; d -= net.v[i % 6]; many++; } s += d.x * 2 + d.y - d.z + many * net.w[1];`, 2},
		{"", `@gpu chant (immortal x of xs) s += x * net.w[4];`, 2},
		{"", `@gpu chant (immortal i, v of net.v) s += v.x * v.y * i;`, 2},
		{"", `@gpu chant (immortal x of net.w) s += x * x;`, 2},
		{"", `@gpu chant (mortal i = 10; i > 0; i -= 3) s += net.w[i % 8] * i;`, 2},
		{"", `@gpu chant (immortal y := range(20)) chant (immortal x := range(30)) s += net.w[x % 8] * net.w[y % 8] * x;`, 2},

		// Into lists.
		{"", `immortal out = float[N]; ` + loop + `out[i] = xs[i] * net.w[i % 8]; ` + loop + `s += out[i] * out[N - 1 - i];`, 4},
		{"", `immortal out = float[20, 30]; @gpu chant (immortal y := range(20)) chant (immortal x := range(30)) out[y, x] = net.w[x % 8] * y; s += sum(out * out);`, 2},
		{"", `mortal a = net.w * 1; chant (immortal n := range(3)) { immortal b = float[8]; @gpu chant (immortal i := range(8)) b[i] = a[i] * a[(i + 1) % 8] + net.k; a = b; } s += sum(a);`, 6},
		{"", `immortal out = float[N]; ` + loop + `out[i] = net.w[1]; ` + loop + `out[i] = 3; s += sum(out);`, 4},
		{"", `immortal out = float[N]; ` + loop + `out[i] = net.w[1]; ` + loop + `{ ask (i % 2 === 0) out[i] = net.k * i; } s += sum(out * out);`, 4},
		{"", `immortal bins = float[5]; ` + loop + `bins[i % 5] += net.w[i % 8] * xs[i]; s += sum(bins * bins);`, 2},
		{"", `immortal bins = float[5]; bins[2] = net.w[1]; ` + loop + `{ bins[i % 5] += net.w[i % 8]; bins[kinds[i]] -= net.k; } s += bins[2] * bins[1];`, 2},
		{"", `immortal out = float[N]; immortal which: int[] = range(N); ` + loop + `{ which[i] = i * 2; out[i] = net.w[2]; } s += sum(out);`, 2},
		{"", `immortal t = net.w * 2; ` + loop + `s += t[i % 8] * net.w[i % 8]; s += sum(t * t);`, 2},
		{"", loop + `s += net.w[i % 8] * net.k; ` + loop + `s += s0 * net.w[0];`, 4},

		// Archetypes in lists.
		{`immortal all = range(50).map(i => evoke Spot { at: float3(i, 1, 2), size: i / 50, many: i });`, loop + `{ immortal o = all[i % 50]; s += o.at.x * net.w[i % 8] + o.size * net.k; }`, 2},
		{"", `immortal all = range(50).map(i => evoke Spot { at: net.at * i, size: 1, many: i }); ` + loop + `{ immortal o = all[i % 50]; s += o.at.x * net.w[i % 8]; }`, 2},
		{"", `immortal all = [evoke Spot { at: float3(1), size: 1, many: 1 }, evoke Spot { at: float3(1), size: net.k, many: 2 }]; ` + loop + `s += all[i % 2].size * xs[i];`, 2},

		// Lists that change, and worked-out matrices.
		{moving, loop + `{ immortal o = all[i % 50]; s += o.at.x * net.w[i % 8]; } ` + `@gpu chant (immortal o of all) o.size = o.size * 2;`, 3},
		{moving, loop + `{ immortal o = all[i % 50]; s += o.size * net.w[i % 8]; } ` + `@gpu chant (immortal o of all) o.size = o.size * 2;`, 3},
		{"", `immortal out = range(N).map(i => float3(i)); ` + loop + `out[i] = net.at * xs[i]; s += out[3].x * out[5].y;`, 2},
		{"", `immortal out = range(N).map(i => float3(i)); ` + loop + `out[i].y = net.k * xs[i]; s += out[3].x * out[5].y;`, 2},
		{"", `immortal out = range(N).map(i => float3(i)); chant (immortal i := range(N)) out[i] = net.at * i; ` + loop + `{ ask (i % 3 === 0) out[i] = net.v[i % 6] * xs[i]; ask (i % 3 === 1) out[i].z = net.k; } ` + loop + `s += out[i] @ places[i]; s += out[4].z * out[6].x;`, 4},
		{"", `immortal bins = range(5).map(i => float2(i, 1)); bins[2] = float2(net.k, 2); bins[1].x = net.w[2]; ` + loop + `{ bins[i % 5] += net.two[i % 4] * xs[i]; bins[kinds[i]].y -= net.k; } s += bins[2] @ bins[1];`, 2},
		{"", `immortal out = range(N).map(i => float4(i)); ` + loop + `out[i] = net.four[i % 4] * net.k; ` + loop + `out[i] = float4(i, 1, 2, 3); s += out[3] @ net.four[1];`, 4},
		{"", `immortal all = range(N).map(i => evoke Spot { at: net.at * i, size: net.k, many: i }); ` + loop + `{ all[i].size = net.w[i % 8] * xs[i]; all[i].at.y = net.k; } s += all[3].size * all[4].at.y + all[7].at.x + all[5].size;`, 2},
		{"", `immortal all = range(N).map(i => evoke Spot { at: net.at * i, size: net.k * i, many: i }); ` + loop + `{ immortal o = all[i]; o.size += net.w[i % 8]; o.at -= net.at * xs[i]; } s += all[3].size * all[4].at.y;`, 2},
		{"", `immortal all = range(9).map(i => evoke Ray { from: net.at * i, to: net.v[i % 6], far: i }); chant (immortal n := range(2)) { ` + loop + `{ immortal r = all[i % 9]; s += distance(r.from * xs[i], r.to); } s += all[n].to.x; }`, 4},
		{"", `immortal out = float[N]; ` + loop + `{ out[i] = net.w[i % 8]; s += out[i] * out[i]; }`, 2},
		{"", `immortal out = float[N]; ` + loop + `{ out[i] = 1 + i / N; out[i] *= net.w[i % 8]; } s += sum(out * out);`, 2},
		{"", loop + `{ immortal m = net.turn * net.k; s += m[0, 0]; }`, 2},
		{"", loop + `{ immortal m = still * net.k; s += m[0, 0]; }`, 2},
		{"", loop + `{ immortal m = net.turn * net.k; s += m[i % 4, 1] * xs[i]; s += (net.turn @ float4(places[i], 1)).x; }`, 2},
		{"", loop + `{ immortal m = (net.turn @ still - net.turn / net.k + still) @ -net.turn; immortal q = m @ float4(places[i], net.k); s += q.x * q.y - q.z + m[2, i % 4]; }`, 2},
		{"", loop + `{ mortal m = net.turn; chant (immortal n := range(3)) m = m @ net.turn * 0.9 + still; s += m[1, 2] * xs[i]; }`, 2},
		{"", loop + `{ immortal m = rotation(net.at, net.k * xs[i]) @ translation(net.v[i % 6]); immortal p = shown(m, places[i]); s += p.x + p.y * p.z; }`, 2},
		{"", loop + `{ immortal m = float4x4(net.four[0], float4(net.at, 1), net.four[i % 4] * net.k, float4(0, 0, 0, 1)); s += (m @ float4(1, 2, xs[i], 1)).z + m[1, 0]; }`, 2},
		{"", loop + `s += turnedBy(net.turn, net.k)[i % 4, 0] * xs[i];`, 2},
		{"", `immortal out = range(N).map(i => float3(i)); ` + loop + `{ out[i] *= net.k; out[i].x += out[i].y * net.w[i % 8]; s += out[i] @ out[i]; } s += out[3].x * out[5].y;`, 2},
		{"", `mortal a = net.w * 1; ` + loop + `s += a[i % 8]; immortal out = float[N]; chant (immortal n := range(3)) ` + loop + `{ immortal x = out[i]; out[i] = x * net.k + net.w[i % 8]; ask (i % 5 === n) out[i] -= x * x * 0.01; s += (out[i] -= net.w[n]) * xs[i]; } s += sum(out * out);`, 8},
		{"", `immortal out = float[20, 30]; @gpu chant (immortal y := range(20)) chant (immortal x := range(30)) { out[y, x] = net.w[x % 8] * y; out[y, x] /= net.k + out[y, x] * 0.1; } s += sum(out * out);`, 2},
		{"", `immortal which: int[] = range(N); ` + loop + `{ which[i] = (which[i] * 3) % 8; s += net.w[which[i]] * xs[i]; } ` + loop + `s += net.w[which[i]]; chant (immortal i := range(N)) which[i] = 0; ` + loop + `s += net.w[which[i]] * i;`, 6},
		{moving, `chant (immortal n := range(3)) { ` + loop + `{ immortal o = all[i % 50]; s += o.size * o.at.x * net.w[i % 8]; } ` + `@gpu chant (immortal o of all) { o.size = o.size * net.k; o.at += net.at * o.size; } } s += all[7].size * all[8].at.y;`, 12},
		{"", `immortal all = range(50).map(i => evoke Spot { at: net.at * i, size: net.k * i, many: i }); ` + loop + `{ immortal o = all[i % 50]; s += o.size * xs[i] + o.at.x; } all[3].size = net.w[1]; all[4].at = net.at * 2; ` + loop + `{ immortal o = all[i % 50]; s += o.size * o.at.y; }`, 4},
		{"", `immortal all = [net.turn, still, net.turn * net.k, still]; ` + loop + `s += (all[i % 4] @ float4(places[i], net.k)).y;`, 2},
		{"", `immortal all = [net.turn, still, net.turn * net.k, still]; ` + loop + `s += all[i % 4][1, i % 3] * xs[i]; all[0] = still * net.k; ` + loop + `s += (all[i % 4] @ float4(places[i], net.k)).y;`, 4},
		{`archetype Bone { pose: float4x4, weight: float }`, `immortal all = range(9).map(i => evoke Bone { pose: rotation(net.at, i * net.k), weight: net.w[i % 8] }); ` + loop + `{ immortal b = all[i % 9]; s += (b.pose @ float4(places[i], 1)).x * b.weight; } all[2].pose = net.turn; ` + loop + `{ immortal b = all[i % 9]; s += (b.pose @ float4(places[i], 1)).z * b.weight; }`, 4},

		// Only constants.
		{"", loop + `s += xs[i]; s *= net.k;`, 1},
		{"", `immortal out = float[N]; ` + loop + `out[i] = i; ` + loop + `out[i] = xs[i]; s += sum(out) * net.k;`, 2},

		// Many steps in some rounds.
		{"", loop + `{ mortal x = net.w[i % 8]; chant (immortal j := range(i < 5 ? 3000 : 10)) x = x * 0.999 + net.k * 0.001; s += x; }`, 2},
		{"", `@gpu chant (immortal i := range(40000)) { mortal x = net.w[i % 8]; chant (immortal j := range(60)) x = x * 0.9 + net.k * 0.1; s += x * 0.001; }`, 2},
		{"", `immortal out = float[40000]; @gpu chant (immortal i := range(40000)) { out[i] = net.w[i % 8]; chant (immortal j := range(60)) out[i] = out[i] * 0.9 + net.k * 0.1; s += out[i] * 0.001; }`, 2},
	} {
		src := world + tt.head + `
immortal still = rotation(float3(1, 0, 0), 0.3);
mortal val = 0;
ritual loss(net: Net): number { mortal s = 0; immortal s0 = net.k * 2; mortal d = float3(0); mortal many = 0; ` + tt.body + ` give s; }
reveal ritual result(): words {
  immortal g = gradient(val = loss(net)); immortal m = g.m; immortal v = g.v; immortal w = g.w; immortal t = g.turn;
  give ` + "`${val} ${w} ${m} ${v} ${g.k} ${g.at} ${g.two} ${g.four} ${t}`" + `;
}`
		before := done
		got, faults := both(t, c, src)
		if diff := near(got[0], got[1]); diff != "" || strings.HasPrefix(got[0], "failed") {
			t.Errorf("%s\n%s\n%s\n%s", tt.body, diff, got[0], got[1])
		}
		if faults > 0 || done-before != tt.jobs {
			t.Errorf("%s\nthe card did %d jobs instead of %d, with %d faults: %v", tt.body, done-before, tt.jobs, faults, lastError)
		}
	}
}

// What a chant has read must stay the same, wherever it ran.
func TestBackwardChanges(t *testing.T) {
	c := open(t)
	const loop = "@gpu chant (immortal i := range(300)) "
	const used = "failed: a gradient cannot follow a change of a vector or matrix that was used before; make a new one instead"
	for _, tt := range []struct{ body, want string }{
		{`immortal a = float[300]; ` + loop + `a[i] = w[i % 4]; ` + loop + `s += a[i]; ` + loop + `a[i] = 1;`, used},
		{`immortal a = float[300]; ` + loop + `a[i] = w[i % 4]; ` + loop + `s += a[i]; a[3] = 1;`, used},
		{`immortal a = float[300]; ` + loop + `s += a[i] * w[1]; a[0] = 3;`, used},
		{loop + `s += w[i % 4]; w[0] = 3;`, used},
		{`immortal a = range(300).map(i => float3(i)); ` + loop + `s += a[i].x * w[1]; a[0] = float3(2);`, used},
		{`immortal a = range(300).map(i => float3(i)); a[2].y = w[2]; ` + loop + `s += a[i].y; a[0].x = 2;`, used},
		{`immortal a = float[300]; ` + loop + `s += a[i]; a[0] = 3; s *= w[1];`, "0,0,0,0"},
		{`immortal a = range(300).map(i => float2(i)); ` + loop + `s += a[i].x * w[1]; ` + loop + `a[i] = float2(w[2]);`, used},
		{`immortal a = range(300).map(i => float2(i)); ` + loop + `a[i].x = w[i % 4]; ` + loop + `s += a[i].x * a[i].y; ` + loop + `a[i].y = 1;`, used},
		{`immortal a = range(300).map(i => evoke Dot { x: w[1] * i }); ` + loop + `s += a[i].x * w[2]; a[0] = evoke Dot { x: 5 }; s += a[0].x;`, "0,134550,89700,0"},
	} {
		src := `archetype Dot { x: float }
ritual loss(w: float[]): number { mortal s = 0; ` + tt.body + ` give s; }
immortal w = float[4]; w[1] = 2; w[2] = 3;
reveal ritual result(): words { immortal g = gradient(loss(w)); give ` + "`${g}`" + `; }`
		got, _ := both(t, c, src)
		if !strings.HasSuffix(got[0], strings.TrimPrefix(tt.want, "failed: ")) || got[0] != got[1] {
			t.Errorf("%s\ngot  %s\nand  %s\nwant %s", tt.body, got[0], got[1], tt.want)
		}
	}
}

// Learning for some time: the lists move, and the gradients of other operations meet those of chants.
func TestBackwardLearning(t *testing.T) {
	c := open(t)
	for _, src := range []string{`
archetype Net { a: float[,], b: float[,], bias: float[], at: float3[], k: float }
immortal net = evoke Net { a: float[16, 24], b: float[24, 4], bias: float[24], at: range(12).map(i => float3(i / 12, 0.5, 1)), k: 0.5 };
chant (immortal i := range(16 * 24)) net.a[i / 24 | 0, i % 24] = Math.sin(i * 7) * 0.3;
chant (immortal i := range(24 * 4)) net.b[i / 4 | 0, i % 4] = Math.cos(i * 5) * 0.3;
immortal data = float[64, 16];
chant (immortal i := range(64 * 16)) data[i / 16 | 0, i % 16] = Math.sin(i * i);
ritual bend(x: float, k: float): float { ask (x > 0) give x; give x * k; }
ritual loss(net: Net, step): number {
  immortal h = data @ net.a + net.bias;
  immortal out = float[64, 24];
  @gpu chant (immortal y := range(64)) chant (immortal x := range(24)) out[y, x] = bend(h[y, x], net.k) + net.at[x % 12].y * 0.1;
  immortal r = tanh(out @ net.b);
  mortal s = 0;
  @gpu chant (immortal y := range(64)) { immortal p = net.at[y % 12]; s += (r[y, 0] - data[y, step % 16]) ** 2 + (r[y, 1] - p.x * p.z) ** 2 + r[y, 2] ** 2; }
  give s / 64 + sum(net.b * net.b) * 0.01;
}
reveal ritual result(): words {
  mortal last = 0; immortal m = zeros(net); immortal v = zeros(net); mortal said = "";
  chant (mortal i = 1; i <= 40; i++) {
    immortal g = gradient(last = loss(net, i));
    adam(net, g, m, v, i, 0.01);
    ask (i % 10 === 0) said += ~${last} ~;
  }
  give ~${said} ${net.k} ${net.at} ${net.bias} ${sum(net.a)} ${sum(net.b)}~;
}`, `
ritual step(x: float[], w: float[]): float[] {
  immortal out = float[500];
  @gpu chant (immortal i := range(500)) out[i] = Math.sin(x[i] * w[0] + x[(i + 1) % 500] * w[1]) + w[2];
  give out;
}
ritual loss(w: float[]): number {
  mortal x: float[] = w * 0; x = float[500] + 0.5;
  chant (immortal i := range(6)) x = mirror(step(x, w));
  give x @ x;
}
reveal ritual result(): words {
  immortal w = float[3]; w[0] = 0.5; w[1] = 0.3; w[2] = 0.2;
  chant (immortal i := range(20)) descend(w, gradient(loss(w)), 0.0002);
  give ~${w} ${loss(w)} ${gradient(loss(w))}~;
}`} {
		before := done
		got, faults := both(t, c, strings.ReplaceAll(src, "~", "`"))
		if diff := near(got[0], got[1]); diff != "" || strings.HasPrefix(got[0], "failed") || faults > 0 {
			t.Errorf("%s\n%d faults, %s\n%s\n%s", src, faults, diff, got[0], got[1])
		}
		t.Log(done-before, got[1])
	}
}
