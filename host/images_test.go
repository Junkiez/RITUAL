package host_test

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

// An image of Go is a vision in the program, and the other way round.
func TestImages(t *testing.T) {
	wasm, err := compiler.Compile(`reveal ritual turned(v: vision): vision {
		immortal out = vision(v.high, v.wide);
		chant (immortal y := range(v.high)) chant (immortal x := range(v.wide)) out[x, y] = v[y, x];
		give out;
	}`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(t.Context(), wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	from := image.NewNRGBA(image.Rect(5, 5, 8, 7)) // it need not start at 0
	from.Set(7, 6, color.NRGBA{10, 20, 200, 128})
	v, err := p.Call(t.Context(), "turned", from)
	if err != nil {
		t.Fatal(err)
	}
	to, err := host.Picture(v)
	if err != nil {
		t.Fatal(err)
	}
	if to.Bounds() != image.Rect(0, 0, 2, 3) || to.NRGBAAt(1, 2) != (color.NRGBA{10, 20, 200, 128}) || to.NRGBAAt(0, 0) != (color.NRGBA{}) {
		t.Errorf("%v %v", to.Bounds(), to.Pix)
	}
	if _, err := p.Call(t.Context(), "turned", 3); err == nil || !strings.Contains(err.Error(), "vision") {
		t.Error(err)
	}
	if _, err := host.Picture(map[string]any{"wide": 2, "high": 2, "pixels": []any{}}); err == nil {
		t.Error("too few pixels")
	}
}
