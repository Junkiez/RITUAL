package host

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// TOML 1.0 and 1.1; dates and times become words. This does exactly the same as
// compiler/formats.js, with the same messages.

var (
	tomlDate    = regexp.MustCompile(`^\d{4}-(?:0[1-9]|1[0-2])-(?:0[1-9]|[12]\d|3[01])(?:[Tt ](?:[01]\d|2[0-3]):[0-5]\d(?::(?:[0-5]\d|60)(?:\.\d+)?)?(?:[Zz]|[+-](?:[01]\d|2[0-3]):[0-5]\d)?)?`)
	tomlTime    = regexp.MustCompile(`^(?:[01]\d|2[0-3]):[0-5]\d(?::(?:[0-5]\d|60)(?:\.\d+)?)?`)
	tomlDecimal = regexp.MustCompile(`^[+-]?(?:0|[1-9](?:_?\d)*)(?:\.\d(?:_?\d)*)?(?:[eE][+-]?\d(?:_?\d)*)?$`)
	tomlRadix   = regexp.MustCompile(`^0(?:x[0-9a-fA-F](?:_?[0-9a-fA-F])*|o[0-7](?:_?[0-7])*|b[01](?:_?[01])*)$`)
	tomlEscapes = map[byte]string{'b': "\b", 't': "\t", 'n': "\n", 'f': "\f", 'r': "\r", 'e': "\x1b", '"': `"`, '\\': `\`}
)

// How a table came to be decides what may still be added to it.
const (
	tomlImplicit = iota + 1 // by a header of a table inside it
	tomlHeader              // by its own header
	tomlDotted              // by a dotted name
	tomlInline              // as a value
)

type tomlParser struct {
	s     string
	i     int
	kinds map[uintptr]int // of tables, by address
	left  int             // bytes that the values may take
}

// badText is what the parsers panic with if the text is wrong.
type badText struct{ error }

// catchBad turns the panics of a parser into an error.
func catchBad(err *error) {
	switch e := recover().(type) {
	case nil:
	case badText:
		*err = e.error
	case *Error:
		*err = e
	default:
		panic(e)
	}
}

func parseTOML(source string, limit int) (_ map[string]any, err error) {
	defer catchBad(&err)
	p := &tomlParser{s: strings.ReplaceAll(strings.TrimPrefix(source, "\ufeff"), "\r\n", "\n"), kinds: map[uintptr]int{}, left: limit}
	control := strings.IndexFunc(p.s, func(r rune) bool { return r < ' ' && r != '\t' && r != '\n' || r == 0x7f })
	if control >= 0 {
		p.fail(control, "a control character is not allowed here")
	}
	return p.document(), nil
}

func (p *tomlParser) fail(at int, format string, args ...any) {
	line := strings.Count(p.s[:min(at, len(p.s))], "\n") + 1
	panic(badText{fmt.Errorf("line %d: %s", line, fmt.Sprintf(format, args...))})
}

// at reports whether the text goes on with s.
func (p *tomlParser) at(s string) bool { return strings.HasPrefix(p.s[p.i:], s) }

// while skips characters and returns them.
func (p *tomlParser) while(ok func(c byte) bool) string {
	start := p.i
	for p.i < len(p.s) && ok(p.s[p.i]) {
		p.i++
	}
	return p.s[start:p.i]
}

func (p *tomlParser) space() { p.while(func(c byte) bool { return c == ' ' || c == '\t' }) }

func (p *tomlParser) comment() {
	if p.at("#") {
		p.while(func(c byte) bool { return c != '\n' })
	}
}

func (p *tomlParser) blank() {
	for {
		start := p.i
		p.while(func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' })
		p.comment()
		if p.i == start {
			return
		}
	}
}

func (p *tomlParser) table(kind int) map[string]any {
	p.take(16)
	t := map[string]any{}
	p.kinds[reflect.ValueOf(t).Pointer()] = kind
	return t
}

func (p *tomlParser) take(size int) {
	if p.left -= size; p.left < 0 {
		panic(errMemory)
	}
}

// kind returns how v came to be, or 0 if it is not a table.
func (p *tomlParser) kind(v any) int {
	if t, ok := v.(map[string]any); ok {
		return p.kinds[reflect.ValueOf(t).Pointer()]
	}
	return 0
}

// tables returns v if it is an array made by headers such as [[a]].
func (p *tomlParser) tables(v any) []any {
	if a, ok := v.([]any); ok && len(a) > 0 && p.kind(a[len(a)-1]) == tomlHeader {
		return a
	}
	return nil
}

func (p *tomlParser) text() string {
	start, q := p.i, p.s[p.i]
	many := p.at(strings.Repeat(string(q), 3))
	p.i++
	if many {
		p.i += 2
		if p.at("\n") {
			p.i++
		}
	}
	var out strings.Builder
	for {
		out.WriteString(p.while(func(c byte) bool { return c != q && c != '\n' && (c != '\\' || q == '\'') }))
		at := p.i
		if p.i >= len(p.s) || p.s[p.i] == '\n' && !many {
			p.fail(start, "this text is never closed")
		}
		switch p.s[p.i] {
		case '\n':
			out.WriteByte('\n')
			p.i++
		case q:
			if !many {
				p.i++
				return out.String()
			}
			quotes := 0
			for quotes < 5 && p.i < len(p.s) && p.s[p.i] == q {
				quotes++
				p.i++
			}
			if quotes >= 3 {
				out.WriteString(strings.Repeat(string(q), quotes-3))
				return out.String()
			}
			out.WriteString(strings.Repeat(string(q), quotes))
		default: // a backslash
			p.i++
			if many {
				p.space()
				if p.at("\n") {
					p.while(func(c byte) bool { return c == ' ' || c == '\t' || c == '\n' })
					continue
				}
				p.i = at + 1
			}
			var e byte
			if p.i < len(p.s) {
				e = p.s[p.i]
			}
			p.i++
			if size := map[byte]int{'x': 2, 'u': 4, 'U': 8}[e]; size > 0 {
				hex := p.s[p.i:min(p.i+size, len(p.s))]
				code, err := strconv.ParseUint(hex, 16, 32)
				if len(hex) < size || err != nil || code > 0x10ffff || code >= 0xd800 && code < 0xe000 {
					p.fail(at, "this escape is not a character")
				}
				out.WriteRune(rune(code))
				p.i += size
			} else if s, ok := tomlEscapes[e]; ok {
				out.WriteString(s)
			} else {
				p.fail(at, "this escape is unknown")
			}
		}
	}
}

func isBare(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// names reads a name such as a.b."c d".
func (p *tomlParser) names() []string {
	var out []string
	for {
		p.space()
		var name string
		if p.at(`"`) || p.at("'") {
			if p.at(`"""`) || p.at("'''") {
				p.fail(p.i, "expected a name")
			}
			name = p.text()
		} else if name = p.while(isBare); name == "" {
			p.fail(p.i, "expected a name")
		}
		out = append(out, name)
		if len(out) > maxJSONDepth {
			p.fail(p.i, "this is nested too deeply")
		}
		p.space()
		if !p.at(".") {
			return out
		}
		p.i++
	}
}

