package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"unicode"
)

func table(is func(rune) bool) string {
	var out []string
	last, inside := rune(0), false
	for r := rune(128); r <= unicode.MaxRune+1; r++ {
		if now := r <= unicode.MaxRune && is(r); now != inside {
			out = append(out, strconv.FormatInt(int64(r-last), 36))
			last, inside = r, now
		}
	}
	var lines []string
	line := ""
	for _, s := range out {
		if len(line)+len(s) > 118 {
			lines = append(lines, line)
			line = ""
		}
		line += s + " "
	}
	lines = append(lines, strings.TrimSpace(line))
	return "\"" + strings.Join(lines, "\"\n  + \"") + "\""
}

func main() {
	text := fmt.Sprintf(`// Which characters are letters and digits, from the tables of Unicode %s in Go. Written by
// "go run ./self/unicode self/unicode.rit".

// Where ranges start and end, by turns: how far each is from the one before, in base 36.
immortal letters = ranges(%s);
immortal numerals = ranges(%s);

ritual ranges(table: words): number[] {
  immortal out: number[] = [];
  mortal at = 0;
  mortal step = 0;
  chant (immortal i := range(table.length + 1)) {
    immortal c = i < table.length ? table.charCodeAt(i) : 32;
    ask (c === 32) { at += step; step = 0; out.push(at); }
    else step = step * 36 + (c < 58 ? c - 48 : c - 87);
  }
  give out;
}

ritual inside(list: number[], c): thuth {
  mortal low = 0; // how many of the list are up to c
  mortal high = list.length;
  chant (low < high) {
    immortal middle = low + high >> 1;
    ask (list[middle] <= c) low = middle + 1;
    else high = middle;
  }
  give low %% 2 === 1;
}

reveal ritual isLetter(c): thuth { give c < 128 ? (c | 32) >= 97 && (c | 32) <= 122 : inside(letters, c); }
reveal ritual isDigit(c): thuth { give c < 128 ? c >= 48 && c <= 57 : inside(numerals, c); }
`, unicode.Version, table(unicode.IsLetter), table(unicode.IsDigit))
	if err := os.WriteFile(os.Args[1], []byte(text), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
