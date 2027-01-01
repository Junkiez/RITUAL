package host

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/tetratelabs/wazero/api"
)

// readMetadata finds the "ritual" section of a wasm file.
func readMetadata(wasm []byte) (types metadata, err error) {
	data := customSection(wasm, "ritual")
	if data == nil {
		return types, errors.New("not a ritual program")
	}
	err = json.Unmarshal(data, &types)
	return types, err
}

func customSection(wasm []byte, name string) []byte {
	for rest := wasm[min(8, len(wasm)):]; len(rest) > 0; {
		id := rest[0]
		size, n := binary.Uvarint(rest[1:])
		if n <= 0 || size > uint64(len(rest)-1-n) {
			return nil
		}
		section := rest[1+n:][:size]
		rest = rest[1+n+int(size):]
		if data, ok := bytes.CutPrefix(section, append([]byte{byte(len(name))}, name...)); ok && id == 0 {
			return data
		}
	}
	return nil
}

// isArray is true for grids as well: those are arrays of rows.
func isArray(t string) bool { return strings.HasSuffix(t, "]") || isVec(t) || t == mat4 }

func elem(t string) string {
	if isVec(t) {
		return "float"
	}
	if t == mat4 {
		return "float[]"
	}
	if isGrid(t) {
		return t[:len(t)-2] + "]"
	}
	return strings.TrimSuffix(t, "[]")
}

// slot is a variable and its type, stored as [index, type].
type slot struct {
	Index int
	Type  string
}

func (s *slot) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &[]any{&s.Index, &s.Type})
}

// ---- From wasm to Go ----

// str reads words. Broken surrogate pairs become U+FFFD.
func (p *Program) str(ptr uint32) string {
	mem := p.memory()[ptr:]
	units := make([]uint16, binary.LittleEndian.Uint32(mem))
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(mem[4+2*i:])
	}
	return string(utf16.Decode(units))
}

// lifter copies values to Go. It keeps one archetype one map, and ends cycles.
//
// Anything here may come from a program that is broken or hostile. A deep value
// would overflow the stack of Go, which nothing can survive, and one that
// contains the same array many times would be far larger in Go than it was.
type lifter struct {
	p     *Program
	seen  map[uint32]map[string]any
	left  int // bytes that may still be copied
	depth int
	kinds bool // note which archetype of a spirit something is
}

func (p *Program) newLifter() *lifter {
	return &lifter{p: p, seen: map[uint32]map[string]any{}, left: p.maxMemory}
}

// lift copies a single value.
// liftToShow is for values that only become text.
func (p *Program) liftToShow(bits uint64, t string) (any, error) {
	l := p.newLifter()
	l.kinds = true
	return l.lift(bits, t)
}

func (p *Program) lift(bits uint64, t string) (any, error) { return p.newLifter().lift(bits, t) }

func (l *lifter) lift(bits uint64, t string) (v any, err error) {
	defer func() {
		switch e := recover().(type) {
		case nil:
		case *Error:
			v, err = nil, e
		default:
			panic(e)
		}
	}()
	if err := l.p.lookAt(uint32(bits), t); err != nil {
		return nil, err
	}
	l.depth = 0
	return l.value(bits, t), nil
}

func (l *lifter) take(size int) {
	if l.left -= size; l.left < 0 {
		panic(errMemory)
	}
}

