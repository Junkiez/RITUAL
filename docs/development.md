# Development

You need [Go](https://go.dev/dl/) 1.25; an older one since 1.21 downloads that by itself. The tests also need [Node.js](https://nodejs.org) 24, to
execute what the compiler makes.

```
go build                              # makes the program "ritual"
go run . run examples/gpt/learn.rit   # the same without keeping it
go test ./...                         # takes a few minutes
go test ./compiler -run TestFlows     # a part of them
```

On Linux and macOS, set `CGO_ENABLED=0` for all of these. This `ritual` only makes wasm; for native programs as well, see
[Building ritual with LLVM](native.md#building-ritual-with-llvm).

There are two compilers, and the tests check that they make the same bytes and give the same messages. So a change of the language
goes into `compiler/` and into `self/`. Native programs have tests of their own, see [Native programs](native.md).

For the small test page in `web/`, open http://localhost:8080 after:

```
go run . build examples/demo.rit -o web/app.wasm
go run . serve
```

A page has to be served over HTTP: browsers block `fetch` and modules on `file://`.

## Playground

A page where you write Ritual and run it. The compiler in it is a Ritual program itself (`self/compiler.rit`), so there is no server behind
it: these files work on any web server, GitHub Pages included.

```
go run ./playground/build
go run . serve playground
```

"Compile the compiler" lets it compile its own source, which gives the same bytes as the file that is running.

A program may have several files: "+" adds one, which others summon from as in `summon { phaseOn } from "./phases.rit";`. The page offers the
programs no functions from JavaScript and does not use the graphics card. Several cores work if the server isolates the page, as
`ritual serve` does.

"Export" saves the program: `.wasm` is only the binary, and `.zip` has the same three files that `ritual build` writes, with the JavaScript
module and its typings. Functions from JavaScript and the graphics card work there. If the program summons from your own `.js` files, put
them next to it.

## MNIST

[examples/mnist](../examples/mnist) has a page where you draw a digit and a small network reads it. Its weights are in the repository:

```
go run . build examples/mnist/draw.rit
go run . serve examples/mnist
```

To train or test it, put these four files into `examples/mnist/data` first (11 MB):
[train images](https://ossci-datasets.s3.amazonaws.com/mnist/train-images-idx3-ubyte.gz),
[train labels](https://ossci-datasets.s3.amazonaws.com/mnist/train-labels-idx1-ubyte.gz),
[test images](https://ossci-datasets.s3.amazonaws.com/mnist/t10k-images-idx3-ubyte.gz),
[test labels](https://ossci-datasets.s3.amazonaws.com/mnist/t10k-labels-idx1-ubyte.gz).

## Layout

| Path | Contents |
| --- | --- |
| `compiler/lexer.go`, `parser.go`, `ast.go` | source text to syntax tree |
| `compiler/checker.go` | names and types |
| `compiler/study.go`, `builtins.go` | going on after a mistake, and what an editor wants to know |
| `lsp/` | the language server, `ritual lsp` |
| `compiler/signals.go` | what curses depend on, and when they are checked |
| `compiler/charms.go` | enchantments and wards on archetypes |
| `compiler/effects.go` | `falter`, `salvage`, `bury`, `coven`, `clash` and the ready-made enchantments |
| `compiler/waiting.go` | how rituals that wait are compiled, and cleanup |
| `compiler/grids.go`, `kernels.go`, `tensors.go` | vectors and matrices: their types and operators, and the functions behind them |
| `compiler/lanes.go`, `lanes_gradients.go` | small vectors such as `float3`, and gradients through them |
| `compiler/whole.go` | calculating with 32 bits: which numbers are ints or floats |
| `compiler/counters.go` | loops that only count: their index is an integer too, so `list[i]` is quick |
| `compiler/gpu.go` | which chants with `@gpu` can run on the graphics card |
| `compiler/shaders.go` | writes their shaders |
| `compiler/backward.go`, `wayback.go` | gradients through them: the shader for the way back, and the program's part |
| `compiler/redo.go`, `owed.go` | doing a chant again that the program did not wait for, and waiting for totals as late as possible |
| `compiler/shapes.go` | shapes and text in order in chants with `@gpu` |
| `compiler/floats.go` | `Math.sin`, `Math.exp` and others with 32 bits |
| `compiler/cards.go` | when a program needs lists back from the graphics card |
| `compiler/flows.go` | `range`, `map`, `filter`, `reduce` and their functions |
| `realm/artifacts.go`, `host/artifact.go` | files in messages and forms |
| `compiler/pipes.go` | pipelines |
| `compiler/anytype.go`, `ready.rit` | rituals for any type, and the ready-made ones |
| `compiler/expand.go` | `transmute`, `condense` and other functions that stand for a piece of code |
| `compiler/tomes.go` | tomes and `sort` |
| `compiler/spirits.go` | spirits, `void`, and what is known after a check |
| `self/` | the whole compiler once more, written in Ritual; tests check that it makes the same files and gives the same messages as the one in Go |
| `examples/grimoire` | a SQL database |
| `examples/hearthwood` | a game |
| `playground/` | a page that runs that compiler in the browser |
| `compiler/sigils.go` | operators for archetypes |
| `compiler/files.go` | programs of several files |
| `compiler/gradients.go` | gradients, `descend` and `adam` |
| `compiler/safetensors.js`, `host/safetensors.go` | safetensors, once for JavaScript and once for Go |
| `compiler/regions.go` | how loops free memory |
| `compiler/codegen.go`, `runtime.go`, `wasm.go` | code generation, built-in helper functions, binary encoder |
| `compiler/jsmodule.go`, `loader.js` | generated JS module and typings; conversion of strings, arrays and archetypes; freeing memory |
| `compiler/formats.js`, `host/toml.go`, `host/csv.go` | TOML and CSV, once for JavaScript and once for Go; tests check that both agree |
| `native/` | native programs: `translate.go` turns wasm into LLVM's language, `tables.go` describes its types, and `runtime/` is what such a program gets from outside, in C |
| `native/build`, `native/kit`, `native/lld` | makes a `ritual` with all that inside: the runtime, already compiled, with what the system needs to start a program, and the linker |
| `native/helper`, `native/packed.go` | the part with LLVM as a program of its own, which is packed into `ritual` on Linux and macOS |
| `host/` | runs programs inside Go: values, waiting and freeing memory, like `loader.js` |
| `host/cores.go` | big multiplications on several cores |
| `host/chants.go` | chants with `@gpu`: what the graphics card needs, and when it is faster |
| `host/pictures.go` | what a program beholds |
| `host/sent.go`, `gpu/sent.go` | chants that the program does not wait for |
| `host/olds.go` | lists as they were before a chant, for gradients |
| `host/cards.go` | the lists that are on the graphics card, and getting them back |
| `gpu/`, `gpu/shader` | the graphics card for Go, and the shaders for both |
| `compiler/webgpu.js` | the graphics card for JavaScript |
| `realm/`, `examples/realm` | isolated services: virtual files and network, limits; an example |
| `web/index.html`, `web/page.js` | test page, and the functions it provides to the demo |
| `editors/zed`, `editors/tree-sitter-ritual` | Zed extension and its grammar; `extension.rit` starts the language server, and `setup/component.go` wraps it for Zed |
| `editors/intellij` | plugin for JetBrains editors; `Colors.java` does the same as `playground/colors.js` |

## Releases

GitHub runs `.github/workflows/release.yml` on every push to `main`. Each system builds its own `ritual`, tests the native programs that it makes, and another computer tries it
without any other tools. If all that works, a new release `v0.1.N` comes out, where N counts the runs. LLVM for Linux and macOS is built once and kept in
GitHub's cache; after a week without a run, or a change of `.github/llvm.sh`, it takes up to an hour longer.

For other branches and pull requests, only `test.yml` runs. To try all the rest for a branch without publishing, start "release" by hand under Actions.
