# Editors

## Zed

The extension in `editors/zed` colors `.rit` files, underlines mistakes, says what a name means, goes to where it comes from, offers what could
be written, and has an outline.

1. Run `go run ./editors/zed/setup`. Zed only loads grammars from Git, so this puts a copy into a throwaway
   repository (`editors/.grammar-repo`) and writes `extension.toml`, which points at it. It also makes `extension.wasm`.
2. Run `go install .`, so that Zed finds `ritual` on the `PATH`. If the project folder has a `ritual` from `go build`, that one is used.
   Repeat this after changes to the compiler.
3. In Zed, run `zed: install dev extension` from the command palette and choose `editors/zed`. The first time, Zed
   downloads a C toolchain (wasi-sdk) to compile the grammar. In a folder that is new to it, Zed asks whether you trust it before it starts anything.

What Zed runs is written in Ritual as well: `editors/zed/extension.rit` says how to start [the language server](#other-editors). Zed only loads
WebAssembly components, so `editors/zed/setup/component.go` wraps the compiled program as one. That takes no other language or tool.

The extension also has two themes, **Ritual Night** (dark) and **Ritual Dawn** (light), in `editors/zed/themes/ritual.json`.
Pick one with `theme selector: toggle`. They work for every language, and color ritual's own words by meaning: `immortal`
is gold, `mortal` is ash, `ritual`, `archetype`, `glyph` and `runes` are blood red.

After changing `grammar.js`, run `npx tree-sitter-cli generate --abi 14` in its folder, repeat step 1 and rebuild the
extension in Zed. After changing `extension.rit`, do the same.

## IntelliJ

`editors/intellij` is a plugin for IntelliJ IDEA and the other JetBrains editors, 2026.1 or newer.

1. Run `go run ./editors/intellij/build`. That makes `editors/intellij/ritual.zip` with the Java compiler of an installed
   JetBrains editor, so it needs no Gradle and no JDK. If it finds none, say where one is: `-ide <folder>`.
2. In the editor, open Settings | Plugins, choose Install Plugin from Disk… behind the gear, and pick the zip.

- **Colors:** the same as in Zed, each to be changed in Settings | Editor | Color Scheme | Ritual. The themes **Ritual Night** and
  **Ritual Dawn** are there as well, for the whole window and all languages.
- **Running:** use the arrow next to the first line. It takes the `ritual` program from the project folder, where `go build` puts it, or
  from the `PATH`; the run configuration can name another one, and options such as `-cores 4`. The place in a mistake is a link.
- **Typing:** brackets and quotes close themselves, new lines are indented, and comments work with the usual keys.
- **While you type:** it underlines mistakes, says what a name means when you point at it, goes to where the name comes from (Ctrl+B),
  offers what could be written, and has an outline. That comes from the `ritual` program as well, so run `go build` first, and again
  after changes to the compiler. Only files of an open project get this.

## Other editors

`ritual lsp` is a language server: it talks to an editor over standard input and output in the
[Language Server Protocol](https://microsoft.github.io/language-server-protocol/). Any editor that can start such a server for `.rit` files
gets the same mistakes, explanations, definitions, offers and outline. For Neovim 0.11 or newer:

```lua
vim.filetype.add({ extension = { rit = "ritual" } })
vim.lsp.config("ritual", { cmd = { "ritual", "lsp" }, filetypes = { "ritual" }, root_markers = { ".git" } })
vim.lsp.enable("ritual")
```

It is the compiler itself, which goes on after a mistake instead of stopping. The extensions for Zed and
IntelliJ start it by themselves.