// inside finds or makes the table that holds the last of the names.
func (p *tomlParser) inside(t map[string]any, path []string, dotted bool, at int) map[string]any {
	for _, name := range path[:len(path)-1] {
		next, ok := t[name]
		if !ok {
			kind := tomlImplicit
			if dotted {
				kind = tomlDotted
			}
			next = p.table(kind)
			t[name] = next
		} else if tables := p.tables(next); tables != nil && !dotted {
			next = tables[len(tables)-1]
		} else if kind := p.kind(next); dotted && kind != tomlDotted || kind == 0 || kind == tomlInline {
			p.fail(at, "nothing can be added to '%s' here", name)
		}
		t = next.(map[string]any)
	}
	return t
}

func (p *tomlParser) pair(t map[string]any, depth int) {
	at, path := p.i, p.names()
	if !p.at("=") {
		p.fail(p.i, "expected = after the name")
	}
	p.i++
	p.space()
	v := p.value(depth + len(path))
	t = p.inside(t, path, true, at)
	name := path[len(path)-1]
	if _, ok := t[name]; ok {
		p.fail(at, "'%s' is there twice", name)
	}
	t[name] = v
}

func (p *tomlParser) value(depth int) any {
	if depth > maxJSONDepth {
		p.fail(p.i, "this is nested too deeply")
	}
	p.take(16)
	at := p.i
	switch {
	case p.at(`"`) || p.at("'"):
		return p.text()
	case p.at("["):
		out := []any{}
		p.list("]", func() { out = append(out, p.value(depth+1)) })
		return out
	case p.at("{"):
		out := p.table(tomlInline)
		p.list("}", func() { p.pair(out, depth) })
		return out
	}
	for _, re := range []*regexp.Regexp{tomlDate, tomlTime} {
		if when := re.FindString(p.s[p.i:]); when != "" {
			p.i += len(when)
			return when
		}
	}
	word := p.while(func(c byte) bool { return isBare(c) || c == '+' || c == '.' })
	switch strings.TrimLeft(word, "+-") {
	case "true", "false":
		if word == "true" || word == "false" {
			return word == "true"
		}
	case "inf", "nan":
		switch word {
		case "inf", "+inf":
			return math.Inf(1)
		case "-inf":
			return math.Inf(-1)
		case "nan", "+nan", "-nan":
			return math.NaN()
		}
	}
	if tomlDecimal.MatchString(word) || tomlRadix.MatchString(word) {
		return parseNumber(strings.ReplaceAll(word, "_", ""))
	}
	p.fail(at, "this is not a value")
	return nil
}

// list reads items up to the closing bracket.
func (p *tomlParser) list(end string, item func()) {
	p.i++
	for {
		p.blank()
		if p.at(end) {
			break
		}
		item()
		p.blank()
		if p.at(end) {
			break
		}
		if !p.at(",") {
			p.fail(p.i, "expected , or %s", end)
		}
		p.i++
	}
	p.i++
}

