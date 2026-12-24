// Multiplies matrices: the same as "mm" in compiler/kernels.go, in 32-bit floats.
// The rows of the first matrix and of the result are filled up to a multiple of 4
// columns. The second one is packed by "mm_pack": panels of 8 columns, row after row.
struct Size { rows: u32, k: u32, cols: u32, first: u32 }

@group(0) @binding(0) var<storage, read> a: array<vec4f>;
@group(0) @binding(1) var<storage, read> b: array<vec4f>;
@group(0) @binding(2) var<storage, read_write> c: array<vec4f>;
@group(0) @binding(3) var<uniform> size: Size;

// Each call makes 4 rows of 4 columns. Reading 4 numbers of a at once, and no more
// columns than that, was the fastest of six variants on an Intel Iris Xe.
@compute @workgroup_size(8, 8)
fn main(@builtin(global_invocation_id) id: vec3u) {
  let row = size.first + id.y * 4;
  if (row >= size.rows || id.x * 4 >= size.cols) { return; }
  let width = (size.k + 3) / 4;
  let whole = size.k / 4;
  let row0 = row * width;
  let row1 = row0 + width;
  let row2 = row1 + width;
  let row3 = row2 + width;
  var at = (id.x >> 1) * size.k * 2 + (id.x & 1);
  var sum0 = vec4f();
  var sum1 = vec4f();
  var sum2 = vec4f();
  var sum3 = vec4f();
  for (var n = 0u; n < whole; n++) {
    let x0 = a[row0 + n];
    let x1 = a[row1 + n];
    let x2 = a[row2 + n];
    let x3 = a[row3 + n];
    let y0 = b[at];
    let y1 = b[at + 2];
    let y2 = b[at + 4];
    let y3 = b[at + 6];
    sum0 += x0.x * y0 + x0.y * y1 + x0.z * y2 + x0.w * y3;
    sum1 += x1.x * y0 + x1.y * y1 + x1.z * y2 + x1.w * y3;
    sum2 += x2.x * y0 + x2.y * y1 + x2.z * y2 + x2.w * y3;
    sum3 += x3.x * y0 + x3.y * y1 + x3.z * y2 + x3.w * y3;
    at += 8;
  }
  // Behind the last row of b is the next panel, which must not count.
  for (var i = 0u; i < size.k % 4; i++) {
    let y = b[at + i * 2];
    sum0 += a[row0 + whole][i] * y;
    sum1 += a[row1 + whole][i] * y;
    sum2 += a[row2 + whole][i] * y;
    sum3 += a[row3 + whole][i] * y;
  }
  let step = (size.cols + 3) / 4;
  let to = row * step + id.x;
  c[to] = sum0;
  if (row + 1 < size.rows) { c[to + step] = sum1; }
  if (row + 2 < size.rows) { c[to + step * 2] = sum2; }
  if (row + 3 < size.rows) { c[to + step * 3] = sum3; }
}