func (l *lifter) value(bits uint64, t string) any {
	if l.depth++; l.depth > maxDepth {
		panic(errDeep)
	}
	defer func() { l.depth-- }()
	l.take(8)
	ptr := uint32(bits)
	if base, maybe := strings.CutSuffix(t, "?"); maybe {
		if ptr == 0 {
			return nil
		}
		t = base
	}
	if slices.Contains(l.p.types.Spirits, t) {
		t = l.p.types.Kinds[l.p.u32(ptr-8)-1]
	}
	switch {
	case isNumber(t):
		return api.DecodeF64(bits)
	case t == "boolean":
		return ptr != 0
	case t == "string":
		l.take(2 * int(l.p.u32(ptr)))
		return l.p.str(ptr)
	case isPacked(t):
		return l.packed(ptr, t)
	case isVec(t):
		out := make([]float32, t[5]-'0')
		for i := range out {
			out[i] = math.Float32frombits(l.p.u32(ptr + 4*uint32(i)))
		}
		return out
	case isArray(t):
		each := sizeOf(elem(t))
		l.take(int(each) * int(l.p.u32(ptr)))
		out := make([]any, l.p.u32(ptr))
		data := l.p.u32(ptr + 8)
		for i := range out {
			out[i] = l.value(l.p.read(data+uint32(i)*each, elem(t)), elem(t))
		}
		return out
	}
	if names, ok := l.p.types.Glyphs[t]; ok {
		return names[ptr]
	}
	archetype, ok := l.seen[ptr]
	if !ok {
		l.take(8 * len(l.p.types.Archetypes[t]))
		archetype = map[string]any{}
		l.seen[ptr] = archetype
		if l.kinds && slices.Contains(l.p.types.Kinds, t) {
			archetype[kindKey] = t
		}
		for _, f := range l.p.types.Archetypes[t] {
			archetype[f[0]] = l.value(l.p.read(ptr, f[1]), f[1])
			ptr += sizeOf(f[1])
		}
	}
	return archetype
}

// kindKey is where show finds which archetype of a spirit something is.
const kindKey = "\x00kind"

// Convert stores a result of Call in the variable that target points to, which
// may have a more precise type: any number type, a slice, or a struct for a
// archetype. A field matches the exported struct field of the same name, ignoring
// case, or the one with the tag `ritual:"name"`.
func Convert(value, target any) error {
	dst := reflect.ValueOf(target)
	if dst.Kind() != reflect.Pointer || dst.IsNil() {
		return errors.New("the target must be a pointer")
	}
	return convert(dst.Elem(), value)
}

func convert(dst reflect.Value, value any) error {
	return (&converter{made: map[made]reflect.Value{}}).set(dst, value, 0)
}

type made struct {
	archetype uintptr
	t         reflect.Type
}

type converter struct{ made map[made]reflect.Value } // pointers to structs

const maxDepth = 10000

func (c *converter) set(dst reflect.Value, value any, depth int) error {
	if depth > maxDepth {
		return errors.New("this archetype contains itself; use pointers to structs")
	}
	if value == nil {
		dst.SetZero()
		return nil
	}
	src := reflect.ValueOf(value)
	if src.Type().AssignableTo(dst.Type()) {
		dst.Set(src)
		return nil
	}
	mismatch := fmt.Errorf("cannot use %s as %s", describe(value), dst.Type())
	if g, ok := value.(*Grid); ok && dst.Type() == reflect.TypeFor[Grid]() {
		dst.Set(reflect.ValueOf(*g))
		return nil
	}
	if _, isAny := value.([]any); !isAny {
		if list, ok := listOf(value); ok && (dst.Kind() == reflect.Slice || dst.Kind() == reflect.Array && dst.Len() == list.n) {
			out := reflect.New(dst.Type()).Elem()
			if dst.Kind() == reflect.Slice {
				out = reflect.MakeSlice(dst.Type(), list.n, list.n)
			}
			for i := range list.n {
				if err := c.set(out.Index(i), list.at(i), depth+1); err != nil {
					return err
				}
			}
			dst.Set(out)
			return nil
		}
	}
	switch v := value.(type) {
	case float64:
		switch {
		case dst.CanFloat():
			dst.SetFloat(v)
			return nil
		case dst.CanInt() && v == math.Trunc(v) && math.Abs(v) < 1<<63 && !dst.OverflowInt(int64(v)):
			dst.SetInt(int64(v))
			return nil
		case dst.CanUint() && v == math.Trunc(v) && v >= 0 && v < 1<<64 && !dst.OverflowUint(uint64(v)):
			dst.SetUint(uint64(v))
			return nil
		case dst.CanInt() || dst.CanUint():
			return fmt.Errorf("%s does not fit in %s", formatNumber(v), dst.Type())
		}
	case string:
		if dst.Kind() == reflect.String {
			dst.SetString(v)
			return nil
		}
	case bool:
		if dst.Kind() == reflect.Bool {
			dst.SetBool(v)
			return nil
		}
	case []any:
		if dst.Kind() == reflect.Slice {
			out := reflect.MakeSlice(dst.Type(), len(v), len(v))
			for i, x := range v {
				if err := c.set(out.Index(i), x, depth+1); err != nil {
					return err
				}
			}
			dst.Set(out)
			return nil
		}
	case map[string]any:
		if dst.Kind() == reflect.Pointer && dst.Type().Elem().Kind() == reflect.Struct {
			key := made{src.Pointer(), dst.Type()}
			if ptr, ok := c.made[key]; ok {
				dst.Set(ptr)
				return nil
			}
			ptr := reflect.New(dst.Type().Elem())
			c.made[key] = ptr
			dst.Set(ptr)
			return c.set(ptr.Elem(), value, depth+1)
		}
		if dst.Kind() == reflect.Struct {
			for name, x := range v {
				if f := structField(dst, name); f.IsValid() {
					if err := c.set(f, x, depth+1); err != nil {
						return fmt.Errorf("%s: %w", name, err)
					}
				}
			}
			return nil
		}
	}
	return mismatch
}

