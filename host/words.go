package host

import (
	"math"
	"reflect"
	"slices"
	"strings"
)

// words gives a value the way `${value}` shows it: an archetype as its name, and then its
// fields like TOML. Unlike TOML, that works for everything: void, spirits, tomes, and
// archetypes that contain themselves. compiler/loader.js does the same.
func (p *Program) words(v any, t string) (string, error) {
	name, ok := p.fieldsOf(v, t)
	if !ok {
		return p.text(v, t)
	}
	w := &wordsWriter{&writer{limit: p.maxMemory}, p}
	w.add(name)
	w.section(v.(map[string]any), name, "", nil)
	return w.b.String(), w.err
}

type wordsWriter struct {
	*writer
	p *Program
}

// fieldsOf returns which archetype with fields to show v is, if it is one.
func (p *Program) fieldsOf(v any, t string) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok || m == nil {
		return "", false
	}
	t = strings.TrimSuffix(t, "?")
	if kind, ok := m[kindKey].(string); ok {
		t = kind
	}
	return t, t != artifact && !strings.HasPrefix(t, "tome<")
}

func isAround(v any, outer []map[string]any) bool {
	return slices.ContainsFunc(outer, func(o map[string]any) bool {
		return reflect.ValueOf(o).Pointer() == reflect.ValueOf(v).Pointer()
	})
}

func (w *wordsWriter) section(archetype map[string]any, t, path string, outer []map[string]any) {
	outer = append(slices.Clone(outer), archetype)
	isSection := func(v any, t string) bool {
		_, ok := w.p.fieldsOf(v, t)
		return ok && !isAround(v, outer)
	}
	type part struct {
		header, t string
		v         any
	}
	var later []part
	for _, f := range w.p.types.Archetypes[t] {
		if w.err != nil {
			return
		}
		v, key := archetype[f[0]], tomlKey(f[0])
		if isSection(v, f[1]) {
			later = append(later, part{"[" + path + key + "]", f[1], v})
			continue
		}
		if list, ok := v.([]any); ok && len(list) > 0 && !slices.ContainsFunc(list, func(v any) bool { return !isSection(v, elem(f[1])) }) {
			for _, v := range list {
				later = append(later, part{"[[" + path + key + "]]", elem(f[1]), v})
			}
			continue
		}
		w.add("\n" + key + " = ")
		w.inline(v, f[1], outer)
	}
	for _, s := range later {
		if w.err != nil {
			return
		}
		w.add("\n\n" + s.header)
		name, _ := w.p.fieldsOf(s.v, s.t)
		if name != strings.TrimSuffix(s.t, "?") { // one of a spirit
			w.add(" # " + name)
		}
		w.section(s.v.(map[string]any), name, strings.Trim(s.header, "[]")+".", outer)
	}
}

func (w *wordsWriter) inline(v any, t string, outer []map[string]any) {
	if w.err != nil {
		return
	}
	t = strings.TrimSuffix(t, "?")
	if v == nil {
		w.add("void")
		return
	}
	if list, ok := listOf(v); ok {
		w.add("[")
		for i := 0; i < list.n && w.err == nil; i++ {
			if i > 0 {
				w.add(", ")
			}
			w.inline(list.at(i), elem(t), outer)
		}
		w.add("]")
		return
	}
	switch x := v.(type) {
	case float64:
		switch {
		case math.IsNaN(x):
			w.add("nan")
		case math.IsInf(x, 0):
			w.add(map[bool]string{true: "inf", false: "-inf"}[x > 0])
		default:
			w.add(formatOfType(x, t))
		}
	case string:
		w.add(quote(x))
	case map[string]any:
		name, ok := w.p.fieldsOf(x, t)
		if ok && name != t {
			w.add(name + " ")
		}
		if t == artifact {
			s, err := w.p.text(v, t)
			w.err = err
			w.add(quote(s))
			return
		}
		if isAround(x, outer) {
			w.add("{ ... }") // it contains itself
			return
		}
		outer = append(slices.Clone(outer), x)
		var keys []string
		at := func(int) (any, string) { return nil, "" }
		if fields := w.p.types.Archetypes[name]; ok {
			for _, f := range fields {
				keys = append(keys, f[0])
			}
			at = func(i int) (any, string) { return x[fields[i][0]], fields[i][1] }
		} else {
			fields := w.p.types.Archetypes[t]
			names, _ := listOf(x["keys"])
			values, _ := listOf(x["values"])
			for i := range names.n {
				s, err := w.p.text(names.at(i), elem(fields[0][1]))
				if err != nil {
					w.err = err
					return
				}
				keys = append(keys, s)
			}
			at = func(i int) (any, string) { return values.at(i), elem(fields[1][1]) }
		}
		if len(keys) == 0 {
			w.add("{}")
			return
		}
		for i, key := range keys {
			w.add(map[bool]string{true: "{ ", false: ", "}[i == 0] + tomlKey(key) + " = ")
			v, t := at(i)
			w.inline(v, t, outer)
		}
		w.add(" }")
	default:
		s, err := w.p.text(v, t)
		w.err = err
		w.add(s)
	}
}
