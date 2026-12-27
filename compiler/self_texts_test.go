package compiler

import (
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// selfTexts writes the tables of this compiler for the one in Ritual, so that both
// have the same.
func selfTexts() string {
	var b strings.Builder
	b.WriteString("// Tables of the compiler in Go. Written by its tests; do not edit:\n//   RITUAL_WRITE=1 go test ./compiler -run TestSelfTexts\n")
	list := func(name, about string, lines []string) {
		fmt.Fprintf(&b, "\n// %s\nreveal immortal %s = [\n", about, name)
		for _, l := range lines {
			b.WriteString("  " + strconv.QuoteToASCII(l) + ",\n")
		}
		b.WriteString("];\n")
	}
	funcs := func(from string, all []runtimeFunc) (lines []string) {
		for _, r := range all {
			lines = append(lines, strings.Join([]string{from, r.name, r.params, r.results, r.locals, strings.Join(strings.Fields(r.body), " ")}, "|"))
		}
		return lines
	}
	list("readyLines", "ready.rit", strings.Split(strings.ReplaceAll(readySource, "\r\n", "\n"), "\n"))
	imports := funcs("", runtimeImports)
	for _, name := range formatOrder {
		imports = append(imports, funcs(name, formatImports[name])...)
	}
	list("importLines", "What programs get from the loader: format that needs it, name, parameters, results", imports)
	list("runtimeLines", "The functions that every program has: name, parameters, results, locals and code", funcs("", runtimeFuncs))
	var ops []string
	for name, o := range opcodes {
		ops = append(ops, fmt.Sprintf("%s|%s|%d|%s", name, hex.EncodeToString(o.code), o.kind, hex.EncodeToString(o.raw)))
	}
	slices.Sort(ops)
	list("opcodeLines", "Instructions: name, bytes, kind of the operand and the bytes around it", ops)
	list("runeLines", "Instructions that runes may use, by what they take and give", strings.Split(runeOps, "\n"))
	list("backLines", "What shaders for the way back of a gradient have, see backward.go", strings.Split(backLibrary, "\n"))
	list("textLines", "What shaders have that draw text, see shapes.go", strings.Split(textLibrary, "\n"))
	return b.String()
}

func TestSelfTexts(t *testing.T) {
	const file = "../self/texts.rit"
	want := selfTexts()
	if os.Getenv("RITUAL_WRITE") != "" {
		if err := os.WriteFile(file, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(file); err != nil || strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatalf("%s is out of date; run: RITUAL_WRITE=1 go test ./compiler -run TestSelfTexts", file)
	}
}
