//go:build llvm22 || packed

package native

import (
	"bytes"
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/gpu"
	"ritual/host"
)

// needCard skips a test if there is no graphics card, or no library for it.
func needCard(t *testing.T) {
	t.Helper()
	if path, err := filepath.Abs("../wgpu_native.dll"); err == nil && os.Getenv("WGPU_NATIVE_PATH") == "" {
		if _, err := os.Stat(path); err == nil {
			os.Setenv("WGPU_NATIVE_PATH", path)
		}
	}
	if err := gpu.Default.Open(); err != nil {
		t.Skip(err)
	}
}

// onCard runs a program in the host with the card.
func onCard(t *testing.T, wasm []byte) (string, string) {
	t.Helper()
	var out bytes.Buffer
	p, err := host.Load(context.Background(), wasm, host.Options{Stdout: &out, Accelerator: gpu.Default, AlwaysAccelerate: true})
	if err != nil {
		return out.String(), err.Error()
	}
	p.Close()
	return out.String(), ""
}

var counts = regexp.MustCompile(`card: (\d+) chants, (\d+) operations, (\d+) multiplications, (\d+) taken back\n$`)

// withCard runs it natively, and returns what the card has done.
func withCard(t *testing.T, wasm []byte, opts Options, args ...string) (out, bad string, did []string) {
	t.Helper()
	opts.count = true
	out, bad = natively(t, wasm, opts, args...)
	if m := counts.FindStringSubmatch(out); m != nil {
		return strings.TrimSuffix(out, m[0]), bad, m[1:]
	}
	return out, bad, nil
}

var numbers = regexp.MustCompile(`-?\d+(\.\d+)?(e[-+]?\d+)?`)

// compareNear is compare for numbers from the card, which may be a bit different each time.
func compareNear(t *testing.T, got, gotErr, want, wantErr string) {
	t.Helper()
	if gotErr != wantErr {
		t.Errorf("the error is %q instead of %q", gotErr, wantErr)
	}
	a, b := strings.Split(got, "\n"), strings.Split(want, "\n")
	if len(a) != len(b) {
		t.Fatalf("%d lines instead of %d:\n%s", len(a), len(b), got)
	}
	for i := range a {
		x, y := numbers.FindAllString(a[i], -1), numbers.FindAllString(b[i], -1)
		same := len(x) == len(y) && numbers.ReplaceAllString(a[i], "#") == numbers.ReplaceAllString(b[i], "#")
		for k := 0; same && k < len(x); k++ {
			p, _ := strconv.ParseFloat(x[k], 64)
			q, _ := strconv.ParseFloat(y[k], 64)
			same = math.Abs(p-q) <= 2e-3*max(1, math.Abs(p), math.Abs(q))
		}
		if !same {
			t.Fatalf("line %d of %d differs:\n  native: %q\n  host:   %q", i+1, len(a), a[i], b[i])
		}
	}
}

// cardProgram compiles one, and gives the arguments that it needs.
func cardProgram(t *testing.T, name string) (wasm []byte, args []string) {
	t.Helper()
	src, err := os.ReadFile("../compiler/testdata/" + name + ".rit")
	if err != nil {
		t.Fatal(err)
	}
	if name == "owed" { // otherwise it only has rituals
		src = append(src, "\ntell(result());\ntell(result());\n"...)
	}
	wasm, err = compiler.Compile(string(src))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(src, []byte("behold(")) {
		args = []string{"-picture", filepath.Join(t.TempDir(), "shown.png")}
	}
	return wasm, args
}

var cardPrograms = []string{"drawing", "learning", "near", "nests", "owed", "packed", "rays", "shapes", "triangles"}

func TestCard(t *testing.T) {
	needCard(t)
	for _, name := range cardPrograms {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wasm, args := cardProgram(t, name)
			want, wantErr := onCard(t, wasm)
			got, gotErr, did := withCard(t, wasm, Options{GPU: "on", eager: true}, args...)
			compareNear(t, got, gotErr, want, wantErr)
			if did == nil || did[0] == "0" && did[1] == "0" {
				t.Errorf("the card has done nothing: %v", did)
			}
			t.Log(did)
		})
	}
}

// What the card cannot do is done again, and errors come from where they belong.
func TestUndone(t *testing.T) {
	needCard(t)
	t.Parallel()
	wasm, _, err := compiler.CompileFile("testdata/undone.rit")
	if err != nil {
		t.Fatal(err)
	}
	want, wantErr := inHost(t, wasm, nil)
	for _, eager := range []bool{false, true} {
		got, gotErr, _ := withCard(t, wasm, Options{GPU: "on", eager: eager})
		compareNear(t, got, gotErr, want, wantErr)
	}
	if !strings.Contains(wantErr, "beyond the end") {
		t.Error(wantErr)
	}
	src, err := os.ReadFile("testdata/undone.rit")
	if err != nil {
		t.Fatal(err)
	}
	begin, _, _ := strings.Cut(string(src), "// An error comes")
	if wasm, err = compiler.Compile(begin); err != nil {
		t.Fatal(err)
	}
	if _, _, did := withCard(t, wasm, Options{GPU: "on"}); did == nil || did[3] == "0" {
		t.Errorf("nothing was taken back: %v", did)
	}
}

// Whatever is faster, the results are those of the processor.
func TestCardIfFaster(t *testing.T) {
	needCard(t)
	for _, name := range cardPrograms {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wasm, args := cardProgram(t, name)
			want, wantErr := inHost(t, wasm, nil)
			got, gotErr, did := withCard(t, wasm, Options{GPU: "auto", eager: true}, args...)
			compareNear(t, got, gotErr, want, wantErr)
			t.Log(did)
		})
	}
}

// Whatever reads a value gets what the card has of it, also C and what multiplies matrices.
func TestNewest(t *testing.T) {
	needCard(t)
	t.Parallel()
	wasm, _, err := compiler.CompileFile("testdata/newest.rit")
	if err != nil {
		t.Fatal(err)
	}
	with := []string{"testdata/newest.c"}
	want, wantErr := natively(t, wasm, Options{With: with})
	for _, opts := range []Options{{GPU: "on"}, {GPU: "on", eager: true}, {GPU: "auto", eager: true}} {
		opts.With = with
		got, gotErr, did := withCard(t, wasm, opts)
		compareNear(t, got, gotErr, want, wantErr)
		if opts.GPU == "on" && (did == nil || did[0] == "0" || did[2] == "0" && did[1] == "0") {
			t.Errorf("the card has done nothing: %v", did)
		}
	}
}
