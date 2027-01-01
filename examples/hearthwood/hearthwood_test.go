package hearthwood

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ritual/compiler"
	"ritual/host"
)

type writer func(string)

func (w writer) Write(b []byte) (int, error) { w(string(b)); return len(b), nil }

// Every program in tests/ that finishes says how many checks have passed, or is doomed.
func TestSuites(t *testing.T) {
	files, _ := filepath.Glob("tests/*.rit")
	helpers := map[string]bool{"check": true, "hands": true}
	ran := 0
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".rit")
		if helpers[name] {
			continue
		}
		ran++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			wasm, _, err := compiler.CompileFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			p, err := host.Load(context.Background(), wasm, host.Options{Stdout: &out})
			if err != nil {
				t.Fatalf("%v\n%s", err, out.String())
			}
			p.Close()
			if !strings.Contains(out.String(), name+": ") || !strings.Contains(out.String(), " checks passed") {
				t.Errorf("it never finished:\n%s", out.String())
			}
		})
	}
	if ran < 6 {
		t.Errorf("only %d suites", ran)
	}
}

// page stands for page.js.
type page struct {
	down, typed []string
	mouse       []float32
	kept        map[string][]byte
	played      map[string]bool
}

func (p *page) funcs() map[string]any {
	return map[string]any{
		"held":   func() []string { return p.down },
		"typed":  func() []string { out := p.typed; p.typed = nil; return out },
		"mouse":  func() []float32 { out := append([]float32{}, p.mouse...); p.mouse[3] = 0; return out },
		"wheel":  func() float64 { return 0 },
		"size":   func() []float32 { return []float32{480, 270} },
		"chance": func() float64 { return 0.5 },
		"play":   func(name string, loud float64) { p.played[name] = true },
		"music":  func(name string, loud float64) { p.played["music "+name] = true },
		"keep":   func(name string, bytes []byte) { p.kept[name] = append([]byte{}, bytes...) },
		"kept":   func(name string) []byte { return p.kept[name] },
		"lose":   func(name string) { delete(p.kept, name) },
	}
}

// The program of the page, from the title into a new game, and back again.
func TestPage(t *testing.T) {
	t.Parallel()
	wasm, _, err := compiler.CompileFile("hearthwood.rit")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := &page{mouse: make([]float32, 4), kept: map[string][]byte{}, played: map[string]bool{}}
	open := func() *host.Program {
		g, err := host.Load(ctx, wasm, host.Options{Funcs: p.funcs(), Stdout: writer(func(s string) { t.Log(s) })})
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := open()
	draw := func(pictures int) {
		t.Helper()
		for range pictures {
			if _, err := g.Call(ctx, "draw", 1.0/60); err != nil {
				t.Fatal(err)
			}
		}
	}
	click := func(x, y float32) {
		p.mouse[0], p.mouse[1], p.mouse[3] = x, y, 1
		draw(2)
	}
	draw(3)
	if !p.played["music title"] {
		t.Error("the title has no music")
	}
	click(300, 128) // "Begin" of the first one
	p.typed = []string{"4", "2"}
	draw(1)
	p.typed = []string{"enter"}
	draw(4)
	if len(p.kept["game0"]) == 0 {
		t.Fatal("a new game is not saved")
	}
	first := len(p.kept["game0"])
	p.down = []string{"s"}
	draw(90)
	p.down = nil
	if !p.played["music day"] || !p.played["step"] && !p.played["step_soft"] {
		t.Errorf("only these were heard: %v", p.played)
	}
	p.typed = []string{"escape"}
	draw(2)
	click(240, 127) // "Save and leave"
	draw(3)
	if len(p.kept["game0"]) == first {
		t.Error("leaving does not save")
	}
	g.Close()

	// another day: it is still there, and can be deleted
	g = open()
	defer g.Close()
	draw(2)
	click(288, 128) // "Go on"
	draw(4)
	delete(p.played, "music title")
	draw(2)
	if p.played["music title"] {
		t.Error("the saved game does not open")
	}
	if _, err := g.Call(ctx, "leave"); err != nil {
		t.Fatal(err)
	}
}

// The other program makes every sound that the game asks for.
func TestSounds(t *testing.T) {
	t.Parallel()
	wasm, _, err := compiler.CompileFile("sounds.rit")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p, err := host.Load(ctx, wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	loud := func(ritual, name string) {
		t.Helper()
		v, err := p.Call(ctx, ritual, name)
		if err != nil {
			t.Fatal(err)
		}
		var most float32
		for _, x := range v.([]float32) {
			most = max(most, x, -x)
		}
		if most < 0.03 || most > 1 {
			t.Errorf("%s: %v at its loudest", name, most)
		}
	}
	names, err := p.Call(ctx, "names")
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	switch list := names.(type) {
	case []string:
		for _, n := range list {
			known[n] = true
		}
	case []any:
		for _, n := range list {
			known[n.(string)] = true
		}
	}
	for n := range known {
		loud("soundOf", n)
	}
	for _, n := range []string{"title", "day", "night", "home", "snow", "desert", "cave", "boss"} {
		loud("musicOf", n)
	}
	for _, n := range asked(t) {
		if !known[n] {
			t.Errorf("the game plays %q, which is no sound", n)
		}
	}
}

// asked finds all sounds that are named in the code of the game.
func asked(t *testing.T) []string {
	var out []string
	for _, pattern := range []string{"play/*.rit", "ui/*.rit"} {
		files, _ := filepath.Glob(pattern)
		for _, file := range files {
			code, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range regexp.MustCompile(`\b(?:sound|soundAt)\(g, "(\w+)"[,)]`).FindAllStringSubmatch(string(code), -1) {
				out = append(out, m[1])
			}
		}
	}
	if len(out) < 60 {
		t.Errorf("only %d sounds found", len(out))
	}
	return out
}
