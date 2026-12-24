package compiler

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ritual/host"
)

const multiplies = `
	mortal a = float[1, 1]; mortal b = float[1, 1];
	reveal ritual setup(rows, k, cols) {
		a = float[rows, k].map((x, i, j) => (i * 7 + j) % 5); b = float[k, cols].map((x, i, j) => (i + j * 3) % 7);
	}
	reveal ritual multiply(): matrix { give a @ b; }`

// fakeCard is a graphics card that does not need one.
type fakeCard struct {
	missing, fails bool
	pause          time.Duration
	jobs           int
}

func (c *fakeCard) Open() error {
	if c.missing {
		return errors.New("no card")
	}
	return nil
}

func (c *fakeCard) Multiply(ctx context.Context, a, b, out []byte, rows, k, cols int) bool {
	c.jobs++
	time.Sleep(c.pause)
	get := func(x []byte, i int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(x[i*4:])) }
	for r := range rows {
		for col := range cols {
			sum := float32(0)
			for n := range k {
				sum += get(a, r*k+n) * get(b, col>>3*k*8+n*8+col&7)
			}
			if c.fails {
				sum = 1e9
			}
			binary.LittleEndian.PutUint32(out[(r*cols+col)*4:], math.Float32bits(sum))
		}
	}
	return !c.fails && ctx.Err() == nil
}

func TestAccelerator(t *testing.T) {
	multiply := func(p *host.Program) []float32 {
		t.Helper()
		v, err := p.Call(context.Background(), "multiply")
		if err != nil {
			t.Fatal(err)
		}
		return v.(*host.Grid).Floats
	}
	setup := func(p *host.Program, sizes ...any) {
		t.Helper()
		if _, err := p.Call(context.Background(), "setup", sizes...); err != nil {
			t.Fatal(err)
		}
	}
	plain := load(t, multiplies, host.Options{})
	for name, test := range map[string]struct {
		card        fakeCard
		options     host.Options
		least, most int // jobs of 10
	}{
		"always":          {fakeCard{pause: 30 * time.Millisecond}, host.Options{AlwaysAccelerate: true}, 10, 10},
		"slower":          {fakeCard{pause: 60 * time.Millisecond}, host.Options{}, 2, 2},
		"slower, cores":   {fakeCard{pause: 60 * time.Millisecond}, host.Options{Cores: 3}, 2, 2},
		"missing":         {fakeCard{missing: true}, host.Options{}, 0, 0},
		"missing, cores":  {fakeCard{missing: true}, host.Options{Cores: 3, AlwaysAccelerate: true}, 0, 0},
		"failing":         {fakeCard{fails: true}, host.Options{}, 1, 1},
		"always, failing": {fakeCard{fails: true}, host.Options{AlwaysAccelerate: true, Cores: 2}, 10, 10},
	} {
		test.options.Accelerator = &test.card
		p := load(t, multiplies, test.options)
		setup(p, 163, 161, 165)
		setup(plain, 163, 161, 165)
		want := multiply(plain)
		for range 10 {
			got := multiply(p)
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("%s: number %d is %v, not %v", name, i, got[i], want[i])
				}
			}
		}
		if test.card.jobs < test.least || test.card.jobs > test.most {
			t.Errorf("%s: the card had %d jobs", name, test.card.jobs)
		}
		before := test.card.jobs
		setup(p, 20, 20, 20)
		if multiply(p); test.card.jobs != before {
			t.Errorf("%s: a small matrix went to the card", name)
		}
	}
}

func TestStuckCardIsKilled(t *testing.T) {
	p := load(t, multiplies, host.Options{Accelerator: &fakeCard{pause: 200 * time.Millisecond}, AlwaysAccelerate: true})
	if _, err := p.Call(context.Background(), "setup", 163, 161, 165); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := p.Call(ctx, "multiply"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v", err)
	}
	if _, err := p.Call(context.Background(), "multiply"); err != nil {
		t.Errorf("it does not work any more: %v", err)
	}
}

// Node has no WebGPU, so only the switch can be tested here.
func TestGPUSwitchInJavaScript(t *testing.T) {
	out, err := Build(multiplies+` tell("ready");`, "m.wasm")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{"m.wasm": out.Wasm, "off.mjs": out.JS, "on.mjs": out.WithGPU("on").JS, "auto.mjs": out.WithGPU("auto").JS,
		"main.mjs": []byte(`for (const file of ["off.mjs", "auto.mjs", "on.mjs", "off.mjs?gpu=on", "on.mjs?gpu=off", "off.mjs?gpu=maybe"]) {
			try { const m = await import("./" + file); m.setup(161, 162, 163); console.log(file, m.multiply().data[5]); }
			catch (err) { console.log(file, err.message); }
		}`)} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := node(t, filepath.Join(dir, "main.mjs"))
	const works, missing = " 972", " no graphics card for this program: Node has no WebGPU"
	want := strings.Join([]string{"ready", "off.mjs" + works, "ready", "auto.mjs" + works, "on.mjs" + missing, "off.mjs?gpu=on" + missing,
		"ready", "on.mjs?gpu=off" + works, `off.mjs?gpu=maybe gpu can be "off", "auto" or "on", not "maybe"`}, "\n")
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}

	small, err := Build(`tell("hi");`, "m.wasm")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(small.JS), "GPUBuffer") {
		t.Error("a program without matrices does not need a graphics card")
	}
}
