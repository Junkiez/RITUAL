//go:build llvm22 || packed

package native

import (
	"strings"
	"testing"

	"ritual/compiler"
)

const summonedSays = `192.25 -4 false true
Green Blue 1 2
é+😈 +x
0,0,1 2,4
2,4,6 0,1,4,9,16 ` + `
0,0
2,0
0,5 3,2
c,b,a ` + `
name = "Ada"
age = 37.5
color = "Green"
at = [1, 2, 3]

[[pets]]
name = "Cat"
int = 2

[[pets]]
name = ""
int = 6
name = "Ada"
age = 36
color = "Green"
at = [1, 2, 3]

[[pets]]
name = "Cat"
int = 1

[[pets]]
name = ""
int = 5
fine 2 less than nothing: é😈
one 2 1 falters: no
noted: here
1,2,3
three 2 1
x199 2 1
`

func TestSummoned(t *testing.T) {
	t.Parallel()
	wasm, _, err := compiler.CompileFile("testdata/summoned.rit")
	if err != nil {
		t.Fatal(err)
	}
	out, bad := natively(t, wasm, Options{With: []string{"testdata/summoned.c"}, eager: true})
	if bad != "this was too much" {
		t.Errorf("%q", bad)
	}
	compare(t, out, "", summonedSays, "")
}

// Somebody who has not written the C yet is told what it has to be.
func TestHeader(t *testing.T) {
	t.Parallel()
	tests := []struct{ src, want string }{
		{"summon ritual f(x: float[]): words; tell(f([1]));", "  const char *summoned_f(ritual_float_list);\nput them into a file"},
		{"archetype A { a: A[] } summon ritual f(x: A); f(evoke A { a: [] });", "the summoned ritual 'f' with these types"},
		{"summon ritual f(x: number) falters number; f(1) salvage (why) { tell(why); };", "the summoned ritual 'f' with these types"},
	}
	for _, tt := range tests {
		wasm, err := compiler.Compile(tt.src)
		if err != nil {
			t.Fatal(err)
		}
		if err := Build(wasm, "never", Options{}); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v", tt.src, err)
		}
	}
	wasm, err := compiler.Compile(tests[0].src)
	if err != nil {
		t.Fatal(err)
	}
	header, err := Header(wasm)
	if err != nil || !strings.Contains(header, "typedef struct { uint32_t count; float *data; } ritual_float_list;\n\nconst char *summoned_f(ritual_float_list);\n") {
		t.Errorf("%v\n%s", err, header)
	}
}