func describe(v any) string {
	switch v.(type) {
	case float64:
		return "a number"
	case string:
		return "words"
	case bool:
		return "a thuth"
	case []any, []float32, []int32, []byte, []int8:
		return "an array"
	case *Grid:
		return "a matrix"
	case map[string]any:
		return "an archetype"
	}
	return fmt.Sprintf("%T", v)
}

func structField(v reflect.Value, name string) reflect.Value {
	var found reflect.Value
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !f.IsExported() {
			continue
		}
		if tag, ok := f.Tag.Lookup("ritual"); ok {
			if tag == name {
				return v.Field(i)
			}
		} else if strings.EqualFold(f.Name, name) {
			found = v.Field(i)
		}
	}
	return found
}

// ---- From Go to wasm ----

// lowerer copies values to the memory of the program. "seen" holds the address of
// each map and pointer, for each type it was used as.
type lowerer struct {
	p    *Program
	seen map[lowered]uint32
}

type lowered struct {
	ptr uintptr
	t   string
}

func (p *Program) newLowerer() *lowerer {
	return &lowerer{p, map[lowered]uint32{}}
}

// alloc does the same as "alloc" in compiler/runtime.go; calling that one from
// here takes far longer.
func (l *lowerer) alloc(size int) (uint32, error) {
	ptr := l.p.heap.top.Get()
	end := (ptr + uint64(max(size, 1)) + 7) &^ 7
	mem := l.p.mod.Memory()
	if have := uint64(mem.Size()); end > have {
		if _, ok := mem.Grow(uint32((end - have + 65535) / 65536)); !ok {
			return 0, &Error{"RuntimeError", "out of memory"}
		}
	}
	l.p.heap.top.Set(end)
	return uint32(ptr), nil
}

func (l *lowerer) str(s string) (uint64, error) {
	units := utf16.Encode([]rune(s))
	ptr, err := l.alloc(4 + 2*len(units))
	if err != nil {
		return 0, err
	}
	mem := l.p.memory()[ptr:]
	binary.LittleEndian.PutUint32(mem, uint32(len(units)))
	for i, u := range units {
		binary.LittleEndian.PutUint16(mem[4+2*i:], u)
	}
	return uint64(ptr), nil
}

