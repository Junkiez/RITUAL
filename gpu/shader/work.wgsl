// What the shaders for operations on whole matrices have in common; see compiler/works.go,
// which writes the rest.
//
// "given" has: the first round and how many there are, what a round costs, the addresses of
// up to 4 lists, which of them are as large as the result, and then what the operation needs.

@group(0) @binding(0) var<uniform> given: array<vec4u, 8>;
fn w(i: u32) -> u32 { return given[i / 4u][i % 4u]; }
fn f(i: u32) -> f32 { return bitcast<f32>(w(i)); }

// Where an operand has what belongs to number i of the result. That has n sizes, from word 8 on.
fn place(i: u32, n: u32, steps: u32) -> u32 { return spot(i, n, 8u, steps); }
fn spot(i: u32, n: u32, sizes: u32, steps: u32) -> u32 {
  var rest = i;
  var at = 0u;
  for (var d = n; d > 0u; d--) {
    let size = w(sizes + d - 1u);
    let q = rest / size;
    at += (rest - q * size) * w(steps + d - 1u);
    rest = q;
  }
  return at;
}

fn sigmoid(x: f32) -> f32 { return 1f / (1f + exp(-x)); }
fn high_tanh(x: f32) -> f32 { return tanh(clamp(x, -20f, 20f)); } // some cards give no number for large ones
fn erf(x: f32) -> f32 {
  let a = min(abs(x), 4f);
  if (a <= 0.927734375f) {
    let s = x * x;
    return ((((((-5.96761703e-4f * s + 4.99119423e-3f) * s - 2.67681349e-2f) * s + 1.12819925e-1f) * s - 3.76125336e-1f) * s + 1.28379166e-1f) * x) + x;
  }
  let s = a * a;
  let r = (-1.72853470e-5f * a + 3.83197126e-4f) * s + (-3.88396438e-3f * a + 2.42546219e-2f);
  let p = ((((r * a - 1.06777877e-1f) * a - 6.34846687e-1f) * a - 1.28717512e-1f) * a) - a;
  return sign(x) * (1f - exp(p));
}
fn even(x: f32) -> f32 { let y = floor(x); return select(y, y + 1f, x - y >= 0.5f); }
fn power(a: f32, b: f32) -> f32 {
  if (b == 0f) { return 1f; }
  if (a == 0f) { return select(bitcast<f32>(w(3u) | 0x7f800000u), 0f, b > 0f); }
  let p = pow(abs(a), b);
  if (a > 0f) { return p; }
  if (floor(b) != b) { return bitcast<f32>(w(3u) | 0x7fc00000u); }
  return select(p, -p, abs(b - 2f * trunc(b / 2f)) == 1f);
}
