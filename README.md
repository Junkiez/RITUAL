<p align="center"><img src="playground/logo.png" width="220" alt="An eye with a text cursor as its pupil, between two thorny, dripping braces"></p>

<h1 align="center">Ritual</h1>

<p align="center">
  A small, statically typed language with words of its own, which compiles to WebAssembly.
</p>

<p align="center">
  <a href="https://ritual-heretic.vercel.app"><b>Playground</b></a> ·
  <a href="https://github.com/Junkiez/RITUAL/releases/latest"><b>Download</b></a> ·
  <a href="docs/language.md"><b>Language</b></a> ·
  <a href="#examples"><b>Examples</b></a>
</p>

<p align="center">
  <a href="https://github.com/Junkiez/RITUAL/actions/workflows/release.yml"><img src="https://github.com/Junkiez/RITUAL/actions/workflows/release.yml/badge.svg?branch=main" alt="Tests and release"></a>
  <a href="https://github.com/Junkiez/RITUAL/releases/latest"><img src="https://img.shields.io/github/v/release/Junkiez/RITUAL" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache%202.0-blue" alt="Apache License 2.0"></a>
</p>

```ts
archetype Candle { color: words, height }

ritual burn(c: Candle, hours): words falters words {
  ask (hours > c.height) falter `the ${c.color} candle went out`;
  c.height -= hours;
  give `the ${c.color} candle has ${c.height} left`;
}

immortal candle = evoke Candle { color: "red", height: 5 };
chant (immortal hours := [2, 2, 2]) {
  hours |> (h => burn(candle, h) salvage (why) { tell(why); banish; }) |> tell;
}
```

```
the red candle has 3 left
the red candle has 1 left
the red candle went out
```

If you know JavaScript, you can already read most of it: `ritual` is `function`, `immortal` is `const`, `mortal` is `let`, `ask` is `if`,
`chant` is every loop, `give` is `return`, and `tell` prints. [All the words](docs/language.md) fit into one table.

## What it can do

- **Runs in many places:** in browsers, in Node, on the command line, and inside Go programs. Or make a
  [program that needs nothing else](docs/native.md), such as `candle.exe`.
- **Errors you cannot forget:** a ritual says what it may `falter` with, and whoever calls it has to `salvage` that or pass it on.
- **Waiting without `async`:** a ritual that waits looks like any other. `coven` waits for several, `clash` for the quickest.
- **Reactive:** a `curse` strikes by itself as soon as its condition becomes true.
- **Vectors, matrices and gradients** are part of the language. The network of a small GPT is [one file of 74 lines](examples/gpt/gpt.rit).
- **The graphics card:** put `@gpu` in front of a loop. [Pictures, triangles and rays](docs/graphics.md) work like that, too.
- **JSON, TOML, CSV and safetensors** are read straight into your types, or refused with the reason.
- **Isolated services:** a [realm](docs/realm.md) runs small programs that only reach the files and servers you give them.
- **Written in itself:** there are two compilers, one in Go and one in [Ritual](self/), and they make the same bytes. The second one is what
  runs in the playground, without any server.

## Start

The quickest way is the [playground](https://ritual-heretic.vercel.app). On your own computer, take a program from the
[latest release](https://github.com/Junkiez/RITUAL/releases/latest):

| | Intel or AMD | ARM |
| --- | --- | --- |
| Windows | `ritual-windows-amd64.zip` | `ritual-windows-arm64.zip` |
| macOS | `ritual-macos-amd64.tar.gz` | `ritual-macos-arm64.tar.gz` (M1 and newer) |
| Linux, with glibc | `ritual-linux-amd64.tar.gz` | `ritual-linux-arm64.tar.gz` |

Unpack it and put `ritual` into a folder in your `PATH`. Apple has not signed it, so on macOS run `xattr -d com.apple.quarantine ritual` once.
Nothing else has to be installed.

Then save the candle above as `candle.rit`:

```
ritual run candle.rit                    # runs it right here
ritual build candle.rit -o candle.exe    # makes a program for your computer; on Linux and macOS: -o candle
ritual build candle.rit -o candle.wasm   # makes candle.wasm, and candle.js and candle.d.ts to use it from JavaScript
```

To build `ritual` yourself, get [Go](https://go.dev/dl/) 1.25 and a copy of this repository. There, `go build` makes one for wasm in seconds, and
[with LLVM](docs/native.md#building-ritual-with-llvm) it also makes programs.

There are extensions for [Zed and the JetBrains editors](docs/editors.md), and a language server for all others.

## Examples

Get a copy of this repository for these. The ones with a page open at http://localhost:8080.

| | | |
| --- | --- | --- |
| [gpt](examples/gpt) | a small language model that learns a tale in a few seconds | `ritual run examples/gpt/learn.rit` |
| [mnist](examples/mnist) | draw a digit, and a network reads it | `ritual build examples/mnist/draw.rit`<br>`ritual serve examples/mnist` |
| [liquid](examples/liquid) | thousands of drops in a glass box; drag to stir | `ritual build examples/liquid/liquid.rit`<br>`ritual serve examples/liquid` |
| [suspension](examples/suspension) | four materials that push each other around | `ritual build examples/suspension/suspension.rit`<br>`ritual serve examples/suspension` |
| [galaxy](examples/galaxy) | two galaxies meet on the graphics card | `ritual build examples/galaxy/galaxy.rit -gpu auto`<br>`ritual serve examples/galaxy` |
| [candles](examples/candles) | walk through a small world and light candles, with shadows from rays | `ritual build examples/candles/candles.rit -gpu auto`<br>`ritual serve examples/candles` |
| [hearthwood](examples/hearthwood) | a game: explore, craft, build, 28 quests; more than 12,000 lines | `ritual build examples/hearthwood/hearthwood.rit`<br>`ritual build examples/hearthwood/sounds.rit`<br>`ritual serve examples/hearthwood` |
| [grimoire](examples/grimoire) | a SQL database; nearly 12,000 lines | `ritual realm examples/grimoire/realm.json`<br>then open http://localhost:8095/grimoire/ |
| [realm](examples/realm) | isolated services that call each other | `ritual realm examples/realm/realm.json` |

## Documentation

| | |
| --- | --- |
| [Language](docs/language.md) | words, types, loops, errors, waiting, matrices, learning, files |
| [JavaScript](docs/javascript.md) | using a program from a page or Node, and the other way round |
| [Graphics card and pictures](docs/graphics.md) | `@gpu`, drawing, triangles, rays, mouse and keyboard |
| [Files and services](docs/realm.md) | what a program may see, and realms |
| [Go](docs/go.md) | running programs inside a Go program |
| [Native programs](docs/native.md) | programs for the processor itself, and rituals written in C |
| [Editors](docs/editors.md) | Zed, IntelliJ and others |
| [Development](docs/development.md) | building, testing, where things are in this repository, and releases |

## How finished is it?

It is young. Everything described here works and is tested on Windows and Linux, but the language may still change between releases.

- There are no methods, inheritance, closures or functions as values, and there is no package manager.
- The graphics card outside of browsers has only been tried on Windows.
- Native programs are new. Each `ritual` makes them only for the system on which it runs.

If something does not work, please [open an issue](https://github.com/Junkiez/RITUAL/issues) with the program and what you expected.
Changes are welcome, too: see [Development](docs/development.md).

## License

Copyright 2026 KAZE. Licensed under the [Apache License 2.0](LICENSE).
