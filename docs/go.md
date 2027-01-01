# Ritual in Go programs

Package `host` runs a compiled program inside a Go program. It does what the generated JavaScript does elsewhere, on top of
[wazero](https://github.com/tetratelabs/wazero), which needs no C compiler. The only other dependencies are for the [graphics card](graphics.md), and it needs Go 1.25.

```go
wasm, err := compiler.Compile(source)
program, err := host.Load(ctx, wasm, host.Options{Funcs: map[string]any{ // runs the top-level code, too
	"tell":  func(line string) { fmt.Println(line) },                    // summon ritual tell(line: words)
	"fetch": func(ctx context.Context, url string) (string, error) { … }, // summon distant ritual fetch(…) falters words
}})
defer program.Close()

result, err := program.Call(ctx, "fib", 20) // 6765.0
```

- **Values:** numbers are `float64`, words and glyphs `string`, arrays `[]any` and archetypes `map[string]any`. Parameters of your
  functions, and arguments, can also have more precise types: `int`, `[]string`, or a struct for an archetype. `host.Convert`
  does the same for a result.
- **Matrices:** a `float[]` or `half[]` is a `[]float32`, an `int[]` an `[]int32`, a `byte[]` a `[]byte`, a `tiny[]` an `[]int8`, and a matrix a `*host.Grid` or, if you ask for it, `[][]float32`. A `float3` is a `[]float32` or `[3]float32`, and a `float4x4` a `*host.Grid`.
  `host.Options.Cores` lets several cores work on big multiplications; each needs memory of its own.
- **Errors:** a doom is a `*host.Error`, a falter a `*host.Falter` with its `Reason`. When your function returns an error, a
  summoned ritual falters if it is declared to falter with `words`; otherwise the call fails with that error.
- **Waiting:** `Call` returns when the ritual is done. Several goroutines may call at once; while one ritual waits, others run.
  Functions for `distant` rituals run in a goroutine of their own.
- **Killing:** when the context of a call ends, a ritual that waits is stopped and runs what it has buried. One that is stuck in a
  calculation is killed, which is like a doom: no cleanup, but the program can still be used. (Not if it was made by `ritual build`
  for browsers: then the whole program is lost.) `host.Options.MaxMemory` limits the memory.
- Values that go to Go may be nested 10,000 deep, and no larger than the memory of the program. Beyond that the call fails.
- A function that is called by the program and calls back into it must pass on the context that it got.
- A program of several files is compiled with `compiler.CompileFile(path)`.
- `from "./page.js"` means nothing here; functions are found by name, and `Load` reports those that are missing.
