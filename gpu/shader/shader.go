// Package shader has the programs that run on graphics cards, in WGSL, for
// JavaScript and for Go.
package shader

import _ "embed"

//go:embed multiply.wgsl
var Multiply string