func (l *lowerer) value(v reflect.Value, t string) (uint64, error) {
	for v.Kind() == reflect.Interface {
		v = v.Elem()
	}
	fields, isArchetype := l.p.types.Archetypes[t]
	names, isGlyph := l.p.types.Glyphs[t]
	switch {
	case !v.IsValid():
	case isNumber(t):
		var x float64
		switch {
		case v.CanFloat():
			x = v.Float()
		case v.CanInt():
			x = float64(v.Int())
		case v.CanUint():
			x = float64(v.Uint())
		default:
			return 0, fmt.Errorf("expected %s, got %s", t, v.Type())
		}
		return api.EncodeF64(fit(x, t)), nil
	case isPacked(t):
		return l.packed(v, t)
	case t == "boolean" && v.Kind() == reflect.Bool:
		if v.Bool() {
			return 1, nil
		}
		return 0, nil
	case t == "string" && v.Kind() == reflect.String:
		return l.str(v.String())
	case isGlyph && v.Kind() == reflect.String:
		if i := slices.Index(names, v.String()); i >= 0 {
			return uint64(i), nil
		}
		return 0, fmt.Errorf("%q is not one of the %s values (%s)", v.String(), t, strings.Join(names, ", "))
	case isVec(t) && (v.Kind() == reflect.Slice || v.Kind() == reflect.Array):
		return l.vec(v, t)
	case isArray(t) && (v.Kind() == reflect.Slice || v.Kind() == reflect.Array):
		return l.array(v, elem(t))
	case isArchetype:
		if picture, ok := v.Interface().(image.Image); ok && t == "vision" {
			return l.picture(picture, fields)
		}
		return l.archetype(v, t, fields)
	}
	if !v.IsValid() {
		return 0, fmt.Errorf("expected %s, got nil", ritualType(t))
	}
	return 0, fmt.Errorf("expected %s, got %s", ritualType(t), v.Type())
}

// ritualType spells a type the way the program does.
func ritualType(t string) string {
	return strings.NewReplacer("string", "words", "boolean", "thuth").Replace(t)
}

// vec puts a small vector into memory; the program copies it from there.
func (l *lowerer) vec(v reflect.Value, t string) (uint64, error) {
	if err := checkSize(v.Len(), t); err != nil {
		return 0, err
	}
	ptr, err := l.alloc(16)
	if err != nil {
		return 0, err
	}
	for i := range v.Len() {
		bits, err := l.value(v.Index(i), "float")
		if err != nil {
			return 0, err
		}
		l.p.setU32(ptr+4*uint32(i), math.Float32bits(float32(api.DecodeF64(bits))))
	}
	return uint64(ptr), nil
}

func (l *lowerer) array(v reflect.Value, t string) (uint64, error) {
	items := make([]uint64, v.Len()) // may allocate, so do it first
	for i := range items {
		x, err := l.value(v.Index(i), t)
		if err != nil {
			return 0, err
		}
		items[i] = x
	}
	return l.list(items, t)
}

// list makes an array of values of type t that are in the memory already.
func (l *lowerer) list(items []uint64, t string) (uint64, error) {
	ptr, err := l.alloc(12)
	if err != nil {
		return 0, err
	}
	each := sizeOf(t)
	data, err := l.alloc(len(items) * int(each))
	if err != nil {
		return 0, err
	}
	l.p.setU32(ptr, uint32(len(items)))
	l.p.setU32(ptr+4, uint32(len(items)))
	l.p.setU32(ptr+8, data)
	for i, x := range items {
		l.p.write(data+uint32(i)*each, x, t)
	}
	return uint64(ptr), nil
}

func (l *lowerer) archetype(v reflect.Value, t string, fields [][2]string) (uint64, error) {
	var key lowered
	if v.Kind() == reflect.Pointer || v.Kind() == reflect.Map {
		if v.IsNil() {
			return 0, fmt.Errorf("expected %s, got nil", t)
		}
		key = lowered{v.Pointer(), t}
		if ptr, ok := l.seen[key]; ok {
			return uint64(ptr), nil
		}
	}
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	var field func(name string) reflect.Value
	switch {
	case v.Kind() == reflect.Struct:
		field = func(name string) reflect.Value { return structField(v, name) }
	case v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String:
		field = func(name string) reflect.Value {
			return v.MapIndex(reflect.ValueOf(name).Convert(v.Type().Key()))
		}
	default:
		return 0, fmt.Errorf("expected %s, got %s", t, v.Type())
	}
	size := uint32(0)
	for _, f := range fields {
		size += sizeOf(f[1])
	}
	tag := slices.Index(l.p.types.Kinds, t) + 1
	if tag > 0 { // it may be used as a spirit, which has to know what it is; see compiler/spirits.go
		size += 8
	}
	ptr, err := l.alloc(int(size))
	if err != nil {
		return 0, err
	}
	if tag > 0 {
		l.p.setU32(ptr, uint32(tag))
		ptr += 8
	}
	at := ptr
	if key.t != "" {
		l.seen[key] = ptr
	}
	for _, f := range fields {
		x := field(f[0])
		if !x.IsValid() {
			return 0, fmt.Errorf("this %s is missing '%s'", t, f[0])
		}
		bits, err := l.value(x, f[1])
		if err != nil {
			return 0, fmt.Errorf("%s: %w", f[0], err)
		}
		l.p.write(at, bits, f[1])
		at += sizeOf(f[1])
	}
	return uint64(ptr), nil
}

