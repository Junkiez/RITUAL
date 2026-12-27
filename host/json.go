package host

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// ---- Numbers in text ----

var (
	decimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)
	radix   = regexp.MustCompile(`^0([xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// trimSpace does what s.trim() does in JavaScript.
func trimSpace(s string) string {
	return strings.Trim(s, "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff")
}

// parseNumber does what Number(s) does in JavaScript.
func parseNumber(s string) float64 {
	s = trimSpace(s)
	switch {
	case s == "":
		return 0
	case s == "Infinity" || s == "+Infinity":
		return math.Inf(1)
	case s == "-Infinity":
		return math.Inf(-1)
	case decimal.MatchString(s):
		x, _ := strconv.ParseFloat(s, 64) // infinite if it is too large, as in JavaScript
		return x
	case radix.MatchString(s):
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]
		if len(s) > 2000 {
			s = "0x" + strings.TrimLeft(s[2:], "0")
			if len(s) > 2000 {
				return math.Inf(1)
			}
		}
		n, _ := new(big.Int).SetString(s[2:], base)
		if n == nil {
			return 0 // only zeros
		}
		x, _ := new(big.Float).SetInt(n).Float64()
		return x
	}
	return math.NaN()
}

// split does what s.split(by) does in JavaScript. Without a separator it gives
// every UTF-16 unit.
func (p *Program) split(s, by string) (uint64, error) {
	low := p.newLowerer()
	if by != "" {
		return low.value(reflect.ValueOf(strings.Split(s, by)), "string[]")
	}
	units := utf16.Encode([]rune(s))
	items := make([]uint64, len(units))
	for i, u := range units {
		ptr, err := low.alloc(6)
		if err != nil {
			return 0, err
		}
		p.setU32(ptr, 1)
		binary.LittleEndian.PutUint16(p.memory()[ptr+4:], u)
		items[i] = uint64(ptr)
	}
	return low.list(items, "string")
}

// ---- JSON ----
//
// The messages are the same as in compiler/loader.js. TOML uses fromJSON as well.

const maxJSONDepth = 1000

// parseJSON reads a value of type t. What the program gets is exactly that:
// fields that the archetype does not have are left out.
func (p *Program) parseJSON(text, t string) (any, error) {
	var v any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if !json.Valid([]byte(text)) || dec.Decode(&v) != nil {
		return nil, errors.New("this is not JSON")
	}
	return p.fromJSON(v, t, "", 0)
}

func (p *Program) fromJSON(v any, t, path string, depth int) (any, error) {
	where := ""
	if path != "" {
		where = path + ": "
	}
	if depth > maxJSONDepth {
		return nil, errors.New("this is nested too deeply")
	}
	kind := "null"
	if n, ok := v.(json.Number); ok {
		v, _ = strconv.ParseFloat(string(n), 64)
	}
	switch v := v.(type) {
	case float64:
		kind = "a number"
		if err := checkSmall(v, t); err != nil {
			return nil, fmt.Errorf("%s%w", where, err)
		}
		if isNumber(t) {
			return v, nil
		}
	case bool:
		kind = "a thuth"
		if t == "boolean" {
			return v, nil
		}
	case string:
		kind = "words"
		if t == "string" {
			return v, nil
		}
		if names, ok := p.types.Glyphs[t]; ok {
			if slices.Contains(names, v) {
				return v, nil
			}
			return nil, fmt.Errorf("%sexpected one of the %s values (%s)", where, t, strings.Join(names, ", "))
		}
	case []any:
		kind = "an array"
		if isArray(t) {
			for i := range v {
				x, err := p.fromJSON(v[i], elem(t), fmt.Sprintf("%s[%d]", path, i), depth+1)
				if err != nil {
					return nil, err
				}
				v[i] = x
			}
			if isGrid(t) {
				g, err := toGrid(reflect.ValueOf(v), t)
				if err != nil {
					return nil, fmt.Errorf("%s%w", where, err)
				}
				return g, nil
			}
			if err := checkSize(len(v), t); err != nil {
				return nil, fmt.Errorf("%s%w", where, err)
			}
			return v, nil
		}
	case map[string]any:
		kind = "an archetype"
		if fields, ok := p.types.Archetypes[t]; ok {
			archetype := make(map[string]any, len(fields))
			for _, f := range fields {
				x, ok := v[f[0]]
				if !ok {
					return nil, fmt.Errorf("%s'%s' is missing", where, f[0])
				}
				inner := f[0]
				if path != "" {
					inner = path + "." + inner
				}
				var err error
				if archetype[f[0]], err = p.fromJSON(x, f[1], inner, depth+1); err != nil {
					return nil, err
				}
			}
			return archetype, nil
		}
	}
	return nil, fmt.Errorf("%sexpected %s, got %s", where, ritualType(t), kind)
}

// toJSON writes a lifted value of type t. "path" holds the archetypes around it.
func (p *Program) toJSON(w *writer, v any, t string, path map[uintptr]bool) {
	if w.err != nil {
		return
	}
	if list, ok := listOf(v); ok {
		w.add("[")
		for i := 0; i < list.n && w.err == nil; i++ {
			if i > 0 {
				w.add(",")
			}
			p.toJSON(w, list.at(i), elem(t), path)
		}
		w.add("]")
		return
	}
	switch v := v.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			w.add("null")
		} else {
			w.add(formatOfType(v, t))
		}
	case bool:
		w.add(strconv.FormatBool(v))
	case string:
		w.add(quote(v))
	case map[string]any:
		self := reflect.ValueOf(v).Pointer()
		if path[self] {
			w.err = &Error{"TypeError", "this archetype contains itself, so it cannot become JSON"}
			return
		}
		path[self] = true
		w.add("{")
		for i, f := range p.types.Archetypes[t] {
			if i > 0 {
				w.add(",")
			}
			w.add(quote(f[0]) + ":")
			p.toJSON(w, v[f[0]], f[1], path)
		}
		w.add("}")
		delete(path, self)
	}
}

// writer collects text, but never more than the program could hold itself.
type writer struct {
	b     strings.Builder
	limit int
	err   error
}

func (w *writer) add(s string) {
	if w.err == nil && w.b.Len()+len(s) > w.limit {
		w.err = errMemory
	}
	if w.err == nil {
		w.b.WriteString(s)
	}
}

var (
	errMemory = &Error{"RuntimeError", "out of memory"}
	errDeep   = &Error{"RangeError", "this value is nested too deeply"}
)
