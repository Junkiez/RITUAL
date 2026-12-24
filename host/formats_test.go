package host

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const tomlSample = `# A comment
title = "TOML \u00e9 \U0001F608 \t\"x\"" # another
a.b."c d".'e.f' = 1_000
hex = 0xDEAD_beef
oct = 0o17
bin = 0b1_01
neg = -17
flt = [ 1.5, -0.0, 6.02e+2_3, inf, -inf, nan, # inside
  1e999, ]
yes = true
no = false
when = [1979-05-27T07:32:00.999-07:00, 1979-05-27 07:32:00Z, 1979-05-27, 07:32:00, 07:32]
multi = """
one \
   two
"quoted" ""three"""""
raw = '''
C:\no "escapes" 'here' '''
lit = 'a\b'
inline = { x = 1, y.z = [ { q = "}" }, {} ],
  last = "\e\x41", }

[table]
k = "v"
[table.sub.deep]
k = 1
[table.sub]
"" = "empty"

[[list]]
n = 1
[[list.inner]]
m = 2
[list.inner.t]
z = 3
[[list]]
[[list.inner]]
[after]
fruit.apple.color = "red"
[after.fruit.apple.texture]
smooth = true
`

const csvSample = "name,note,n\n\"Mira\",\"says \"\"hi\"\", twice\",3\r\nTom,\"two\nlines\",\n,,\n\n\"\"\nlast,é,😈"

// mutate damages a text a little, mostly with characters that mean something.
func mutate(r *rand.Rand, s, alphabet string) string {
	runes, extra := []rune(s), []rune(alphabet)
	if r.IntN(2) == 0 { // a part of it
		from := r.IntN(len(runes))
		runes = slices.Clone(runes[from:min(len(runes), from+1+r.IntN(200))])
	}
	for range r.IntN(4) {
		if len(runes) == 0 {
			break
		}
		at := r.IntN(len(runes))
		switch r.IntN(4) {
		case 0:
			runes = slices.Delete(runes, at, at+1)
		case 1:
			runes[at] = extra[r.IntN(len(extra))]
		case 2:
			runes = slices.Insert(runes, at, extra[r.IntN(len(extra))])
		case 3: // repeat a part
			runes = slices.Insert(runes, at, slices.Clone(runes[at:min(len(runes), at+r.IntN(30))])...)
		}
	}
	return string(runes)
}