// ---- Go functions for summoned rituals ----

type hostFunc struct {
	name               string
	fn                 reflect.Value
	sig                signature
	types              Signature
	takesCtx, givesErr bool
}

var (
	ctxType = reflect.TypeFor[context.Context]()
	errType = reflect.TypeFor[error]()
)

func newHostFunc(name string, fn any, sig signature) (*hostFunc, error) {
	if d, ok := fn.(distant); ok {
		if !sig.Waits {
			return nil, fmt.Errorf("%s may take long, so it has to be summoned as distant: summon distant ritual %s(...)", name, name)
		}
		fn = d.fn
	}
	h := &hostFunc{name: name, fn: reflect.ValueOf(fn), sig: sig}
	if h.fn.Kind() != reflect.Func || h.fn.IsNil() {
		return nil, fmt.Errorf("%s must be a function, not %T", name, fn)
	}
	t := h.fn.Type()
	in, out := t.NumIn(), t.NumOut()
	if in > 0 && t.In(0) == ctxType {
		h.takesCtx = true
		in--
	}
	if out > 0 && t.Out(out-1) == errType {
		h.givesErr = true
		out--
	}
	want := 1
	if sig.Result == "void" {
		want = 0
	}
	fits := out == want || sig.Result == "void" && out == 1 // the program ignores the result
	if t.IsVariadic() || in != len(sig.Params) || !fits {
		return nil, fmt.Errorf("%s has %d parameter(s) and %d result(s) in the program, which does not fit %s", name, len(sig.Params), want, t)
	}
	return h, nil
}

func (h *hostFunc) param(i int) reflect.Type {
	if h.takesCtx {
		i++
	}
	return h.fn.Type().In(i)
}

func (h *hostFunc) call(ctx context.Context, args []reflect.Value) (reflect.Value, error) {
	if h.takesCtx {
		ctx = context.WithValue(ctx, calledAs{}, h.types)
		args = append([]reflect.Value{reflect.ValueOf(ctx)}, args...)
	}
	out := h.fn.Call(args)
	if h.givesErr {
		if err, _ := out[len(out)-1].Interface().(error); err != nil {
			return reflect.Value{}, err
		}
	}
	if h.sig.Result == "void" {
		return reflect.Value{}, nil
	}
	return out[0], nil
}

// ---- Text and numbers, as in JavaScript ----

// formatNumber does what String(x) does in JavaScript.
func formatNumber(x float64) string {
	switch {
	case math.IsNaN(x):
		return "NaN"
	case math.IsInf(x, 1):
		return "Infinity"
	case math.IsInf(x, -1):
		return "-Infinity"
	case x == 0:
		return "0" // also -0
	}
	if a := math.Abs(x); a >= 1e21 || a < 1e-6 {
		mantissa, exp, _ := strings.Cut(strconv.FormatFloat(x, 'e', -1, 64), "e")
		return mantissa + "e" + exp[:1] + strings.TrimLeft(exp[1:], "0")
	}
	return strconv.FormatFloat(x, 'f', -1, 64)
}

// text gives a value on one line, the way console.log shows it.
func (p *Program) text(v any, t string) (string, error) {
	w := &writer{limit: p.maxMemory}
	p.show(w, v, t, nil)
	return w.b.String(), w.err
}

