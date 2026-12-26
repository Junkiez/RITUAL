// Package shader has the programs that run on graphics cards, in WGSL, for
// JavaScript and for Go.
package shader

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed multiply.wgsl
var Multiply string

// Chant is what the shaders of chants with @gpu have in common.
//
//go:embed chant.wgsl
var Chant string

// Fill puts the shaders into compiler/webgpu.js.
func Fill(webgpu string) string {
	quote := func(s string) string {
		b, _ := json.Marshal(s) // cannot fail for a string; also valid JS
		return string(b)
	}
	return strings.NewReplacer(`"$SHADER"`, quote(Multiply), `"$CHANT"`, quote(Chant)).Replace(webgpu)
}
