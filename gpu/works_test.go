//go:build windows || !cgo

package gpu

import (
	"context"
	"encoding/binary"
	"math"
	"testing"

	"ritual/host"
)

const addOne = `@group(0) @binding(2) var<storage, read> a: array<f32>;
@group(0) @binding(3) var<storage, read_write> to: array<f32>;
@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u) {
  let i = id.x + w(0u);
  if (i >= w(1u)) { return; }
  var x = a[i];
  for (var j = 0u; j < w(8u); j++) { x = x + a[i] - a[i]; }
  to[i] = x + 1f;
}`

const addBoth = `@group(0) @binding(2) var<storage, read> a: array<f32>;
@group(0) @binding(3) var<storage, read> b: array<f32>;
@group(0) @binding(4) var<storage, read_write> to: array<f32>;
@compute @workgroup_size(64) fn main(@builtin(global_invocation_id) id: vec3u) {
  let i = id.x + w(0u);
  if (i >= w(1u)) { return; }
  to[i] = a[i] + b[i];
}`

// Operations that wait together use the same few buffers in turn, and what is read is complete.
func TestReadBack(t *testing.T) {
	c := Default
	if err := c.Open(); err != nil {
		t.Skip(err)
	}
	sizes := []int{65536, 131072, 131072, 524288, 1048576}
	for seed := range 200 {
		const steps = 30
		n := sizes[seed%len(sizes)]
		data, start := make([]byte, 4*n), func(i int) float32 { return float32(i%100000 + seed) }
		for i := range n {
			binary.LittleEndian.PutUint32(data[4*i:], math.Float32bits(start(i)))
		}
		in := make([]byte, 128)
		binary.LittleEndian.PutUint32(in[4:], uint32(n))
		binary.LittleEndian.PutUint32(in[8:], 1)
		var held any
		run := func(code string, lists ...host.ChantList) {
			lists = append(lists, host.ChantList{Size: 4 * n, Write: true})
			job := &host.Work{Code: code, Count: n, Cost: 1, Inputs: in, Lists: lists}
			if !c.Work(context.Background(), job) {
				t.Fatal(lastError)
			}
			c.Free(lists[0].Held)
			held = lists[len(lists)-1].Held
		}
		for s := range steps {
			binary.LittleEndian.PutUint32(in[32:], uint32((s*7+seed)%20))
			first := host.ChantList{Held: held, Size: 4 * n}
			if held == nil {
				first.Data = data
			}
			run(addOne, first)
		}
		same := host.ChantList{Held: held, Size: 4 * n}
		run(addBoth, same, same)
		out := make([]byte, 4*n)
		if err := c.Read(held, out); err != nil {
			t.Fatal(err)
		}
		c.Free(held)
		wrong := 0
		for i := range n {
			if math.Float32frombits(binary.LittleEndian.Uint32(out[4*i:])) != 2*(start(i)+steps) {
				wrong++
			}
		}
		if wrong > 0 {
			t.Fatalf("chain %d: %d of %d numbers are wrong", seed, wrong, n)
		}
	}
}
