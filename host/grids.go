package host

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Grid is a matrix of a program, or something with more directions. It holds
// Floats for float[,] and half[,], Ints for int[,], Bytes for byte[,] and Tinies for tiny[,], row by
// row. A slice of rows, such as [][]float32, can be used instead of one.
type Grid struct {
	Shape  []int
	Floats []float32
	Ints   []int32
	Bytes  []byte
	Tinies []int8
}

// A small vector is a list of floats outside. In the program it has no header, and is
// right inside what has it; its bits here are its address. See compiler/lanes.go.
const mat4 = "float4x4"

func isVec(t string) bool { return t == "float2" || t == "float3" || t == "float4" }

// sizeOf is what a value takes in an archetype or array, in bytes.
func sizeOf(t string) uint32 {
	if t == "float3" || t == "float4" {
		return 16
	}
	return 8
}

// checkSize makes sure that a small vector has the right one.
func checkSize(n int, t string) error {
	if isVec(t) && n != int(t[5]-'0') {
		return fmt.Errorf("a %s has %c numbers, got %d", t, t[5], n)
	}
	return nil
}

func isGrid(t string) bool   { return strings.HasSuffix(t, ",]") || t == mat4 }
func isNumber(t string) bool { return t == "number" || isSmall(t) }
func isSmall(t string) bool {
	return t == "float" || t == "half" || t == "int" || t == "byte" || t == "tiny"
}

// base returns what a list or grid holds in the end.
func base(t string) string {
	if t == mat4 {
		return "float"
	}
	return t[:max(strings.IndexByte(t, '['), 0)]
}

// isPacked reports whether t is an array or grid of floats, bytes or the like.
func isPacked(t string) bool { return isSmall(base(t)) && strings.Count(t, "[") == 1 || t == mat4 }

func rank(t string) int {
	if t == mat4 {
		return 2
	}
	return 1 + strings.Count(t, ",")
}

// elemSize is the size in bytes of what an array or grid of type t holds.
func elemSize(t string) int {
	switch {
	case !isPacked(t):
		return int(sizeOf(elem(t)))
	case base(t) == "float", base(t) == "int":
		return 4
	case base(t) == "half":
		return 2
	}
	return 1
}

// toHalf returns the closest 16-bit float, as a program does it: from 32 bits.
func toHalf(f float32) uint16 {
	const up, down = 0x1p112, 0x1p-110
	w := math.Float32bits(f)
	bias := max(w<<1&0xff000000, 0x71000000)
	b := math.Float32bits(math.Float32frombits(bias>>1+0x07800000) + float32(float32(math.Abs(float64(f)))*up)*down)
	h := b>>13&0x7c00 + b&0xfff
	if f != f {
		h = 0x7e00
	}
	return uint16(w>>16&0x8000 | h)
}

func fromHalf(h uint16) float32 {
	x := math.Float32frombits(uint32(h&0x7fff)<<13) * 0x1p112
	b := math.Float32bits(x)
	if x >= 65536 || x != x {
		b |= 0x7f800000
	}
	return math.Float32frombits(b | uint32(h&0x8000)<<16)
}

// fit rounds a number to what a t can hold.
func fit(x float64, t string) float64 {
	switch t {
	case "float":
		return float64(float32(x))
	case "half":
		return float64(fromHalf(toHalf(float32(x))))
	case "int":
		return float64(toInt(x))
	case "byte":
		return float64(toByte(x))
	case "tiny":
		return float64(int8(toByte(x)))
	}
	return x
}

// checkSmall says why a number from outside is no t, if so.
func checkSmall(x float64, t string) error {
	whole := x == math.Trunc(x)
	if t == "int" && !(whole && x >= math.MinInt32 && x <= math.MaxInt32) {
		return errors.New("expected an int (-2147483648 to 2147483647)")
	}
	if t == "byte" && !(whole && x >= 0 && x <= 255) {
		return errors.New("expected a byte (0 to 255)")
	}
	if t == "tiny" && !(whole && x >= -128 && x <= 127) {
		return errors.New("expected a tiny (-128 to 127)")
	}
	return nil
}

// toByte converts a number like a program does when it stores one in a byte.
func toByte(x float64) byte {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return byte(int64(math.Mod(math.Trunc(x), 256)))
}

// toInt does that for an int.
func toInt(x float64) int32 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0
	}
	return int32(int64(math.Mod(math.Trunc(x), 1<<32)))
}

// short leaves out the digits of a float or half that only come from rounding.
func short(x float64, t string) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) || x == 0 || t == "half" && x == math.Trunc(x) {
		return x
	}
	for digits := 1; digits <= 9; digits++ {
		y, err := strconv.ParseFloat(precise(x, digits), 64)
		if err == nil && fit(y, t) == x {
			return y
		}
	}
	return x
}

