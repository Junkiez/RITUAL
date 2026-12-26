// Command build makes the files of the playground that come from elsewhere in this
// repository: go run ./playground/build
package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"ritual/compiler"
	"ritual/gpu/shader"
)

type source struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

func check[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func main() {
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join("playground", name), data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
	out := check(compiler.BuildFile("self/compiler.rit", "compiler.wasm"))
	write("compiler.wasm", out.Wasm)
	write("compiler.js", out.JS)
	// To run programs, and for the modules of those that somebody exports.
	for _, name := range []string{"loader.js", "formats.js", "safetensors.js", "webgpu.js"} {
		text := string(check(os.ReadFile(filepath.Join("compiler", name))))
		write(name, []byte(shader.Fill(text)))
	}
	// The compiler's own source, so that it can compile itself there.
	files := []source{{Path: "self/compiler.rit"}}
	for _, path := range check(filepath.Glob("self/*.rit")) {
		if path = filepath.ToSlash(path); path != files[0].Path {
			files = append(files, source{Path: path})
		}
	}
	for i := range files {
		files[i].Text = string(check(os.ReadFile(files[i].Path)))
	}
	write("sources.json", check(json.Marshal(files)))
}
