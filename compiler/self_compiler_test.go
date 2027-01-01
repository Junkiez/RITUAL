package compiler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"ritual/gpu/shader"
	"ritual/host"
)

// compileSelf compiles a program with the compiler in Ritual. The first file is the main one.
func compileSelf(p *host.Program, files []selfFile, killable bool) (wasm []byte, warnings []string, problem string, err error) {
	var given []any
	for _, f := range files {
		given = append(given, map[string]any{"path": f.Path, "text": f.Text})
	}
	res, err := p.Call(context.Background(), "compile", given, killable, regionsAlways)
	var f *host.Falter
	if errors.As(err, &f) {
		m := f.Reason.(map[string]any)
		where := m["path"].(string)
		if where != "" {
			where += ":"
		}
		return nil, nil, fmt.Sprintf("%s%v:%v: %s", where, m["line"], m["col"], m["text"]), nil
	}
	if err != nil {
		return nil, nil, "", err
	}
	out := res.(map[string]any)
	for _, w := range out["warnings"].([]any) {
		warnings = append(warnings, w.(string))
	}
	return out["wasm"].([]byte), warnings, "", nil
}

// wrapperTexts are the lines in a module by the compiler in Ritual that stand for files.
var wrapperTexts = strings.NewReplacer(
	"//$ loader.js\n", strings.Replace(loaderJS, "export async function load", "async function load", 1),
	"//$ formats.js\n", strings.Replace(formatsJS, "export const formats", "const formats", 1),
	"//$ safetensors.js\n", strings.Replace(safetensorsJS, "export const safetensors", "const safetensors", 1),
	"//$ webgpu.js\n", strings.Replace(shader.Fill(webgpuJS), "export const webgpu", "const webgpu", 1),
)

// compareWrappers reports a difference between the JavaScript or the typings of both.
func compareWrappers(p *host.Program, files []selfFile, wasmFile string, want Output) error {
	var given []any
	for _, f := range files {
		given = append(given, map[string]any{"path": f.Path, "text": f.Text})
	}
	res, err := p.Call(context.Background(), "wrap", given, wasmFile)
	if err != nil {
		return err
	}
	got := res.(map[string]any)
	if js := wrapperTexts.Replace(got["js"].(string)); js != string(want.JS) {
		return fmt.Errorf("the module is\n%.1500s\ninstead of\n%.1500s", js, want.JS)
	}
	if types := got["types"].(string); types != string(want.Types) {
		return fmt.Errorf("the typings are\n%s\ninstead of\n%s", types, want.Types)
	}
	return nil
}

// compareCompilers reports a difference between the results of both compilers.
func compareCompilers(p *host.Program, files []selfFile, killable bool) error {
	got, warnings, problem, err := compileSelf(p, files, killable)
	if err != nil {
		return err
	}
	const wasmFile = "a prögram#1.wasm"
	want, err := build(filepath.FromSlash(files[0].Path), files[0].Text, wasmFile, killable)
	wrong := ""
	if err != nil {
		wrong = filepath.ToSlash(err.Error())
	}
	if problem = filepath.ToSlash(problem); problem != wrong {
		return fmt.Errorf("it says %q instead of %q", problem, wrong)
	}
	for i := range want.Warnings {
		want.Warnings[i] = filepath.ToSlash(want.Warnings[i])
	}
	if !slices.Equal(warnings, want.Warnings) {
		return fmt.Errorf("it warns %q instead of %q", warnings, want.Warnings)
	}
	if !bytes.Equal(got, want.Wasm) {
		return fmt.Errorf("%s", difference(got, want.Wasm))
	}
	if err == nil && !killable {
		return compareWrappers(p, files, wasmFile, want)
	}
	return nil
}

// difference describes the first difference of two modules: the section, and the function if
// it is in the code.
func difference(got, want []byte) string {
	a, b := parts(got), parts(want)
	for i := range min(len(a), len(b)) {
		if a[i].name != b[i].name || !bytes.Equal(a[i].body, b[i].body) {
			at := 0
			for at < len(a[i].body) && at < len(b[i].body) && a[i].body[at] == b[i].body[at] {
				at++
			}
			cut := func(x []byte) []byte { return x[min(max(at-30, 0), len(x)):min(at+30, len(x))] }
			if strings.HasPrefix(a[i].name, "section 0") {
				return fmt.Sprintf("%s at %d:\ngot  %q\nwant %q", a[i].name, at, cut(a[i].body), cut(b[i].body))
			}
			return fmt.Sprintf("%s at %d:\ngot  % x\nwant % x", a[i].name, at, cut(a[i].body), cut(b[i].body))
		}
	}
	return fmt.Sprintf("%d parts instead of %d", len(a), len(b))
}

type modulePart struct {
	name string
	body []byte
}

