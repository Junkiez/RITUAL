package host

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Safetensors is the file format for the weights of neural networks.
// compiler/safetensors.js does exactly the same, with the same messages; it also
// describes the format.

var tensorSizes = map[string]int{"F64": 8, "F32": 4, "F16": 2, "BF16": 2, "I64": 8, "I32": 4, "I16": 2, "I8": 1, "U64": 8, "U32": 4, "U16": 2, "U8": 1, "BOOL": 1}

var tensorKinds = map[string]string{"number": "F64", "float": "F32", "half": "F16", "int": "I32", "byte": "U8", "tiny": "I8", "boolean": "BOOL"}

// tensorType splits a type such as float[,] into what it holds and the number of
// directions, which is 0 for a single number.
// A float3 is a tensor with 3 numbers, a float3[] has a row for each, and a float4x4 is 4
// by 4.
func tensorType(t string) (elem string, rank int, ok bool) {
	elem = t
	if width(t) > 0 {
		if t == mat4 || strings.HasSuffix(t, "]") {
			return "float", 2, true
		}
		return "float", 1, true
	}
	if i := strings.IndexByte(t, '['); i >= 0 {
		elem, rank = t[:i], 1+strings.Count(t, ",")
	}
	ok = tensorKinds[elem] != "" && strings.Count(t, "[") <= 1 && (elem != "boolean" || rank == 0)
	return elem, rank, ok
}

// width is what the last size of a tensor has to be for a small vector, or 0.
func width(t string) int {
	if t == mat4 || isVec(strings.TrimSuffix(t, "[]")) {
		return int(t[5] - '0')
	}
	return 0
}

