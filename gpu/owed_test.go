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

// The program does not wait for totals either, until it looks at them; see compiler/owed.go.
func TestOwed(t *testing.T) {
	c := open(t)
	const world = `
immortal N = 300;
immortal field: float[] = range(N).map(i => i * 0.5);
immortal counts: int[] = range(N);
immortal places: float3[] = range(N).map(i => float3(i, 1, 2));
immortal out = float[N];
mortal all: number = 0;
mortal many: int = 0;
ritual change(by: float) { @gpu chant (immortal i := range(N)) out[i] = out[i] * 0.5 + field[i] * by; }
ritual busy(): number { mortal s = 0; chant (mortal i = 0; i < 100; i++) s += i; give s; }
ritual bad(n: int): int falters words { ask (n % 5 === 4) falter "five"; give n; }
`
	const start = "mortal s = 1; mortal n: int = 5; mortal v = float3(1, 2, 3); mortal f: float = 0.25;\n"
	const sums = "@gpu chant (immortal i := range(N)) { s += field[i] + k; n -= counts[i] * big; v += places[i]; f += out[i]; }\n"
	for _, tt := range []struct {
		name, body string
		sent       bool
	}{
		{"others in between", start + sums + `change(1); change(k); change(2); give ` + "`${s} ${n} ${v} ${f}`;", true},
		{"the same totals", start + sums + `change(2); @gpu chant (immortal i := range(N)) { s += out[i]; n += 1; } change(3); s *= 2; change(1); change(2); give ` + "`${s} ${n} ${v} ${f}`;", true},
		{"at once", start + sums + "give `${s} ${n} ${v} ${f}`;", false},
		{"never", start + sums + "change(1); change(k); give `${out[5]}`;", true},
		{"in a loop", start + `chant (immortal j := range(3)) { ` + sums + ` change(j); busy(); ask (j === 1) continue; busy(); } give ` + "`${s} ${n} ${v} ${f}`;", true},
		{"left early", start + `chant (yes) { ` + sums + ` change(1); busy(); ask (busy() > 3) banish; busy(); } give ` + "`${s} ${n} ${v} ${f}`;", true},
		{"cleanup", start + "mortal said = \"\"; { bury { said = `${s}`; } " + sums + "change(1); busy(); } give `${said} ${s} ${n}`;", false},
		{"one that falters", start + "" + sums + "change(1); busy(); immortal x = bad(k) salvage 3; change(2); busy(); immortal y = bad(k + 1) salvage (w) { give `${w} ${s}`; }; give `${x} ${y} ${s} ${n}`;", true},
		{"global", `@gpu chant (immortal i := range(N)) { all += field[i]; many += counts[i] * big; }
			@gpu chant (immortal i := range(N)) out[i] = i * k;
			@gpu chant (immortal i := range(N)) all += out[i];
			@gpu chant (immortal i := range(N)) out[i] += 1;
			busy(); give ` + "`${all} ${many}`;", true},
		{"one inside of another", `ritual deep(n: int): number { mortal s = 0; @gpu chant (immortal i := range(N)) s += field[i] * n; ask (n > 0) change(deep(n - 1) / 1000); give s; }
			give ` + "`${deep(5)} ${out[7]}`;", true},
		{"waiting", start + sums + "change(1); busy(); slumber(1); @gpu chant (immortal i := range(N)) s += out[i]; change(3); busy(); give `${s} ${n} ${v} ${f}`;", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			body, more := tt.body, ""
			if strings.HasPrefix(body, "ritual ") {
				more, body, _ = strings.Cut(body, "\n")
			}
			src := world + more + "\nritual step(k: int, big: int): words { " + body + " }\n"
			// A large number is too much for the card.
			src += "reveal ritual result(): words { mortal said = \"\"; chant (immortal k := range(12)) said += step(k, k === 9 ? 100000000 : 1) + \"\\n\"; give said; }\n"
			wasm, err := compiler.Compile(src)
			if err != nil {
				t.Fatal(err)
			}
			var results [2]string
			owed := 0
			for i, opts := range []host.Options{{}, {Accelerator: owing{c, &owed}, AlwaysAccelerate: true}} {
				p, err := host.Load(context.Background(), wasm, opts)
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					v, err := p.Call(context.Background(), "result")
					results[i] += fmt.Sprint(v, " ", err, "\n")
				}
				p.Close()
			}
			if diff := near(results[0], results[1]); diff != "" {
				t.Errorf("%s\n%s\n%s", diff, results[0], results[1])
			}
			if (owed > 3) != tt.sent {
				t.Errorf("%d totals were owed\n%s", owed, results[0])
			}
			if n := len(c.chants.sent); n > 0 {
				t.Errorf("%d are left", n)
			}
		})
	}
}

type owing struct {
	*Card
	owed *int
}

func (w owing) Chant(ctx context.Context, job *host.Chant) bool {
	ok := w.Card.Chant(ctx, job)
	if job.Held != nil {
		*w.owed++
	}
	return ok
}
