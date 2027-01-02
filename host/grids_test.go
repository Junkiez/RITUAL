package host_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"ritual/compiler"
	"ritual/host"
)

func gridProgram(t *testing.T, src string, opts host.Options) *host.Program {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func TestGridValues(t *testing.T) {
	p := gridProgram(t, `
		summon ritual look(m: matrix, b: byte[], x: float): cube;
		reveal ritual through(m: matrix, b: byte[], x: float): cube { give look(m, b, x); }
		reveal ritual bytes2(b: byte[,]): byte[,] { give b; }
		reveal ritual one(b: byte): byte { give b; }`,
		host.Options{MinHeap: -1, Funcs: map[string]any{"look": func(m [][]float64, b []byte, x float32) [][][]float32 {
			return [][][]float32{{{float32(m[1][0]), float32(b[0]), x}}}
		}}})
	ctx := context.Background()
	for _, m := range []any{[][]float32{{1, 2}, {3, 4}}, [][]int{{1, 2}, {3, 4}}, []any{[]any{1.0, 2.0}, []any{3.0, 4.0}},
		host.Grid{Shape: []int{2, 2}, Floats: []float32{1, 2, 3, 4}}, &host.Grid{Shape: []int{2, 2}, Floats: []float32{1, 2, 3, 4}}} {
		v, err := p.Call(ctx, "through", m, []byte{7}, 0.1)
		if want := (&host.Grid{Shape: []int{1, 1, 3}, Floats: []float32{3, 7, 0.1}}); err != nil || !reflect.DeepEqual(v, want) {
			t.Errorf("%v %v", v, err)
		}
		var cube [][][]float64
		var grid host.Grid
		if err := errors.Join(host.Convert(v, &cube), host.Convert(v, &grid)); err != nil || cube[0][0][1] != 7 || grid.Shape[2] != 3 {
			t.Errorf("%v %v %v", cube, grid, err)
		}
	}
	for _, m := range []any{[][]float32{{1, 2}, {3}}, []float32{1}, host.Grid{Shape: []int{2, 3}, Floats: []float32{1}}, host.Grid{Shape: []int{-1, -1}, Floats: []float32{1}}, "a", nil, (*host.Grid)(nil)} {
		if _, err := p.Call(ctx, "through", m, []byte{}, 1); err == nil {
			t.Errorf("%v was accepted", m)
		}
	}
	if v, err := p.Call(ctx, "bytes2", [][]int{{1, 256}, {-1, 3}}); err != nil || !reflect.DeepEqual(v.(*host.Grid).Bytes, []byte{1, 0, 255, 3}) {
		t.Errorf("%v %v", v, err)
	}
	if v, err := p.Call(ctx, "one", 258); err != nil || v != 2.0 {
		t.Errorf("%v %v", v, err)
	}
}

// A huge multiplication must not keep a stuck call alive. To the end it would take 15 seconds or more; a busy
// computer may need a few of them to notice.
func TestKillMultiplication(t *testing.T) {
	src := `reveal ritual big(): number { immortal a = float[6000, 6000] + 1; give sum(a @ a); } reveal ritual hi(): number { give 1; }`
	for _, cores := range []int{1, 3} {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			p := gridProgram(t, src, host.Options{Cores: cores})
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			defer cancel()
			start := time.Now()
			_, err := p.Call(ctx, "big")
			if err == nil || !strings.Contains(err.Error(), "killed") || time.Since(start) > 10*time.Second {
				t.Errorf("%v after %v", err, time.Since(start))
			}
			if v, err := p.Call(context.Background(), "hi"); v != 1.0 || err != nil {
				t.Error(v, err)
			}
		})
	}
}

// What a program cannot allocate must be an error, not a crash of Go.
func TestGridLimits(t *testing.T) {
	p := gridProgram(t, `reveal ritual make(a: number, b: number): number { immortal m = float[a, b]; give m.length; }
		reveal ritual words1(n: number): number { immortal b = byte[n]; give String(b).length; }`, host.Options{MaxMemory: 16 << 20})
	for _, a := range [][2]float64{{1e5, 1e5}, {2147483647, 2147483647}, {65536, 65536}, {4e9, 1}} {
		if v, err := p.Call(context.Background(), "make", a[0], a[1]); err == nil {
			t.Error(a, v)
		}
	}
	if _, err := p.Call(context.Background(), "words1", 12e6); err == nil || !strings.Contains(err.Error(), "memory") {
		t.Error(err)
	}
	if v, err := p.Call(context.Background(), "make", 10, 10); v != 100.0 || err != nil {
		t.Error(v, err)
	}
}
