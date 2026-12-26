package host_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"ritual/host"
)

func TestSmallVectorValues(t *testing.T) {
	type body struct {
		Mass     float64
		Pos, Vel [3]float32
		Tags     [][2]float32
	}
	p := gridProgram(t, `archetype Body { mass: number, pos: float3, vel: float3, tags: float2[] }
		summon ritual force(at: float3, m: float4x4): float3;
		summon distant ritual later(b: Body): float3;
		reveal ritual step(b: Body, dt: number): Body { b.vel += force(b.pos, scaling(float3(2))) * dt; b.pos += b.vel * dt; b.tags.push(b.pos.xy); give b; }
		reveal ritual wait(b: Body): float3 { give later(b) + 1; }
		reveal ritual turn(m: float4x4): float4x4 { give transpose(m); }`,
		host.Options{MinHeap: -1, Funcs: map[string]any{
			"force": func(at [3]float32, m host.Grid) []float64 {
				return []float64{float64(-at[0]) * float64(m.Floats[0]), 0, 10}
			},
			"later": host.Distant(func(b body) [3]float32 { return b.Vel }),
		}})
	ctx := context.Background()
	in := body{2, [3]float32{1, 2, 3}, [3]float32{4, 5, 6}, [][2]float32{{7, 8}}}
	v, err := p.Call(ctx, "step", in, 0.5)
	var out body
	if err == nil {
		err = host.Convert(v, &out)
	}
	if want := (body{2, [3]float32{2.5, 4.5, 8.5}, [3]float32{3, 5, 11}, [][2]float32{{7, 8}, {2.5, 4.5}}}); err != nil || !reflect.DeepEqual(out, want) {
		t.Errorf("%v %v", out, err)
	}
	if v, err := p.Call(ctx, "wait", in); err != nil || !reflect.DeepEqual(v, []float32{5, 6, 7}) {
		t.Errorf("%v %v", v, err)
	}
	m := [4][4]float32{{1, 2, 3, 4}, {}, {}, {5, 0, 0, 0}}
	if v, err := p.Call(ctx, "turn", m); err != nil || !reflect.DeepEqual(v.(*host.Grid).Floats[:8], []float32{1, 0, 0, 5, 2, 0, 0, 0}) {
		t.Errorf("%v %v", v, err)
	}
	if _, err := p.Call(ctx, "turn", [][]float32{{1}}); err == nil || !strings.Contains(err.Error(), "4 rows with 4 numbers each") {
		t.Error(err)
	}
	in.Tags = nil
	if _, err := p.Call(ctx, "step", map[string]any{"mass": 1, "pos": []int{1}, "vel": in.Vel, "tags": in.Tags}, 1); err == nil || !strings.Contains(err.Error(), "a float3 has 3 numbers, got 1") {
		t.Error(err)
	}
}

func TestWholeValues(t *testing.T) {
	type table struct {
		Size  int
		Cells []int32
		Grid  host.Grid
	}
	p := gridProgram(t, `archetype Table { size: int, cells: int[], grid: int[,] }
		summon ritual more(x: int[]): int[];
		reveal ritual step(b: Table): Table { b.size = b.size * 2; b.cells = more(b.cells); b.grid[1, 0] -= b.cells[0]; give b; }
		reveal ritual pack(b: Table): byte[] { give imprint(safetensors, b); }
		reveal ritual unpack(f: byte[]): Table falters words { give reveal(safetensors, f); }`,
		host.Options{MinHeap: -1, Funcs: map[string]any{"more": func(x []int32) []int32 { return append(x, -7) }}})
	ctx := context.Background()
	v, err := p.Call(ctx, "step", table{1 << 30, []int32{2147483647}, host.Grid{Shape: []int{2, 1}, Ints: []int32{5, -1}}})
	var out table
	if err == nil {
		err = host.Convert(v, &out)
	}
	if err != nil || out.Size != -1<<31 || !reflect.DeepEqual(out.Cells, []int32{2147483647, -7}) || !reflect.DeepEqual(out.Grid.Ints, []int32{5, -2147483648}) {
		t.Errorf("%v %v", out, err)
	}
	file, err := p.Call(ctx, "pack", v)
	if err != nil || !strings.Contains(string(file.([]byte)), `"I32"`) {
		t.Fatalf("%q %v", file, err)
	}
	if back, err := p.Call(ctx, "unpack", file); err != nil || !reflect.DeepEqual(back, v) {
		t.Errorf("%v %v", back, err)
	}
}
