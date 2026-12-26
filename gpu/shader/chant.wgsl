// What every chant with @gpu can use. The compiler writes the rest; see compiler/shaders.go.
//
// If something happens that the program has to deal with, such as an index beyond the end,
// "bad" is set. Then nothing of what the card did counts, and the processor does the chant.

struct Out { bad: atomic<u32>, sums: array<u32> }
@group(0) @binding(1) var<storage, read_write> out: Out;

fn fault() { atomicStore(&out.bad, 1u); }

// Checks an index.
fn at(i: i32, n: i32) -> i32 {
  if (i < 0 || i >= n) { fault(); return 0; }
  return i;
}
fn spot(x: f32, n: i32) -> i32 {
  let i = i32(x);
  if (f32(i) != x) { fault(); return 0; }
  return at(i, n);
}

// Whole numbers, which have more bits in the program.
fn whole(x: f32) { if (!(abs(x) < 2147483000f)) { fault(); } }
fn plus(a: i32, b: i32) -> i32 { whole(f32(a) + f32(b)); return a + b; }
fn minus(a: i32, b: i32) -> i32 { whole(f32(a) - f32(b)); return a - b; }
fn times(a: i32, b: i32) -> i32 { whole(f32(a) * f32(b)); return a * b; }
fn over(a: i32, b: i32) -> i32 {
  if (b == 0) { fault(); return 0; }
  return a / b;
}
fn below(a: i32, b: i32) -> i32 {
  let q = over(a, b);
  if (b != 0 && a % b != 0 && (a < 0) != (b < 0)) { return q - 1; }
  return q;
}
fn left(a: i32, b: i32) -> i32 {
  if (b == 0) { fault(); return 0; }
  return a % b;
}

// Makes a whole number. The program only keeps the last 32 bits of a larger one.
fn cut(x: f32) -> i32 {
  if (isNone(x)) { return 0; }
  if (!(abs(x) < 2147483648f)) { fault(); return 0; }
  return i32(x);
}

// Cards may round a division a little wrong, which matters if it should come out even.
fn parts(a: f32, b: f32) -> f32 {
  let q = a / b;
  let n = round(q);
  return select(q, n, n * b == a);
}
fn belowf(a: f32, b: f32) -> f32 {
  let q = floor(a / b);
  let s = sign(b);
  if ((q + 1f) * b * s <= a * s) { return q + 1f; }
  if (q * b * s > a * s) { return q - 1f; }
  return q;
}
fn leftf(a: f32, b: f32) -> f32 {
  let n = abs(b);
  var r = abs(a) - n * trunc(abs(a) / n);
  if (r >= n) { r -= n; }
  if (r < 0f) { r += n; }
  return select(r, -r, a < 0f);
}

fn bits(x: u32) -> f32 { return bitcast<f32>(x); }
fn isNone(x: f32) -> bool { return (bitcast<u32>(x) & 0x7fffffffu) > 0x7f800000u; }
fn power(a: f32, b: f32) -> f32 {
  if (b == 0f) { return 1f; }
  if (a == 0f) { return select(bits(0x7f800000u), 0f, b > 0f); }
  let p = pow(abs(a), b);
  if (a > 0f) { return p; }
  if (floor(b) != b) { return bits(0x7fc00000u); }
  return select(p, -p, abs(leftf(b, 2f)) == 1f);
}
fn cbrt(x: f32) -> f32 { return sign(x) * power(abs(x), 0.3333333333333333f); }

fn low2(v: vec2f) -> f32 { return min(v.x, v.y); }
fn low3(v: vec3f) -> f32 { return min(min(v.x, v.y), v.z); }
fn low4(v: vec4f) -> f32 { return min(min(v.x, v.y), min(v.z, v.w)); }
fn high2(v: vec2f) -> f32 { return max(v.x, v.y); }
fn high3(v: vec3f) -> f32 { return max(max(v.x, v.y), v.z); }
fn high4(v: vec4f) -> f32 { return max(max(v.x, v.y), max(v.z, v.w)); }
fn shifted(m: mat4x4f, x: f32) -> mat4x4f { return mat4x4f(m[0] + x, m[1] + x, m[2] + x, m[3] + x); }
