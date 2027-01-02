//go:build llvm22 || packed

package native

// order is what the helper gets, in JSON. Without Out, it is about the header.
type order struct {
	Wasm         []byte
	Out          string
	Options      Options
	Eager, Count bool // of the options
}

// The value types of wasm.
const (
	i32  = 0x7f
	i64  = 0x7e
	f32  = 0x7d
	f64  = 0x7c
	v128 = 0x7b
	none = 0x40 // the type of a block without a result
)
