//go:build windows || !cgo

package gpu

import (
	"context"
	"reflect"
	"strings"
	"sync"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

// Lists stay on the card between chants; see host/cards.go.
func TestLists(t *testing.T) {
	c, programs := open(t), chantPrograms(t)
	world := programs[""][0] + "\n"
	for i, src := range programs["Lists stay on the card"] {
		if wasm, err := compiler.Compile(world + src); err != nil || wasm == nil {
			t.Errorf("%d: %s\n%v", i, src, err)
			continue
		}
		before := done
		got, faults := both(t, c, world+src+"\nreveal ritual result(): words { give shown(); }")
		if diff := near(got[0], got[1]); diff != "" || strings.HasPrefix(got[0], "failed") {
			t.Errorf("%d: %s\n%s\n%s", i, src, diff, got[1][:min(len(got[1]), 200)])
		} else if faults > 0 || done < before+2 {
			t.Errorf("%d: %s: %d chants on the card, %d faults", i, src, done-before, faults)
		}
	}
}

// counting notes what goes to the card and back.
type counting struct {
	*Card
	sent, read, chants int
}

func (c *counting) Chant(ctx context.Context, job *host.Chant) bool {
	c.chants++
	for _, l := range job.Lists {
		c.sent += len(l.Data)
	}
	return c.Card.Chant(ctx, job)
}

func (c *counting) Read(held any, to []byte) error {
	c.read += len(to)
	return c.Card.Read(held, to)
}

func start(t *testing.T, card host.Accelerator, src string, funcs map[string]any) *host.Program {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{Accelerator: card, AlwaysAccelerate: true, Funcs: funcs, Stdout: &strings.Builder{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

func call(t *testing.T, p *host.Program, name string, args ...any) any {
	t.Helper()
	v, err := p.Call(context.Background(), name, args...)
	if err != nil {
		t.Fatal(name, err)
	}
	return v
}

func TestListsAreNotCopied(t *testing.T) {
	c := &counting{Card: open(t)}
	p := start(t, c, `immortal place = float[1000]; immortal speed: float[] = range(1000); immortal shown = int[1000];
reveal ritual step() { @gpu chant (immortal i, v of speed) place[i] += v; @gpu chant (immortal i, x of place) shown[i] = x; }
reveal ritual picture(): int[] { give shown; }
reveal ritual size(): number { give place.length + shown.length; }
reveal ritual first(): float { give place[1]; }`, nil)
	for range 10 {
		call(t, p, "step")
	}
	call(t, p, "size")
	if c.sent != 12000 || c.read != 0 || c.chants != 20 {
		t.Error("after some steps:", c.sent, c.read, c.chants)
	}
	if v := call(t, p, "picture").([]int32); v[3] != 30 {
		t.Error(v[:5])
	}
	if c.read != 4000 {
		t.Error("the picture took", c.read)
	}
	if call(t, p, "picture"); c.read != 4000 {
		t.Error("the same picture took", c.read)
	}
	if v := call(t, p, "first"); v != 10.0 {
		t.Error(v)
	}
	call(t, p, "step")
	if c.sent != 12000 || c.read != 8000 {
		t.Error("in the end:", c.sent, c.read)
	}
}

// Go functions and timers run other rituals in the middle of one.
func TestListsInBetween(t *testing.T) {
	c := open(t)
	var p *host.Program
	p = start(t, c, `summon ritual back();
summon ritual show(list: float[]): number;
immortal out = float[100];
reveal ritual go() { @gpu chant (immortal i := range(100)) out[i] = out[i] + 1; }
reveal ritual outer(): number { go(); mortal sum = out[0]; chant (immortal i := range(3)) { back(); sum = sum * 10 + out[0]; out[0] += 1; } give sum; }
reveal ritual given(): number { go(); give show(out); }
immortal flags = [no, yes, no];
reveal ritual signs(): thuth[] { @gpu chant (immortal i := range(3)) flags[i] = i === 1 || !flags[i]; give flags; }
ritual later() { chant (immortal i := range(3)) { slumber(5); go(); } }
mortal last = 0; mortal wrong = 0;
ritual watch() { slumber(1); chant (mortal i = 0; i < 20000000; i++) { immortal x = out[5]; ask (x < last) wrong++; last = x; } }
reveal ritual waits(): number { coven { later(); watch(); }; give wrong * 1000 + last; }`,
		map[string]any{
			"back": func(ctx context.Context) error { _, err := p.Call(ctx, "go"); return err },
			"show": func(list []float32) float64 { return float64(list[0]) },
		})
	if v := call(t, p, "outer"); v != 1246.0 {
		t.Error(v)
	}
	for i := range 2 { // whatever the type is called outside
		if v := call(t, p, "signs"); !reflect.DeepEqual(v, []any{i == 0, true, i == 0}) {
			t.Error(v)
		}
	}
	if v := call(t, p, "given"); v != 8.0 {
		t.Error(v)
	}
	if v := call(t, p, "waits"); v != 8.0 {
		t.Error(v)
	}
}

// broken is a card that fails when it should give something back.
type broken struct{ *Card }

func (b broken) Read(held any, to []byte) error { return context.DeadlineExceeded }

func TestListsLost(t *testing.T) {
	p := start(t, broken{open(t)}, `immortal out = float[100];
reveal ritual go() { @gpu chant (immortal i := range(100)) out[i] = out[i] + 1; }
reveal ritual look(): float { give out[0]; }`, nil)
	call(t, p, "go")
	for range 2 {
		if v, err := p.Call(context.Background(), "look"); err == nil || !strings.Contains(err.Error(), "only there") {
			t.Error(v, err)
		}
	}
}

func TestListsOfSeveral(t *testing.T) {
	c := open(t)
	var all sync.WaitGroup
	for n := range 6 {
		p := start(t, c, `immortal out: int[] = range(5000);
reveal ritual go(by: int) { @gpu chant (immortal i := range(5000)) out[i] = out[i] + by; }
reveal ritual look(): int { give out[7]; }`, nil)
		all.Go(func() {
			for range 20 {
				if _, err := p.Call(context.Background(), "go", n); err != nil {
					t.Error(err)
				}
			}
			if v, err := p.Call(context.Background(), "look"); err != nil || v != float64(7+20*n) {
				t.Error(n, v, err)
			}
		})
	}
	all.Wait()
}
