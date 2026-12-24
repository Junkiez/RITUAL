//go:build windows || !cgo

package gpu

import (
	"context"
	"encoding/binary"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/go-webgpu/webgpu/wgpu"
)

// open skips a test on computers without a card or without the library.
func open(t testing.TB) *Card {
	if os.Getenv(pathVariable) == "" {
		if path, err := filepath.Abs("../wgpu_native.dll"); err == nil {
			if _, err := os.Stat(path); err == nil {
				os.Setenv(pathVariable, path)
			}
		}
	}
	if err := Default.Open(); err != nil {
		t.Skip(err)
	}
	return Default
}

func toBytes(x []float32) []byte {
	b := make([]byte, 0, len(x)*4)
	for _, v := range x {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return b
}

// job returns random matrices, and the result as the processor has it.
func job(seed int64, rows, k, cols int) (a, b []byte, want []float32) {
	r := rand.New(rand.NewSource(seed))
	x, y := make([]float32, rows*k), make([]float32, k*((cols+7)/8*8))
	for i := range x {
		x[i] = float32(r.NormFloat64())
	}
	at := func(n, col int) int { return col>>3*k*8 + n*8 + col&7 }
	for n := range k {
		for col := range cols {
			y[at(n, col)] = float32(r.NormFloat64())
		}
	}
	want = make([]float32, rows*cols)
	for row := range rows {
		for col := range cols {
			sum := 0.0
			for n := range k {
				sum += float64(x[row*k+n]) * float64(y[at(n, col)])
			}
			want[row*cols+col] = float32(sum)
		}
	}
	return toBytes(x), toBytes(y), want
}

func check(t *testing.T, c *Card, seed int64, rows, k, cols int) {
	a, b, want := job(seed, rows, k, cols)
	got := make([]byte, rows*cols*4)
	if !c.Multiply(context.Background(), a, b, got, rows, k, cols) {
		t.Errorf("%d×%d×%d: the card could not", rows, k, cols)
		return
	}
	for i, w := range want {
		if g := math.Float32frombits(binary.LittleEndian.Uint32(got[i*4:])); math.Abs(float64(g-w)) > 1e-4*math.Sqrt(float64(k)) {
			t.Errorf("%d×%d×%d: number %d is %v, not %v", rows, k, cols, i, g, w)
			return
		}
	}
}

func TestMultiply(t *testing.T) {
	c := open(t)
	t.Log(c.Name())
	for i, size := range [][3]int{{1, 1, 1}, {4, 4, 4}, {1, 7, 9}, {5, 3, 2}, {33, 66, 31}, {34, 65, 33}, {35, 67, 40}, {128, 128, 128}, {301, 263, 251}} {
		check(t, c, int64(i), size[0], size[1], size[2])
	}
}

// What is behind the last row of a panel must not have any effect.
func TestInfinity(t *testing.T) {
	c := open(t)
	const rows, k, cols = 4, 5, 16
	a, b := make([]float32, rows*k), make([]float32, k*cols)
	for i := range a {
		a[i] = 1
	}
	for i := range b {
		b[i] = 1
		if i >= k*8 {
			b[i] = float32(math.Inf(1))
		}
	}
	got := make([]byte, rows*cols*4)
	if !c.Multiply(context.Background(), toBytes(a), toBytes(b), got, rows, k, cols) {
		t.Fatal("the card could not")
	}
	for col := range cols {
		g := float64(math.Float32frombits(binary.LittleEndian.Uint32(got[col*4:])))
		if col < 8 && g != k || col >= 8 && !math.IsInf(g, 1) {
			t.Errorf("column %d is %v", col, g)
		}
	}
}

func TestSharedCard(t *testing.T) {
	c := open(t)
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() { check(t, c, int64(i), 60+i*13, 70+i, 90-i*7) })
	}
	wg.Wait()
}

func TestFreeAndCancel(t *testing.T) {
	c := open(t)
	check(t, c, 1, 64, 64, 64)
	c.rest()
	if c.buffers != [4]*wgpu.Buffer{} {
		t.Error("buffers are left")
	}
	check(t, c, 2, 64, 64, 64)

	a, b, _ := job(3, 64, 64, 64)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if c.Multiply(ctx, a, b, make([]byte, 64*64*4), 64, 64, 64) {
		t.Error("it went on")
	}
	if c.Multiply(context.Background(), nil, nil, nil, 1<<20, 1<<20, 1) || c.failures != 0 {
		t.Error("too large for a buffer, but it tried")
	}
}

// An error of the device must not end the process.
func TestDeviceError(t *testing.T) {
	c := open(t)
	c.mu.Lock()
	err := c.try(func() error { _ = c.device.CreateShaderModuleWGSL("nonsense"); return nil })
	c.mu.Unlock()
	if err == nil {
		t.Error("nonsense is no shader")
	}
	check(t, c, 4, 64, 64, 64)
}

func BenchmarkMultiply(b *testing.B) {
	c := open(b)
	for _, n := range []int{256, 512, 1024, 2048} {
		x, y := make([]byte, n*n*4), make([]byte, n*n*4)
		out := make([]byte, n*n*4)
		best := time.Hour
		for range 5 {
			start := time.Now()
			if !c.Multiply(context.Background(), x, y, out, n, n, n) {
				b.Fatal("the card could not")
			}
			best = min(best, time.Since(start))
		}
		b.Logf("%d: %.1f ms", n, best.Seconds()*1000)
	}
}
