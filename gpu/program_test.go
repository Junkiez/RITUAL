package gpu_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"ritual/compiler"
	"ritual/gpu"
	"ritual/host"
)

// A whole program gets the same from the card as from the processor.
func TestProgram(t *testing.T) {
	if path, err := filepath.Abs("../wgpu_native.dll"); err == nil && os.Getenv("WGPU_NATIVE_PATH") == "" {
		if _, err := os.Stat(path); err == nil {
			os.Setenv("WGPU_NATIVE_PATH", path)
		}
	}
	if err := gpu.Default.Open(); err != nil {
		t.Skip(err)
	}
	wasm, err := compiler.Compile(`reveal ritual work(rows, k, cols): matrix {
		immortal a = float[rows, k].map((x, i, j) => Math.sin(i * 7 + j));
		immortal b = float[k, cols].map((x, i, j) => Math.cos(i + j * 3));
		give a @ b;
	}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var results [][]float32
	for _, opts := range []host.Options{{}, {Accelerator: gpu.Default, AlwaysAccelerate: true}} {
		p, err := host.Load(ctx, wasm, opts)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		v, err := p.Call(ctx, "work", 211, 203, 197)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, v.(*host.Grid).Floats)
	}
	same := true
	for i, x := range results[0] {
		if y := results[1][i]; math.Abs(float64(x-y)) > 1e-3 {
			t.Fatalf("number %d is %v, not %v", i, y, x)
		} else if x != y {
			same = false
		}
	}
	if same {
		t.Log("not one digit differs; was it really the card?")
	}
}