func parts(wasm []byte) (out []modulePart) {
	number := func(b []byte) (n, size int) {
		for i, c := range b {
			n |= int(c&0x7f) << (7 * i)
			if c < 0x80 {
				return n, i + 1
			}
		}
		return n, len(b)
	}
	imports := 0
	for b := wasm[8:]; len(b) > 0; {
		id := b[0]
		n, size := number(b[1:])
		body := b[1+size : 1+size+n]
		b = b[1+size+n:]
		if id == 2 {
			imports, _ = number(body)
		}
		if id != 10 {
			out = append(out, modulePart{fmt.Sprintf("section %d", id), body})
			continue
		}
		count, size := number(body)
		body = body[size:]
		for i := range count {
			n, size := number(body)
			out = append(out, modulePart{fmt.Sprintf("function %d of %d", i+imports, count), body[size : size+n]})
			body = body[size+n:]
		}
	}
	return out
}

var summonedFile = regexp.MustCompile("from \"(\\.\\.?/[^\"]+\\.rit)\"")

// nearFiles returns a file, all others in its folder, and those in other folders that they summon.
func nearFiles(t *testing.T, path, src string) []selfFile {
	path = filepath.ToSlash(path)
	files := []selfFile{{path, src}}
	have := map[string]bool{path: true}
	add := func(other string, must bool) {
		if other = filepath.ToSlash(other); have[other] {
			return
		}
		have[other] = true
		text, err := os.ReadFile(other)
		if err == nil {
			files = append(files, selfFile{other, string(text)})
		} else if must {
			t.Fatal(err)
		}
	}
	near, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*.rit"))
	for _, other := range near {
		add(other, true)
	}
	for i := 0; i < len(files); i++ {
		for _, m := range summonedFile.FindAllStringSubmatch(files[i].Text, -1) {
			add(filepath.Join(filepath.Dir(files[i].Path), m[1]), false)
		}
	}
	return files
}

// Both compilers must make the same bytes of every program, or refuse it with the same words.
func TestSelfCompiler(t *testing.T) {
	type job struct {
		name  string
		files []selfFile
	}
	jobs := []job{{"itself", nearFiles(t, "../self/compiler.rit", ritualFiles(t)[filepath.FromSlash("../self/compiler.rit")])}}
	for _, src := range testPrograms(t) {
		jobs = append(jobs, job{fmt.Sprintf("%.300q", src), []selfFile{{"", src}}})
	}
	for path, src := range ritualFiles(t) {
		jobs = append(jobs, job{path, nearFiles(t, path, src)})
	}
	const workers = 4 // each has a compiler of its own
	var same atomic.Int64
	var all sync.WaitGroup
	for w := range workers {
		p := loadSelf(t, "../self/compiler.rit")
		all.Go(func() {
			for i := w; i < len(jobs); i += workers {
				j := jobs[i]
				err := compareCompilers(p, j.files, true)
				if err == nil {
					err = compareCompilers(p, j.files, false)
				}
				if err != nil {
					t.Errorf("%s: %v", j.name, err)
				} else {
					same.Add(1)
				}
			}
		})
	}
	all.Wait()
	t.Logf("%d the same", same.Load())
}

// Programs with a random mistake: both compilers must complain about the same thing in the
// same place.
func TestSelfCompilerMistakes(t *testing.T) {
	seed, n := uint64(1), 4000
	if s := os.Getenv("RITUAL_SEED"); s != "" {
		fmt.Sscan(s, &seed)
		n = 20000
	}
	programs := testPrograms(t)
	const workers = 4
	var bad, wrong atomic.Int64
	var all sync.WaitGroup
	for w := range workers {
		p := loadSelf(t, "../self/compiler.rit")
		all.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(w)))
			for range n / workers {
				src := damaged(r, programs)
				err := compareCompilers(p, []selfFile{{"", src}}, true)
				if err != nil {
					t.Errorf("%.600q: %v", src, err)
					if bad.Add(1) > 8 {
						return
					}
				} else if _, err := Compile(src); err != nil {
					wrong.Add(1)
				}
			}
		})
	}
	all.Wait()
	t.Logf("%d of %d refused", wrong.Load(), n)
}

// damaged returns a program in which a token is missing, doubled, or replaced by one of
// another program.
func damaged(r *rand.Rand, programs []string) string {
	for {
		src := programs[r.IntN(len(programs))]
		words := pieces.FindAllString(src, -1)
		if len(words) < 3 || len(src) > 3000 {
			continue
		}
		at := r.IntN(len(words))
		switch r.IntN(4) {
		case 0:
			words[at] = ""
		case 1:
			words[at] += " " + words[at]
		case 2:
			words[at] = words[r.IntN(len(words))]
		case 3:
			other := pieces.FindAllString(programs[r.IntN(len(programs))], -1)
			if len(other) > 0 {
				words[at] = other[r.IntN(len(other))]
			}
		}
		return strings.Join(words, "")
	}
}

var pieces = regexp.MustCompile(`\s+|\w+|"[^"\n]*"|[^\w\s]`)
