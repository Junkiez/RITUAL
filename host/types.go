package host

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// Type is a type of a program. With it, Go can turn text into exactly what a
// ritual wants, and back, before the program sees anything.
type Type struct {
	p    *Program
	name string
}

// Field is a field of an archetype.
type Field struct {
	Name string
	Type Type
}

// Signature holds the types of a ritual. Falters has no name if it cannot.
type Signature struct {
	Params          []Type
	Result, Falters Type
}

// String spells the type as the program does, such as "words[]".
func (t Type) String() string { return ritualType(t.name) }

// Fields returns the fields of an archetype, or nil for other types.
func (t Type) Fields() []Field {
	if t.p == nil {
		return nil
	}
	var out []Field
	for _, f := range t.p.types.Archetypes[t.name] {
		out = append(out, Field{f[0], Type{t.p, f[1]}})
	}
	return out
}

func (p *Program) signature(s signature) Signature {
	out := Signature{Result: Type{p, s.Result}, Falters: Type{p, s.Falters}}
	for _, t := range s.Params {
		out.Params = append(out.Params, Type{p, t})
	}
	return out
}

// Revealed returns the types of a revealed ritual.
func (p *Program) Revealed(ritual string) (Signature, bool) {
	s, ok := p.types.Exports[ritual]
	return p.signature(s), ok
}

// Summoned returns the types that the program gave to a summoned ritual.
func (p *Program) Summoned(ritual string) (Signature, bool) {
	s, ok := p.types.Imports[ritual]
	return p.signature(s), ok
}

type calledAs struct{} // context key: the Signature that a Go function was summoned with

// SummonedAs returns the types with which the program summoned the Go function
// that got this context. With parameters and a result of type any, one function
// can serve programs with different archetypes.
func SummonedAs(ctx context.Context) Signature {
	s, _ := ctx.Value(calledAs{}).(Signature)
	return s
}

// ---- Text to values and back ----

// ErrFormat is the error for a type that a format cannot express.
var ErrFormat = errors.New("this type does not fit the format")

func (t Type) isPlain() bool {
	return isNumber(t.name) || t.name == "string" || t.name == "boolean" || t.p.types.Glyphs[t.name] != nil
}

// Fits reports whether values of this type can be "json", "toml", "csv" or
// "query", which is what follows "?" in a URL and what a simple HTML form sends.
func (t Type) Fits(format string) bool {
	elem := t.elem()
	switch format {
	case "json":
		return true
	case "toml":
		return t.Fields() != nil
	case "csv":
		if !isArray(t.name) {
			return false
		}
		if elem.Fields() != nil {
			return !slices.ContainsFunc(elem.Fields(), func(f Field) bool { return !f.Type.isPlain() })
		}
		return isArray(elem.name) && elem.elem().isPlain()
	case "query":
		return t.Fields() != nil && !slices.ContainsFunc(t.Fields(), func(f Field) bool {
			return !f.Type.isPlain() && !(isArray(f.Type.name) && f.Type.elem().isPlain())
		})
	}
	return false
}

func (t Type) elem() Type { return Type{t.p, elem(t.name)} }

// Parse makes a value of this type, for Call or as a result, from text in one of
// the formats. An *Error means that it is too large; other errors say what is
// wrong with the text.
func (t Type) Parse(format, text string) (any, error) {
	if !t.Fits(format) {
		return nil, ErrFormat
	}
	switch format {
	case "json":
		return t.p.parseJSON(text, t.name)
	case "toml":
		v, err := parseTOML(text, t.p.maxMemory)
		if err != nil {
			return nil, err
		}
		return t.p.fromJSON(v, t.name, "", 0)
	case "csv":
		return t.p.parseCSV(text, t.name, ",")
	}
	return t.p.parseQuery(text, t.name)
}

// Write is the opposite of Parse, for a value that came from the program.
func (t Type) Write(format string, v any) (string, error) {
	if !t.Fits(format) {
		return "", ErrFormat
	}
	w := &writer{limit: t.p.maxMemory}
	switch format {
	case "json":
		t.p.toJSON(w, v, t.name, map[uintptr]bool{})
	case "toml":
		t.p.toTOML(w, v, t.name)
	case "csv":
		t.p.toCSV(w, v, t.name, ",")
	case "query":
		t.p.toQuery(w, v, t.name)
	}
	return w.b.String(), w.err
}

// ---- Queries ----

// parseQuery reads "name=Mira&n=1,2&lit". Arrays may be empty: they get every
// value of that name, also split at commas unless they hold words. A thuth that is
// not there is no. Everything else has to be there exactly once.
func (p *Program) parseQuery(text, t string) (any, error) {
	values, err := url.ParseQuery(text)
	if err != nil {
		return nil, errQuery
	}
	archetype := map[string]any{}
	return archetype, p.fromQuery(archetype, values, p.types.Archetypes[t])
}

func (p *Program) fromQuery(archetype map[string]any, values url.Values, fields [][2]string) (err error) {
	for _, f := range fields {
		name, got := f[0], values[f[0]]
		if isArray(f[1]) {
			items := []any{}
			for _, text := range got {
				parts := []string{text}
				if elem(f[1]) != "string" {
					if text == "" {
						continue
					}
					parts = strings.Split(text, ",")
				}
				for _, part := range parts {
					x, err := p.queryValue(part, elem(f[1]), fmt.Sprintf("%s[%d]", name, len(items)))
					if err != nil {
						return err
					}
					items = append(items, x)
				}
			}
			archetype[name] = items
			continue
		}
		switch {
		case len(got) > 1:
			return fmt.Errorf("'%s' is there twice", name)
		case len(got) == 0 && f[1] == "boolean":
			archetype[name] = false
			continue
		case len(got) == 0:
			return fmt.Errorf("'%s' is missing", name)
		}
		if archetype[name], err = p.queryValue(got[0], f[1], name); err != nil {
			return err
		}
	}
	return nil
}

func (p *Program) queryValue(text, t, name string) (any, error) {
	switch t {
	case "string":
		return text, nil
	case "number", "float", "half", "int", "byte", "tiny":
		x := parseNumber(text)
		if trimSpace(text) == "" || math.IsNaN(x) || math.IsInf(x, 0) {
			return nil, fmt.Errorf("%s: expected number", name)
		}
		if err := checkSmall(x, t); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return x, nil
	case "boolean":
		switch text {
		case "", "true", "1", "on": // "on" is what a checkbox sends
			return true, nil
		case "false", "0":
			return false, nil
		}
		return nil, fmt.Errorf("%s: expected true or false", name)
	}
	names := p.types.Glyphs[t]
	if !slices.Contains(names, text) {
		return nil, fmt.Errorf("%s: expected one of the %s values (%s)", name, t, strings.Join(names, ", "))
	}
	return text, nil
}

func (p *Program) toQuery(w *writer, v any, t string) {
	archetype := v.(map[string]any)
	first := true
	add := func(name string, v any, t string) {
		if !first {
			w.add("&")
		}
		first = false
		text := ""
		switch v := v.(type) {
		case float64:
			text = formatOfType(v, t)
		case bool:
			text = strconv.FormatBool(v)
		case string:
			text = v
		}
		w.add(url.QueryEscape(name) + "=" + url.QueryEscape(text))
	}
	for _, f := range p.types.Archetypes[t] {
		if items, ok := listOf(archetype[f[0]]); ok {
			for i := range items.n {
				if w.err != nil {
					return
				}
				add(f[0], items.at(i), elem(f[1]))
			}
		} else {
			add(f[0], archetype[f[0]], f[1])
		}
	}
}