// "outer" holds the archetypes around the value.
func (p *Program) show(w *writer, v any, t string, outer []map[string]any) {
	if w.err != nil {
		return
	}
	t = strings.TrimSuffix(t, "?")
	if v == nil {
		w.add("void")
		return
	}
	if m, ok := v.(map[string]any); ok && m[kindKey] != nil {
		t = m[kindKey].(string)
	}
	if list, ok := listOf(v); ok {
		open, comma, end := "[", ", ", "]"
		if outer == nil {
			open, comma, end = "", ",", ""
			if isGrid(t) {
				comma = "\n"
			}
		}
		w.add(open)
		for i := 0; i < list.n && w.err == nil; i++ {
			if i > 0 {
				w.add(comma)
			}
			p.show(w, list.at(i), elem(t), outer)
		}
		w.add(end)
		return
	}
	switch v := v.(type) {
	case float64:
		w.add(formatOfType(v, t))
	case bool:
		w.add(strconv.FormatBool(v))
	case string:
		if t == "string" && outer != nil {
			v = quote(v)
		}
		w.add(v)
	case map[string]any:
		if t == artifact {
			var a Artifact
			Convert(v, &a)
			kind := a.Type
			if kind == "" {
				kind = "unknown type"
			}
			w.add(fmt.Sprintf("%s (%s, %d bytes)", a.Name, kind, len(a.Bytes)))
			return
		}
		for _, o := range outer {
			if reflect.ValueOf(o).Pointer() == reflect.ValueOf(v).Pointer() {
				w.add(t + " { ... }") // it contains itself
				return
			}
		}
		outer = append(outer, v)
		if strings.HasPrefix(t, "tome<") {
			p.showTome(w, v, t, outer)
			return
		}
		w.add(t + " { ")
		for i, f := range p.types.Archetypes[t] {
			if i > 0 {
				w.add(", ")
			}
			w.add(f[0] + ": ")
			p.show(w, v[f[0]], f[1], outer)
		}
		w.add(" }")
	}
}

func (p *Program) showTome(w *writer, v map[string]any, t string, outer []map[string]any) {
	fields := p.types.Archetypes[t]
	keys, _ := listOf(v["keys"])
	values, _ := listOf(v["values"])
	if keys.n == 0 {
		w.add("{}")
		return
	}
	for i := 0; i < keys.n && w.err == nil; i++ {
		w.add(map[bool]string{true: "{ ", false: ", "}[i == 0])
		p.show(w, keys.at(i), elem(fields[0][1]), outer)
		w.add(": ")
		p.show(w, values.at(i), elem(fields[1][1]), outer)
	}
	w.add(" }")
}

// quote does what JSON.stringify does with text.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < ' ':
			if i := strings.IndexRune("\b\t\n\f\r", r); i >= 0 {
				b.WriteByte('\\')
				b.WriteByte("btnfr"[i])
			} else {
				fmt.Fprintf(&b, "\\u%04x", r)
			}
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// mathFuncs implements JavaScript's Math. The last digit may differ.
var mathFuncs = map[string]api.GoModuleFunc{
	"sin": math1(math.Sin), "cos": math1(math.Cos), "tan": math1(math.Tan),
	"asin": math1(math.Asin), "acos": math1(math.Acos), "atan": math1(math.Atan),
	"exp": math1(math.Exp), "log": math1(math.Log), "log2": math1(math.Log2), "log10": math1(math.Log10),
	"cbrt": math1(math.Cbrt), "atan2": math2(math.Atan2), "hypot": math2(math.Hypot),
	"round": math1(func(x float64) float64 { // halves go up
		r := math.Floor(x)
		if x-r >= 0.5 {
			r++
		}
		return math.Copysign(r, x)
	}),
	"sign": math1(func(x float64) float64 {
		if x == 0 || math.IsNaN(x) {
			return x
		}
		return math.Copysign(1, x)
	}),
	"pow": math2(func(x, y float64) float64 {
		if math.IsNaN(y) || math.Abs(x) == 1 && math.IsInf(y, 0) {
			return math.NaN()
		}
		return math.Pow(x, y)
	}),
	"random": func(_ context.Context, _ api.Module, stack []uint64) {
		stack[0] = api.EncodeF64(rand.Float64())
	},
}

func math1(f func(float64) float64) api.GoModuleFunc {
	return func(_ context.Context, _ api.Module, stack []uint64) {
		stack[0] = api.EncodeF64(f(api.DecodeF64(stack[0])))
	}
}

func math2(f func(a, b float64) float64) api.GoModuleFunc {
	return func(_ context.Context, _ api.Module, stack []uint64) {
		stack[0] = api.EncodeF64(f(api.DecodeF64(stack[0]), api.DecodeF64(stack[1])))
	}
}