func joinPath(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

func (p *Program) toSafetensors(v any, t string) ([]byte, error) {
	type tensor struct {
		path, kind string
		shape      []int
		data       []byte
	}
	var tensors []tensor
	var words []string
	total := 0
	path := map[uintptr]bool{}
	var visit func(v any, t, at string) error
	visit = func(v any, t, at string) error {
		if elem, _, ok := tensorType(t); ok {
			x := tensor{path: at, kind: tensorKinds[elem]}
			if w := width(t); w > 0 && t != mat4 && !isVec(t) {
				rows := v.([]any)
				x.shape = []int{len(rows), w}
				if total += 4 * w * len(rows); total > p.maxMemory {
					return errMemory
				}
				for _, row := range rows {
					for _, f := range row.([]float32) {
						x.data = binary.LittleEndian.AppendUint32(x.data, math.Float32bits(f))
					}
				}
				tensors = append(tensors, x)
				return nil
			}
			switch v := v.(type) {
			case float64:
				x.data = appendNumber(nil, v, elem)
			case bool:
				x.data = []byte{0}
				if v {
					x.data[0] = 1
				}
			default:
				list, _ := listOf(v)
				x.shape = []int{list.n}
				if g, ok := v.(*Grid); ok {
					x.shape, v = g.Shape, g.data()
					list, _ = listOf(v)
				}
				if total += list.n * tensorSizes[x.kind]; total > p.maxMemory {
					return errMemory
				}
				x.data = make([]byte, 0, list.n*tensorSizes[x.kind])
				switch v := v.(type) {
				case []byte:
					x.data = append(x.data, v...)
				case []float32:
					for _, f := range v {
						if elem == "half" {
							x.data = binary.LittleEndian.AppendUint16(x.data, toHalf(f))
						} else {
							x.data = binary.LittleEndian.AppendUint32(x.data, math.Float32bits(f))
						}
					}
				default:
					for i := range list.n {
						x.data = appendNumber(x.data, list.at(i).(float64), elem)
					}
				}
			}
			tensors = append(tensors, x)
			return nil
		}
		if isArray(t) {
			for i, x := range v.([]any) {
				if err := visit(x, elem(t), joinPath(at, strconv.Itoa(i))); err != nil {
					return err
				}
			}
			return nil
		}
		fields, ok := p.types.Archetypes[t]
		if !ok {
			words = append(words, quote(at)+":"+quote(v.(string)))
			return nil
		}
		self := reflect.ValueOf(v).Pointer()
		if path[self] {
			return &Error{"TypeError", "this archetype contains itself, so it cannot become safetensors"}
		}
		path[self] = true
		defer delete(path, self)
		for _, f := range fields {
			if err := visit(v.(map[string]any)[f[0]], f[1], joinPath(at, f[0])); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(v, t, ""); err != nil {
		return nil, err
	}
	// The largest numbers go first, so that all of them are aligned.
	slices.SortStableFunc(tensors, func(a, b tensor) int { return tensorSizes[b.kind] - tensorSizes[a.kind] })
	var entries []string
	if words != nil {
		entries = append(entries, `"__metadata__":{`+strings.Join(words, ",")+"}")
	}
	at := 0
	for _, x := range tensors {
		shape := strings.ReplaceAll(strings.Trim(fmt.Sprint(x.shape), "[]"), " ", ",")
		entries = append(entries, fmt.Sprintf(`%s:{"dtype":"%s","shape":[%s],"data_offsets":[%d,%d]}`, quote(x.path), x.kind, shape, at, at+len(x.data)))
		at += len(x.data)
	}
	header := "{" + strings.Join(entries, ",") + "}"
	header += strings.Repeat(" ", -len(header)&7)
	out := append(binary.LittleEndian.AppendUint64(make([]byte, 0, 8+len(header)+at), uint64(len(header))), header...)
	for _, x := range tensors {
		out = append(out, x.data...)
	}
	return out, nil
}

func appendNumber(b []byte, x float64, elem string) []byte {
	switch elem {
	case "number":
		return binary.LittleEndian.AppendUint64(b, math.Float64bits(x))
	case "float":
		return binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(x)))
	case "half":
		return binary.LittleEndian.AppendUint16(b, toHalf(float32(x)))
	}
	if elem == "int" {
		return binary.LittleEndian.AppendUint32(b, uint32(toInt(x)))
	}
	return append(b, toByte(x))
}

type savedTensor struct {
	kind  string
	shape []int
	data  []byte
}

var errSafetensors = errors.New("this is not safetensors")

// wholeNumbers reads a list of sizes or places.
func wholeNumbers(v any) ([]int, bool) {
	list, ok := v.([]any)
	out := make([]int, 0, len(list))
	for _, x := range list {
		f, isNumber := x.(float64)
		if !isNumber || f != math.Trunc(f) || f < 0 || f > 1<<53-1 {
			return nil, false
		}
		out = append(out, int(f))
	}
	return out, ok
}

func openSafetensors(file []byte) (tensors map[string]savedTensor, words map[string]string, err error) {
	if len(file) < 8 {
		return nil, nil, errSafetensors
	}
	size := binary.LittleEndian.Uint64(file)
	if size > uint64(len(file)-8) {
		return nil, nil, errSafetensors
	}
	text, data := file[8:8+size], file[8+size:]
	var header map[string]any
	if !utf8.Valid(text) || json.Unmarshal(bytes.TrimSpace(text), &header) != nil || header == nil {
		return nil, nil, errSafetensors
	}
	tensors, words = map[string]savedTensor{}, map[string]string{}
	for name, v := range header {
		entry, ok := v.(map[string]any)
		if !ok {
			return nil, nil, errSafetensors
		}
		if name == "__metadata__" {
			for k, w := range entry {
				if words[k], ok = w.(string); !ok {
					return nil, nil, errSafetensors
				}
			}
			continue
		}
		kind, ok1 := entry["dtype"].(string)
		shape, ok2 := wholeNumbers(entry["shape"])
		at, ok3 := wholeNumbers(entry["data_offsets"])
		if !ok1 || !ok2 || !ok3 || len(at) != 2 || at[0] > at[1] || at[1] > len(data) {
			return nil, nil, errSafetensors
		}
		if each := tensorSizes[kind]; each != 0 {
			n := float64(each) // which cannot overflow
			for _, s := range shape {
				n *= float64(s)
			}
			if n != float64(at[1]-at[0]) {
				return nil, nil, errSafetensors
			}
		}
		tensors[name] = savedTensor{kind, shape, data[at[0]:at[1]]}
	}
	return tensors, words, nil
}

// number reads the i-th one.
func (s savedTensor) number(i int) float64 {
	b, le := s.data[i*tensorSizes[s.kind]:], binary.LittleEndian
	switch s.kind {
	case "F64":
		return math.Float64frombits(le.Uint64(b))
	case "F32":
		return float64(math.Float32frombits(le.Uint32(b)))
	case "F16":
		return float64(fromHalf(le.Uint16(b)))
	case "BF16":
		return float64(math.Float32frombits(uint32(le.Uint16(b)) << 16))
	case "I64":
		return float64(int64(le.Uint64(b)))
	case "I32":
		return float64(int32(le.Uint32(b)))
	case "I16":
		return float64(int16(le.Uint16(b)))
	case "I8":
		return float64(int8(b[0]))
	case "U64":
		return float64(le.Uint64(b))
	case "U32":
		return float64(le.Uint32(b))
	case "U16":
		return float64(le.Uint16(b))
	case "BOOL":
		if b[0] != 0 {
			return 1
		}
		return 0
	}
	return float64(b[0])
}

func (s savedTensor) fits(elem string) bool {
	switch elem {
	case "int":
		return slices.Contains([]string{"I32", "I16", "U16", "I8", "U8", "BOOL"}, s.kind)
	case "byte":
		return s.kind == "U8" || s.kind == "BOOL"
	case "tiny":
		return s.kind == "I8"
	case "boolean":
		return s.kind == "BOOL"
	}
	return tensorSizes[s.kind] != 0
}

func (p *Program) parseSafetensors(file []byte, t string) (any, error) {
	tensors, words, err := openSafetensors(file)
	if err != nil {
		return nil, err
	}
	var visit func(t, path string) (any, error)
	visit = func(t, path string) (any, error) {
		if elem, rank, ok := tensorType(t); ok {
			s, ok := tensors[path]
			if !ok {
				return nil, fmt.Errorf("'%s' is missing", path)
			}
			if !s.fits(elem) {
				return nil, fmt.Errorf("'%s' holds %s, which does not fit %s", path, s.kind, ritualType(elem))
			}
			n := len(s.data) / tensorSizes[s.kind]
			wide := width(t)
			if len(s.shape) != rank && !(rank == 0 && n == 1) || wide > 0 && s.shape[rank-1] != wide || t == mat4 && s.shape[0] != 4 {
				return nil, fmt.Errorf("'%s' has the shape [%s], which does not fit %s", path, strings.ReplaceAll(strings.Trim(fmt.Sprint(s.shape), "[]"), " ", ", "), ritualType(t))
			}
			if rank == 0 {
				if elem == "boolean" {
					return s.number(0) != 0, nil
				}
				return s.number(0), nil
			}
			g := &Grid{Shape: s.shape}
			switch elem {
			case "number":
				list := make([]any, n)
				for i := range list {
					list[i] = s.number(i)
				}
				return list, nil
			case "int":
				g.Ints = make([]int32, n)
				for i := range g.Ints {
					g.Ints[i] = int32(s.number(i))
				}
			case "byte":
				g.Bytes = make([]byte, n)
				for i := range g.Bytes {
					g.Bytes[i] = byte(s.number(i))
				}
			case "tiny":
				g.Tinies = make([]int8, n)
				for i := range g.Tinies {
					g.Tinies[i] = int8(s.number(i))
				}
			default:
				g.Floats = make([]float32, n)
				for i := range g.Floats {
					g.Floats[i] = float32(s.number(i))
				}
			}
			if wide > 0 && t != mat4 && rank == 2 {
				rows := make([]any, s.shape[0])
				for i := range rows {
					rows[i] = g.Floats[i*wide : (i+1)*wide : (i+1)*wide]
				}
				return rows, nil
			}
			if rank == 1 {
				return g.data(), nil
			}
			return g, nil
		}
		if isArray(t) { // what is there, in order; there may be gaps
			found := map[int]bool{}
			look := func(name string) {
				rest := name
				if path != "" {
					var ok bool
					if rest, ok = strings.CutPrefix(name, path+"."); !ok {
						return
					}
				}
				first, _, _ := strings.Cut(rest, ".")
				if i, err := strconv.Atoi(first); err == nil && i >= 0 && len(first) <= 9 && strconv.Itoa(i) == first {
					found[i] = true
				}
			}
			for name := range tensors {
				look(name)
			}
			for name := range words {
				look(name)
			}
			var places []int
			for i := range found {
				places = append(places, i)
			}
			slices.Sort(places)
			out := []any{}
			for _, i := range places {
				x, err := visit(elem(t), joinPath(path, strconv.Itoa(i)))
				if err != nil {
					return nil, err
				}
				out = append(out, x)
			}
			return out, nil
		}
		if fields, ok := p.types.Archetypes[t]; ok {
			archetype := make(map[string]any, len(fields))
			for _, f := range fields {
				x, err := visit(f[1], joinPath(path, f[0]))
				if err != nil {
					return nil, err
				}
				archetype[f[0]] = x
			}
			return archetype, nil
		}
		word, ok := words[path]
		if !ok {
			return nil, fmt.Errorf("'%s' is missing", path)
		}
		if names := p.types.Glyphs[t]; t != "string" && !slices.Contains(names, word) {
			return nil, fmt.Errorf("'%s': expected one of the %s values (%s)", path, t, strings.Join(names, ", "))
		}
		return word, nil
	}
	return visit(t, "")
}
