//go:build windows || !cgo

package gpu

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

// The program goes on without waiting for chants. If one of them turns out to be too much for
// the card, everything has to be as if the processor had done it at once.
func TestSent(t *testing.T) {
	c := open(t)
	const world = `
archetype Box { at: float3[], by: float, turn: float4x4 }
archetype Ball { place: float3, hits: int }
mortal push: float = 1;
mortal far: int = 7;
mortal field: float[] = range(300).map(i => i * 0.5);
immortal out = float[300];
immortal more = float[300];
immortal balls: Ball[] = range(300).map(i => evoke Ball { place: float3(i, 0, 1), hits: i });
immortal box = evoke Box { at: range(300).map(i => float3(i)), by: 2, turn: scaling(float3(2)) };
mortal said = "";
ritual moved(x: float): float { give x * 0.5 + push; }
ritual step(n: int, grow: int) {
  immortal own = n * 0.25;
  @gpu chant (immortal i := range(300)) out[i] = moved(field[i]) + own;
  push += 1;
  @gpu chant (immortal p of balls) { p.place += (box.turn @ float4(1, 2, 3, 0)).xyz * box.by; p.hits = p.hits * grow % 1000; }
  box.by = n + 3;
  box.turn = scaling(float3(n));
  @gpu chant (immortal i, x of out) more[i] = x * push + balls[i].hits + field[(i + far) % 300 + n - n];
  @gpu chant (immortal i := range(300)) out[i] = more[i] - balls[i].place.x + box.by;
  far = n;
}
ritual shown(): words { give ` + "`${sum(out)} ${sum(more)} ${balls[7]} ${balls[299].hits} ${push} ${far} ${field.length} ${said}`" + `; }
`
	for name, body := range map[string]string{
		"nothing":         `chant (immortal n := range(12)) step(n, 3);`,
		"a large number":  `chant (immortal n := range(12)) step(n, n === 9 ? 100000000 : 3);`,
		"the last one":    `chant (immortal n := range(12)) step(n, n === 11 ? 100000000 : 3);`,
		"two of them":     `chant (immortal n := range(16)) step(n, n === 9 || n === 14 ? 100000000 : 3);`,
		"another list":    `chant (immortal n := range(12)) { step(n, n === 9 ? 100000000 : 3); field = range(300).map(i => i * n); }`,
		"a change":        `chant (immortal n := range(12)) { step(n, n === 9 ? 100000000 : 3); field[n] = n; box.at[n] = float3(n); }`,
		"beyond the end":  `chant (immortal n := range(12)) { said += "."; step(n, 3); ask (n === 9) field = [1, 2, 3]; }`,
		"between":         `chant (immortal n := range(12)) { step(n, n === 9 ? 100000000 : 3); said += out[3]; }`,
		"a lot of memory": `chant (immortal n := range(40)) { step(n, n === 30 ? 100000000 : 3); immortal x = float[30000]; said = ` + "`${x.length + n}`" + `; }`,
	} {
		t.Run(name, func(t *testing.T) {
			wasm, err := compiler.Compile(world + "reveal ritual result(): words { " + body + " give shown(); }\nreveal ritual again(): words { step(3, 3); give shown(); }\n" +
				"reveal ritual quiet() { step(5, 100000000); }\nreveal ritual short() { field = [1, 2, 3]; step(5, 3); }\n")
			if err != nil {
				t.Fatal(err)
			}
			var results [2]string
			sent := 0
			for i, opts := range []host.Options{{}, {Accelerator: sending{c, &sent}, AlwaysAccelerate: true}} {
				p, err := host.Load(context.Background(), wasm, opts)
				if err != nil {
					t.Fatal(err)
				}
				for _, f := range []string{"result", "again", "quiet", "again", "short", "again"} {
					v, err := p.Call(context.Background(), f)
					results[i] += fmt.Sprint(v, " ", err, "\n")
				}
				p.Close()
			}
			if diff := near(results[0], results[1]); diff != "" {
				t.Errorf("%s\n%s\n%s", diff, results[0], results[1])
			}
			if first, _, _ := strings.Cut(results[0], "\n"); strings.Contains(first, "RangeError") != (name == "beyond the end") {
				t.Error(results[0])
			}
			if name == "nothing" && strings.Count(results[0], "RangeError") != 2 {
				t.Error(results[0])
			}
			if sent < 10 {
				t.Errorf("only %d chants went on without the program", sent)
			}
			if n := len(c.chants.sent); n > 0 {
				t.Errorf("%d are left", n)
			}
		})
	}
}

type sending struct {
	*Card
	sent *int
}

func (w sending) Chant(ctx context.Context, job *host.Chant) bool {
	ok := w.Card.Chant(ctx, job)
	if job.Sent {
		*w.sent++
	}
	return ok
}
