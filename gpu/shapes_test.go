//go:build windows || !cgo

package gpu

import (
	"context"
	"os"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

// Shapes, letters, stamps and pixels in chants on the card have to look as on the processor, and
// the card has to do all of them.
func TestShapes(t *testing.T) {
	c := open(t)
	src, err := os.ReadFile("../compiler/testdata/shapes.rit")
	if err != nil {
		t.Fatal(err)
	}
	wasm, err := compiler.Compile(string(src))
	if err != nil {
		t.Fatal(err)
	}
	var out [2]strings.Builder
	faults, before := 0, done
	for i, opts := range []host.Options{{}, {Accelerator: watching{c, &faults}, AlwaysAccelerate: true}} {
		opts.Stdout = &out[i]
		p, err := host.Load(context.Background(), wasm, opts)
		if err != nil {
			t.Fatal(err)
		}
		p.Close()
	}
	if diff := near(out[0].String(), out[1].String()); diff != "" {
		t.Errorf("%s\n%s\n%s", diff, out[0].String(), out[1].String())
	}
	if faults > 0 || done-before < 60 {
		t.Errorf("the card did %d jobs, with %d faults: %v", done-before, faults, lastError)
	}
}
