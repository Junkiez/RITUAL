//go:build llvm22

package native

import (
	"encoding/json"
	"io"
)

// Serve does what packed.go asks for.
func Serve(in io.Reader, out io.Writer) error {
	var o order
	if err := json.NewDecoder(in).Decode(&o); err != nil {
		return err
	}
	if o.Out == "" {
		header, err := Header(o.Wasm)
		if err == nil {
			_, err = io.WriteString(out, header)
		}
		return err
	}
	o.Options.eager, o.Options.count = o.Eager, o.Count
	return Build(o.Wasm, o.Out, o.Options)
}