// TestFormatsAgree reads many damaged texts here and in JavaScript.
func TestFormatsAgree(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	r := rand.New(rand.NewPCG(1, 2))
	texts := [][2]string{{"toml", tomlSample}, {"csv", csvSample}}
	for range 20000 {
		texts = append(texts, [2]string{"toml", mutate(r, tomlSample, "[]{}=.,\"'\\#\n\r\t _-+:019aexuTZ\x00é\ufeff")})
	}
	for range 5000 {
		texts = append(texts, [2]string{"csv", mutate(r, csvSample, "\",;\n\r\ufeff a")})
	}
	input, _ := json.Marshal(texts)
	file := filepath.Join(t.TempDir(), "texts.json")
	if err := os.WriteFile(file, input, 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("node", "--input-type=module", "-e", `
		import { readFileSync } from "node:fs";
		import { pathToFileURL } from "node:url";
		const { formats } = await import(pathToFileURL("../compiler/formats.js"));
		const plain = (v) => typeof v === "number" ? "#" + String(v) : Array.isArray(v) ? v.map(plain)
			: typeof v === "object" ? Object.fromEntries(Object.keys(v).sort().map((k) => ["." + k, plain(v[k])])) : v;
		console.log(JSON.stringify(JSON.parse(readFileSync(process.argv[1], "utf8")).map(([format, text]) => {
			try { return JSON.stringify(plain(formats[format].parse(text, "string[][]", {}, ","))); } catch (err) { return String(err.message); }
		})));`, file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		t.Fatal(err, stderr.String())
	}
	var js []string
	if err := json.Unmarshal(output, &js); err != nil {
		t.Fatal(err)
	}
	var plain func(v any) any
	plain = func(v any) any {
		switch v := v.(type) {
		case float64:
			return "#" + formatNumber(v)
		case []any:
			for i := range v {
				v[i] = plain(v[i])
			}
		case map[string]any:
			out := map[string]any{}
			for k, x := range v {
				out["."+k] = plain(x)
			}
			return out
		}
		return v
	}
	good, bad := map[string]int{}, 0
	p := &Program{maxMemory: 1 << 30}
	for i, text := range texts {
		var v any
		var err error
		if text[0] == "toml" {
			v, err = parseTOML(text[1], 1<<30)
		} else {
			v, err = p.parseCSV(text[1], "string[][]", ",")
		}
		got := ""
		if err != nil {
			got = err.Error()
		} else {
			good[text[0]]++
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			enc.Encode(plain(v))
			got = strings.NewReplacer(`\u2028`, "\u2028", `\u2029`, "\u2029").Replace(strings.TrimSpace(b.String()))
		}
		if i < 2 && err != nil {
			t.Fatal("the sample:", err)
		}
		if got != js[i] {
			if bad++; bad <= 5 {
				t.Errorf("%q\nGo:         %s\nJavaScript: %s", text[1], got, js[i])
			}
		}
	}
	t.Logf("of %d texts, %v are right, and %d differ", len(texts), good, bad)
}

// TestTOMLRules follows the rules and examples of the specification.
func TestTOMLRules(t *testing.T) {
	for text, want := range map[string]string{
		"":                               "map[]",
		"3.14159 = 'pi'":                 "map[3:map[14159:pi]]",
		"\"\" = 1\n'' = 2":               "twice",
		"a = 1\n\"a\" = 2":               "twice",
		"a.b = 1\na.c = 2":               "map[a:map[b:1 c:2]]",
		"a.b = 1\na.b.c = 2":             "nothing can be added",
		"[a.b]\nx=1\n[a]\ny=2":           "map[a:map[b:map[x:1] y:2]]",
		"[a]\nb=1\n[a.b]\nc=2":           "twice",
		"[a]\nb.c=1\n[a.b]":              "twice",
		"[a]\nb.c.d=1\n[a.b.c]":          "twice",
		"[a]\nb.c=1\n[a.b.x]\ny=2":       "map[a:map[b:map[c:1 x:map[y:2]]]]",
		"[a.b.c]\nz=9\n[a]\nb.c.t=1":     "nothing can be added",
		"a = []\n[[a]]":                  "twice",
		"a = [{}]\n[a.b]":                "nothing can be added",
		"[[a.b]]\n[a]\nb = 1":            "twice",
		"[a.b]\n[[a]]":                   "twice",
		"[[a]]\n[a]":                     "twice",
		"[[a]]\nx=1\n[a.b]\ny=2\n[[a]]":  "map[a:[map[b:map[y:2] x:1] map[]]]",
		"a = {x.y=1, x.z=2}":             "map[a:map[x:map[y:1 z:2]]]",
		"a = {x={y=1}, x.z=2}":           "nothing can be added",
		"a = {x=1}\na.y=2":               "nothing can be added",
		"a = 1 b = 2":                    "end of the line",
		"a = \nb = 1":                    "not a value",
		"= 1":                            "expected a name",
		"a..b = 1":                       "expected a name",
		"[a] b = 1":                      "end of the line",
		"[ a . 'b' ] # x":                "map[a:map[b:map[]]]",
		"[[a]":                           "expected ]]",
		"a = 1__0":                       "not a value",
		"a = _1":                         "not a value",
		"a = 1.":                         "not a value",
		"a = .1":                         "not a value",
		"a = 1.e2":                       "not a value",
		"a = 01":                         "not a value",
		"a = +0x1":                       "not a value",
		"a = 0X1":                        "not a value",
		"a = True":                       "not a value",
		"a = +true":                      "not a value",
		"a = 5e+22":                      "map[a:5e+22]",
		"a = 2024-13-01":                 "not a value",
		"a = 2024-01-01T25:00:00Z":       "end of the line",
		"a = '''\n\n x'''":               "map[a:\n x]",
		"a = \"\"\"a \\   \n\n  b\"\"\"": "map[a:a b]",
		"a = \"\"\"x\\ y\"\"\"":          "unknown",
		"a = \"\"\"\"\"\"\"\"":           "map[a:\"\"]",
		"a = \"\\ud800\"":                "not a character",
		"a = \"x\ny\"":                   "never closed",
		"a = \"\"\"\r\nx\r\ny\"\"\"":     "map[a:x\ny]",
		"a = 1 # \x01":                   "control character",
		"a = 1\rb = 2":                   "control character",
		"a = [1, 'x', [2]]":              "map[a:[1 x [2]]]",
		"\"\"\"a\"\"\" = 1":              "expected a name",
	} {
		v, err := parseTOML(text, 1<<20)
		got := fmt.Sprint(v)
		if err != nil {
			got = err.Error()
		}
		if got != want && (err == nil || !strings.Contains(got, want)) {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

// TestFormatLimits checks that a small text cannot take much more memory in Go.
func TestFormatLimits(t *testing.T) {
	if _, err := parseTOML("a = ["+strings.Repeat("{},", 1e6)+"]", 1<<20); err != errMemory {
		t.Error("toml:", err)
	}
	p := &Program{maxMemory: 1 << 20}
	if _, err := p.parseCSV(strings.Repeat(",", 1e6), "string[][]", ","); err != errMemory {
		t.Error("csv:", err)
	}
	for _, s := range []string{strings.Repeat("a=[", 1) + strings.Repeat("[", 1e6), "a" + strings.Repeat(".a", 1e6) + "=1", "[a" + strings.Repeat(".a", 1e6) + "]", "a=" + strings.Repeat("{a=", 1e6)} {
		if _, err := parseTOML(s, 1<<30); err == nil || !strings.Contains(err.Error(), "nested too deeply") {
			t.Errorf("%.20s: %v", s, err)
		}
	}
	if v, err := parseTOML("a = 0x"+strings.Repeat("f", 5000), 1<<30); err != nil || !math.IsInf(v["a"].(float64), 1) {
		t.Error(err)
	}
}
