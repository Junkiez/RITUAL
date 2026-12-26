//go:build windows || !cgo

package gpu

import (
	"context"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"ritual/compiler"
	"ritual/host"
)

// chantPrograms reads the programs in testdata, by title. What they start with has none.
func chantPrograms(t *testing.T) map[string][]string {
	text, err := os.ReadFile("testdata/chants.txt")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for i, part := range strings.Split(strings.ReplaceAll(string(text), "\r", ""), "\n==== ") {
		title := ""
		if i > 0 {
			title, part, _ = strings.Cut(part, "\n")
		}
		out[title] = strings.Split(strings.TrimSuffix(part, "\n"), "\n--\n")
	}
	return out
}

// both runs a program on the processor and on the card, which has to do every chant.
func both(t *testing.T, c *Card, src string) (results [2]string, faults int) {
	t.Helper()
	wasm, err := compiler.Compile(src)
	if err != nil {
		t.Errorf("%s\n%v", src, err)
		return
	}
	for i, opts := range []host.Options{{}, {Accelerator: watching{c, &faults}, AlwaysAccelerate: true}} {
		opts.Stdout = &strings.Builder{}
		p, err := host.Load(context.Background(), wasm, opts)
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Call(context.Background(), "result")
		p.Close()
		if err != nil {
			results[i] = "failed: " + err.Error()
		} else {
			results[i] = fmt.Sprint(v)
		}
	}
	return results, faults
}

type watching struct {
	*Card
	faults *int
}

func (w watching) Chant(ctx context.Context, job *host.Chant) bool {
	lastError = nil
	ok := w.Card.Chant(ctx, job)
	if job.Fault {
		*w.faults++
	} else if !ok {
		*w.faults = 1000
		fmt.Println(job.Code, lastError)
	}
	done++
	return ok
}

var done int

// near compares two texts, with some room for the numbers.
func near(a, b string) string {
	x, y := split(a), split(b)
	if len(x) != len(y) {
		return "they have another shape"
	}
	for i := range x {
		var p, q float64
		if x[i] == y[i] {
			continue
		}
		if n, _ := fmt.Sscan(x[i], &p); n == 1 {
			if n, _ := fmt.Sscan(y[i], &q); n == 1 && math.Abs(p-q) <= 1e-3+2e-3*math.Abs(p) {
				continue
			}
		}
		return fmt.Sprintf("%s is %s: ...%s", x[i], y[i], strings.Join(y[max(i-8, 0):i+1], " "))
	}
	return ""
}

func split(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune("[]{},: \n", r) })
}

func TestChants(t *testing.T) {
	c, programs := open(t), chantPrograms(t)
	world := programs[""][0] + "\n"
	for _, src := range slices.Concat(programs["The card does it"], programs["Rounds add to the same places"], programs["Pictures"]) {
		before := done
		got, faults := both(t, c, world+src+"\nreveal ritual result(): words { give shown(); }")
		if diff := near(got[0], got[1]); diff != "" || strings.HasPrefix(got[0], "failed") {
			t.Errorf("%s\n%s", src, diff)
		}
		if faults > 0 || done == before {
			t.Errorf("%s\nthe card did not do it: %d %d", src, faults, done-before)
		}
	}
}

// What the card cannot do right is left to the processor, which then does what it always does.
func TestChantFaults(t *testing.T) {
	c, programs := open(t), chantPrograms(t)
	world := programs[""][0] + "\n"
	for _, src := range programs["Something only the processor can deal with, in a ritual"] {
		got, faults := both(t, c, world+"ritual go() { "+src+" }\nreveal ritual result(): words { go(); give shown(); }")
		if got[0] != got[1] || faults != 1 {
			t.Errorf("%s: %d\n%s", src, faults, near(got[0], got[1]))
		}
	}
	for _, src := range programs["The same, outside of one"] {
		got, faults := both(t, c, world+src+"\nreveal ritual result(): words { give shown(); }")
		if got[0] != got[1] || faults != 1 {
			t.Errorf("%s: %d\n%s", src, faults, near(got[0], got[1]))
		}
	}
	// Without a fault, but the order matters or a number has a fraction.
	for _, src := range programs["Not even tried"] {
		before := done
		got, _ := both(t, c, world+src+"\nreveal ritual result(): words { give shown(); }")
		if got[0] != got[1] || done != before {
			t.Errorf("%s: %d\n%s", src, done-before, near(got[0], got[1]))
		}
	}
}

// A chant can take long, but it ends with its call.
func TestChantStops(t *testing.T) {
	c := open(t)
	wasm, err := compiler.Compile(`immortal out = float[1 << 20];
reveal ritual long() { @gpu chant (immortal i := range(1 << 20)) { mortal x: float = i; chant (immortal j := range(1000000)) x = Math.sin(x) + 1; out[i] = x; } }
reveal ritual short(): float { @gpu chant (immortal i := range(100)) out[i] = i; give out[99]; }`)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{Accelerator: c, AlwaysAccelerate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := p.Call(ctx, "long"); err == nil {
		t.Error("it did not stop")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("it took %v to stop", took)
	} else {
		t.Log(took)
	}
}