func (p *tomlParser) document() map[string]any {
	root := p.table(tomlHeader)
	now := root
	for {
		p.blank()
		if p.i >= len(p.s) {
			return root
		}
		if p.at("[") {
			at, many, end := p.i, p.at("[["), "]"
			if many {
				end = "]]"
			}
			p.i += len(end)
			path := p.names()
			name := path[len(path)-1]
			if !p.at(end) {
				p.fail(p.i, "expected %s after the name", end)
			}
			p.i += len(end)
			t := p.inside(root, path, false, at)
			old, ok := t[name]
			tables := p.tables(old)
			switch {
			case !ok || many && tables != nil:
				now = p.table(tomlHeader)
				if many {
					t[name] = append(tables, now)
				} else {
					t[name] = now
				}
			case !many && p.kind(old) == tomlImplicit:
				now = old.(map[string]any)
				p.kinds[reflect.ValueOf(now).Pointer()] = tomlHeader
			default:
				p.fail(at, "'%s' is there twice", name)
			}
		} else {
			p.pair(now, 0)
		}
		p.space()
		p.comment()
		if p.i < len(p.s) && p.s[p.i] != '\n' {
			p.fail(p.i, "expected the end of the line")
		}
	}
}

// ---- Writing ----

type tomlWriter struct {
	*writer
	p      *Program
	around map[uintptr]bool // the archetypes around the current value
}

func (p *Program) toTOML(w *writer, v any, t string) {
	tw := &tomlWriter{w, p, map[uintptr]bool{}}
	archetype, _ := v.(map[string]any)
	tw.within(archetype, func() { tw.section(archetype, t, "") })
}

func (w *tomlWriter) within(archetype map[string]any, fn func()) {
	self := reflect.ValueOf(archetype).Pointer()
	if w.around[self] {
		w.err = cmp.Or[error](w.err, &Error{"TypeError", "this archetype contains itself, so it cannot become TOML"})
		return
	}
	w.around[self] = true
	fn()
	delete(w.around, self)
}

func tomlQuote(s string) string { return strings.ReplaceAll(quote(s), "\x7f", `\u007f`) }

func tomlKey(name string) string {
	if name != "" && !slices.ContainsFunc([]byte(name), func(c byte) bool { return !isBare(c) }) {
		return name
	}
	return tomlQuote(name)
}

func (w *tomlWriter) inline(v any, t string) {
	if w.err != nil {
		return
	}
	if list, ok := listOf(v); ok {
		w.add("[")
		for i := 0; i < list.n && w.err == nil; i++ {
			if i > 0 {
				w.add(", ")
			}
			w.inline(list.at(i), elem(t))
		}
		w.add("]")
		return
	}
	switch v := v.(type) {
	case float64:
		switch s := formatOfType(v, t); {
		case math.IsNaN(v):
			w.add("nan")
		case math.IsInf(v, 1):
			w.add("inf")
		case math.IsInf(v, -1):
			w.add("-inf")
		case math.Abs(v) >= 1<<63 && !strings.Contains(s, "e"):
			w.add(s + ".0") // an integer has to fit in 64 bits, other numbers need not
		default:
			w.add(s)
		}
	case bool:
		w.add(strconv.FormatBool(v))
	case string:
		w.add(tomlQuote(v))
	case map[string]any:
		fields := w.p.types.Archetypes[t]
		if len(fields) == 0 {
			w.add("{}")
			return
		}
		w.within(v, func() {
			w.add("{ ")
			for i, f := range fields {
				if i > 0 {
					w.add(", ")
				}
				w.add(tomlKey(f[0]) + " = ")
				w.inline(v[f[0]], f[1])
			}
			w.add(" }")
		})
	}
}

func (w *tomlWriter) section(archetype map[string]any, t, path string) {
	isArchetype := func(t string) bool { _, ok := w.p.types.Archetypes[t]; return ok }
	fields := w.p.types.Archetypes[t]
	isSection := func(f [2]string) bool {
		if isArray(f[1]) && isArchetype(elem(f[1])) {
			items, _ := archetype[f[0]].([]any)
			return len(items) > 0
		}
		return isArchetype(f[1])
	}
	for _, f := range fields {
		if !isSection(f) {
			w.add(tomlKey(f[0]) + " = ")
			w.inline(archetype[f[0]], f[1])
			w.add("\n")
		}
	}
	for _, f := range fields {
		if !isSection(f) {
			continue
		}
		name, open, end, inner := path+tomlKey(f[0]), "[", "]", f[1]
		items, many := archetype[f[0]].([]any)
		if many {
			open, end, inner = "[[", "]]", elem(f[1])
		} else {
			items = []any{archetype[f[0]]}
		}
		for _, item := range items {
			if w.err != nil {
				return
			}
			r, _ := item.(map[string]any)
			w.within(r, func() {
				if w.b.Len() > 0 {
					w.add("\n")
				}
				w.add(open + name + end + "\n")
				w.section(r, inner, name+".")
			})
		}
	}
}

// asFalter returns the message if the text was wrong, and otherwise ends the call.
func asFalter(err error) string {
	var broken *Error
	if errors.As(err, &broken) {
		stop(err)
	}
	return err.Error()
}