// precise is toPrecision in JavaScript: a number halfway between two goes away from zero.
func precise(x float64, digits int) string {
	next := strconv.FormatFloat(x, 'e', digits, 64)
	if v, _ := strconv.ParseFloat(next, 64); v == x && next[strings.IndexByte(next, 'e')-1] == '5' {
		x = math.Nextafter(x, math.Copysign(math.Inf(1), x))
	}
	return strconv.FormatFloat(x, 'e', digits-1, 64)
}

func formatOfType(x float64, t string) string {
	if t == "float" || t == "half" {
		x = short(x, t)
	}
	return formatNumber(x)
}

// list is any list from a program. The elements of a grid are its rows.
type list struct {
	n  int
	at func(i int) any
}

func listOf(v any) (list, bool) {
	switch v := v.(type) {
	case []any:
		return list{len(v), func(i int) any { return v[i] }}, true
	case []float32:
		return list{len(v), func(i int) any { return float64(v[i]) }}, true
	case []int32:
		return list{len(v), func(i int) any { return float64(v[i]) }}, true
	case []byte:
		return list{len(v), func(i int) any { return float64(v[i]) }}, true
	case []int8:
		return list{len(v), func(i int) any { return float64(v[i]) }}, true
	case *Grid:
		if len(v.Shape) == 0 {
			return list{}, true
		}
		shape, size := v.Shape[1:], 1
		for _, n := range shape {
			size *= n
		}
		return list{v.Shape[0], func(i int) any {
			from, to := i*size, (i+1)*size
			row := &Grid{Shape: shape}
			switch {
			case v.Bytes != nil:
				row.Bytes = v.Bytes[from:to]
			case v.Ints != nil:
				row.Ints = v.Ints[from:to]
			case v.Tinies != nil:
				row.Tinies = v.Tinies[from:to]
			default:
				row.Floats = v.Floats[from:to]
			}
			if len(shape) == 1 {
				return row.data()
			}
			return row
		}}, true
	}
	return list{}, false
}

// data returns the numbers, all in one slice.
func (g *Grid) data() any {
	switch {
	case g.Bytes != nil:
		return g.Bytes
	case g.Ints != nil:
		return g.Ints
	case g.Tinies != nil:
		return g.Tinies
	}
	return g.Floats
}

// packed copies an array or grid from the program.
func (l *lifter) packed(ptr uint32, t string) any {
	n, data := int(l.p.u32(ptr)), l.p.u32(ptr+8)
	size := n * elemSize(t)
	l.take(size)
	raw, ok := l.p.mod.Memory().Read(data, uint32(size))
	if !ok {
		panic(errMemory)
	}
	g := &Grid{}
	switch base(t) {
	case "float":
		g.Floats = make([]float32, n)
		for i := range g.Floats {
			g.Floats[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
		}
	case "half":
		g.Floats = make([]float32, n)
		for i := range g.Floats {
			g.Floats[i] = fromHalf(binary.LittleEndian.Uint16(raw[2*i:]))
		}
	case "int":
		g.Ints = make([]int32, n)
		for i := range g.Ints {
			g.Ints[i] = int32(binary.LittleEndian.Uint32(raw[4*i:]))
		}
	case "byte":
		g.Bytes = append(make([]byte, 0, n), raw...)
	case "tiny":
		g.Tinies = make([]int8, n)
		for i := range g.Tinies {
			g.Tinies[i] = int8(raw[i])
		}
	}
	if isGrid(t) {
		product := 1
		for i := range rank(t) {
			g.Shape = append(g.Shape, int(l.p.u32(ptr+12+4*uint32(i))))
			product *= g.Shape[i]
		}
		if product != n { // only if the program is broken
			panic(errMemory)
		}
		return g
	}
	return g.data()
}

var errRows = errors.New("all rows must be as long as the first")

// numbers appends the numbers in v, which has the given number of directions, and
// checks that it has the shape. Sizes that are not known yet are -1.
func numbers(v reflect.Value, shape []int, add func(float64)) error {
	for v.Kind() == reflect.Interface || v.Kind() == reflect.Pointer && !v.IsNil() {
		v = v.Elem()
	}
	if len(shape) == 0 {
		switch {
		case !v.IsValid():
			return errors.New("expected a number, got nil")
		case v.CanFloat():
			add(v.Float())
		case v.CanInt():
			add(float64(v.Int()))
		case v.CanUint():
			add(float64(v.Uint()))
		default:
			return fmt.Errorf("expected a number, got %s", v.Type())
		}
		return nil
	}
	if v.IsValid() && v.Type() == reflect.TypeFor[Grid]() { // all rows from here on
		g := v.Interface().(Grid)
		if len(g.Shape) != len(shape) {
			return errors.New("expected rows of numbers")
		}
		for i, n := range g.Shape {
			if shape[i] >= 0 && shape[i] != n {
				return errRows
			}
			shape[i] = n
		}
		return numbers(reflect.ValueOf(g.data()), []int{-1}, add)
	}
	if !v.IsValid() || v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return errors.New("expected rows of numbers")
	}
	if shape[0] < 0 {
		shape[0] = v.Len()
	} else if shape[0] != v.Len() {
		return errRows
	}
	for i := range v.Len() {
		if err := numbers(v.Index(i), shape[1:], add); err != nil {
			return err
		}
	}
	return nil
}

