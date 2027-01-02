//go:build lld

package kit

import _ "embed"

// Packed is the kit for this system, or nil.
//
//go:embed kit.zip
var Packed []byte
