package compiler

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"

	"ritual/host"
)

// The compiler in Ritual, in the folder "self", has to do the same as this one.

func loadSelf(t *testing.T, file string) *host.Program {
	t.Helper()
	wasm, _, err := CompileFile(file)
	if err != nil {
		t.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

var kindNames = map[tokenKind]string{tEOF: "End", tIdent: "Name", tKeyword: "Keyword", tNumber: "Number", tString: "Words", tTemplate: "Template", tPunct: "Mark"}

// sameTokens compares tokens with those that the lexer in Ritual gave.
func sameTokens(want []token, got any) error {
	list := got.([]any)
	if len(list) != len(want) {
		return fmt.Errorf("%d tokens instead of %d", len(list), len(want))
	}
	place := func(p Pos) string { return fmt.Sprint(p.Line, ":", p.Col, " in ", p.File) }
	for i, w := range want {
		g := list[i].(map[string]any)
		pos := g["pos"].(map[string]any)
		at := fmt.Sprint(pos["line"], ":", pos["col"], " in ", pos["file"])
		a := fmt.Sprintf("%s %q %v %q %v at %s", kindNames[w.kind], w.text, w.num, string(utf16.Decode(w.str)), w.nl, place(w.pos))
		b := fmt.Sprintf("%s %q %v %q %v at %s", g["kind"], g["text"], g["num"], g["value"], g["newLine"], at)
		if a != b {
			return fmt.Errorf("token %d is\n%s instead of\n%s", i, b, a)
		}
		parts := g["parts"].([]any)
		if len(parts) != len(w.parts) {
			return fmt.Errorf("token %d has %d parts instead of %d", i, len(parts), len(w.parts))
		}
		for j, part := range w.parts {
			p := parts[j].(map[string]any)
			if p["hole"] != (part.toks != nil) || p["text"] != string(utf16.Decode(part.str)) {
				return fmt.Errorf("part %d of token %d is %v", j, i, p)
			}
			if err := sameTokens(part.toks, p["tokens"]); err != nil {
				return fmt.Errorf("in a hole of token %d: %w", i, err)
			}
		}
	}
	return nil
}

func compareTokens(p *host.Program, src string) error {
	var want []token
	problem := ""
	func() {
		defer func() {
			if e, ok := recover().(*Error); ok {
				problem = fmt.Sprintf("%d:%d %s", e.Pos.Line, e.Pos.Col, e.Msg)
			}
		}()
		want = tokenize(src, 3)
	}()
	got, err := p.Call(context.Background(), "tokenize", src, 3)
	var f *host.Falter
	if errors.As(err, &f) {
		r := f.Reason.(map[string]any)
		pos := r["pos"].(map[string]any)
		if text := fmt.Sprintf("%v:%v %v", pos["line"], pos["col"], r["text"]); text != problem {
			return fmt.Errorf("it says %q instead of %q", text, problem)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if problem != "" {
		return fmt.Errorf("it does not say %q", problem)
	}
	return sameTokens(want, got)
}

// ritualFiles returns all programs in this repository.
func ritualFiles(t *testing.T) map[string]string {
	out := map[string]string{}
	filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".rit") {
			text, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out[path] = string(text)
		}
		return nil
	})
	if len(out) < 10 {
		t.Fatal("where are the programs?")
	}
	return out
}

func TestSelfLexer(t *testing.T) {
	p := loadSelf(t, "../self/lexer.rit")
	for _, src := range []string{
		"", "\uFEFFtell(1)", "0x1F 0b101 0o17 0XfF 0x_f 1_000 .5 5. 1e3 1.5E-7 1e999 0x 0b2", "0b2", "0o8", "0xg", "1e", "1e+", "3px", "3é", "0xFFFFFFFFFFFFFFFF", "0x1FFFFFFFFFFFFFFFF", "0o1777777777777777777777", "0o2777777777777777777777",
		"9007199254740993 0x20000000000001 123456789012345678901234567890 0.1 1e-320", `"a\n\t\x41\u0042\u{1F608}\q\\\"\0" 'b'`, `"\u{D83D}"`, `"\uD83D\uDE08"`, `"\x4"`, `"\u12"`, `"\u{}"`, `"\u{110000}"`, `"\u{12"`, `"\u{zz}"`, `"abc`, "\"a\nb\"", "\"a\\\nb\" x", "\"a\\\r\nb\" x", `"\`,
		"`a${1 + {x: `n${2}`}}b` c", "`a${", "`a${1", "`a", "`\r\n\n`  x", "`$ {a}$`", "/* a\nb */ x", "/* never", "// end", "a // b\nc", "é ñx 变量 x² ٣ a٣", "§", "\x7f", "\u00a0", "×", "\x01", "\u200b", "😈", "a😈", "\"😈\" x", "€", "\\",
		"function", "call relic string boolean", "a>>>=b>>>c**=d|>e:=f<>g??h!==i", "$a _b", "summon spirit divine is", "x\ty\r\nz",
	} {
		if err := compareTokens(p, src); err != nil {
			t.Errorf("%q: %v", src, err)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	bits := strings.Split("` ${ } { \" ' \\ \n /* */ // 0x 1e . 9 _ é 😈 \r\n \\u{ \\x \\u § => >>> @ # $ function", " ")
	for path, src := range ritualFiles(t) {
		if err := compareTokens(p, src); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		runes := []rune(src)
		for range 40 { // a piece of it with something wrong
			from := r.IntN(len(runes))
			piece := runes[from:min(len(runes), from+r.IntN(300))]
			at := r.IntN(len(piece) + 1)
			broken := string(piece[:at]) + bits[r.IntN(len(bits))] + string(piece[at:])
			if err := compareTokens(p, broken); err != nil {
				t.Fatalf("%q: %v", broken, err)
			}
		}
	}
}

func TestSelfUnicode(t *testing.T) {
	src := `summon { isLetter, isDigit } from "./unicode.rit";
reveal ritual kinds(from, to): byte[] { immortal out: byte[] = []; chant (immortal c := range(from, to)) out.push((isLetter(c) ? 1 : 0) + (isDigit(c) ? 2 : 0)); give out; }`
	tables, err := os.ReadFile("../self/unicode.rit")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "main.rit")
	os.WriteFile(filepath.Join(dir, "unicode.rit"), tables, 0o644)
	os.WriteFile(file, []byte(src), 0o644)
	p := loadSelf(t, file)
	got, err := p.Call(context.Background(), "kinds", 0, unicode.MaxRune+1)
	if err != nil {
		t.Fatal(err)
	}
	for r, k := range got.([]byte) {
		want := byte(0)
		if unicode.IsLetter(rune(r)) {
			want++
		}
		if unicode.IsDigit(rune(r)) {
			want += 2
		}
		if k != want {
			t.Fatalf("U+%04X is %d, not %d; run: go run ./self/unicode self/unicode.rit", r, k, want)
		}
	}
}

func BenchmarkSelfLexer(b *testing.B) {
	wasm, _, err := CompileFile("../self/lexer.rit")
	if err != nil {
		b.Fatal(err)
	}
	p, err := host.Load(context.Background(), wasm, host.Options{})
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	text, _ := os.ReadFile("../self/lexer.rit")
	b.Run("Ritual", func(b *testing.B) {
		for b.Loop() {
			if _, err := p.Call(context.Background(), "tokenize", string(text), 0); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Go", func(b *testing.B) {
		for b.Loop() {
			tokenize(string(text), 0)
		}
	})
}