// count returns how many numbers of a kind there are.
func (g *Grid) count(kind string) int {
	switch kind {
	case "int":
		return len(g.Ints)
	case "byte":
		return len(g.Bytes)
	case "tiny":
		return len(g.Tinies)
	}
	return len(g.Floats)
}

// toGrid makes a grid, or for a plain array one with a single size, of a Go value.
func toGrid(v reflect.Value, t string) (*Grid, error) {
	g, err := anyGrid(v, t)
	if err == nil && t == mat4 && !slices.Equal(g.Shape, []int{4, 4}) {
		return nil, errors.New("a float4x4 has 4 rows with 4 numbers each")
	}
	return g, err
}

func anyGrid(v reflect.Value, t string) (*Grid, error) {
	g := &Grid{}
	kind := base(t)
	isFloat := kind == "float" || kind == "half"
	switch x := v.Interface().(type) {
	case []float32:
		if isFloat && rank(t) == 1 {
			return &Grid{Shape: []int{len(x)}, Floats: x}, nil
		}
	case []int32:
		if kind == "int" && rank(t) == 1 {
			return &Grid{Shape: []int{len(x)}, Ints: x}, nil
		}
	case []byte:
		if kind == "byte" && rank(t) == 1 {
			return &Grid{Shape: []int{len(x)}, Bytes: x}, nil
		}
	case []int8:
		if kind == "tiny" && rank(t) == 1 {
			return &Grid{Shape: []int{len(x)}, Tinies: x}, nil
		}
	case Grid:
		g = &x
	case *Grid:
		if x == nil {
			return nil, fmt.Errorf("expected %s, got nil", t)
		}
		g = x
	}
	if g.Shape != nil {
		n, size := 1, g.count(kind)
		for _, s := range g.Shape {
			if s < 0 || s > math.MaxInt32 {
				size = -1
				break
			}
			n *= s
			if n > math.MaxInt32 {
				size = -1
				break
			}
		}
		if len(g.Shape) != rank(t) || n != size {
			return nil, fmt.Errorf("this grid does not fit %s", t)
		}
		return g, nil
	}
	g.Shape = slices.Repeat([]int{-1}, rank(t))
	err := numbers(v, g.Shape, func(x float64) {
		switch {
		case isFloat:
			g.Floats = append(g.Floats, float32(x))
		case kind == "int":
			g.Ints = append(g.Ints, toInt(x))
		case kind == "byte":
			g.Bytes = append(g.Bytes, toByte(x))
		default:
			g.Tinies = append(g.Tinies, int8(toByte(x)))
		}
	})
	for i, n := range g.Shape {
		g.Shape[i] = max(n, 0) // there was no row to tell
	}
	return g, err
}

// packed copies an array or grid of floats or bytes to the program.
func (l *lowerer) packed(v reflect.Value, t string) (uint64, error) {
	g, err := toGrid(v, t)
	if err != nil {
		return 0, err
	}
	header := 12
	if isGrid(t) {
		header += 4 * len(g.Shape)
	}
	n := g.count(base(t))
	ptr, err := l.alloc(header)
	if err != nil {
		return 0, err
	}
	data, err := l.alloc(n * elemSize(t))
	if err != nil {
		return 0, err
	}
	l.p.setU32(ptr, uint32(n))
	l.p.setU32(ptr+4, uint32(n))
	l.p.setU32(ptr+8, data)
	for i := 12; i < header; i += 4 {
		l.p.setU32(ptr+uint32(i), uint32(g.Shape[(i-12)/4]))
	}
	if n > 0 {
		mem := l.p.memory()[data:]
		switch base(t) {
		case "int":
			for i, x := range g.Ints {
				binary.LittleEndian.PutUint32(mem[4*i:], uint32(x))
			}
		case "byte":
			copy(mem, g.Bytes)
		case "tiny":
			for i, x := range g.Tinies {
				mem[i] = byte(x)
			}
		case "half":
			for i, x := range g.Floats {
				binary.LittleEndian.PutUint16(mem[2*i:], toHalf(x))
			}
		default:
			for i, x := range g.Floats {
				binary.LittleEndian.PutUint32(mem[4*i:], math.Float32bits(x))
			}
		}
	}
	return uint64(ptr), nil
}

func parseHex(s string) ([]byte, error) {
	if strings.Trim(s, "0123456789abcdefABCDEF") != "" || strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) }) {
		return nil, errors.New("this is not hex")
	}
	if len(s)%2 != 0 {
		return nil, errors.New("hex needs two digits for every byte")
	}
	return hex.DecodeString(s)
}
