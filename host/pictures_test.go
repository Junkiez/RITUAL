package host_test

import (
	"context"
	"image"
	"image/color"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

func TestPictures(t *testing.T) {
	wasm, err := compiler.Compile(`
immortal sky = vision(5, 3);
reveal ritual draw(by: float) {
  sky.clear(float4(0, by, 2, 1));
  sky[2, 4] = float4(1, -1, 0 / 0, 0);
  sky.dot(float2(0.5, 0.5), 2, float4(1, 0, 0, 0.5));
  sky.dot(float2(-50, 1000000000000), 8, float4(1));
  behold(sky);
}
behold(sky);`)
	if err != nil {
		t.Fatal(err)
	}
	var got []*image.RGBA
	p, err := host.Load(context.Background(), wasm, host.Options{Behold: func(p *image.RGBA) { got = append(got, p) }})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.Call(context.Background(), "draw", 0.2); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Bounds() != image.Rect(0, 0, 5, 3) {
		t.Fatalf("%v", got)
	}
	for _, tt := range []struct {
		n, x, y int
		want    color.RGBA
	}{{0, 2, 1, color.RGBA{0, 0, 0, 255}}, {1, 2, 1, color.RGBA{0, 51, 255, 255}}, {1, 4, 2, color.RGBA{255, 0, 0, 255}}, {1, 0, 0, color.RGBA{128, 51, 255, 255}}} {
		if c := got[tt.n].RGBAAt(tt.x, tt.y); c != tt.want {
			t.Errorf("picture %d at %d, %d: %v instead of %v", tt.n, tt.x, tt.y, c, tt.want)
		}
	}
	// Nobody has to look.
	q, err := host.Load(context.Background(), wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	q.Close()
}
