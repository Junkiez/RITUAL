// Command setup prepares the Zed extension for local installation.
//
// Zed only loads grammars from a Git revision, so this copies the grammar into
// a throwaway repository, commits it there, and writes extension.toml, which is
// extension.base.toml with the path to that commit. It also compiles extension.rit, which starts the language
// server, to extension.wasm. Run it from the project root, again after every change to the grammar or extension.rit:
//
//	go run ./editors/zed/setup
package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"ritual/compiler"
)

const (
	grammar  = "editors/tree-sitter-ritual"
	repo     = "editors/.grammar-repo"
	base     = "editors/zed/extension.base.toml"
	manifest = "editors/zed/extension.toml"
	program  = "editors/zed/extension.rit"
	library  = "editors/zed/extension.wasm"
	section  = "[grammars.ritual]"
)

func main() {
	log.SetFlags(0)
	head, err := os.ReadFile(base)
	if err != nil {
		log.Fatalf("run this from the project root: %v", err)
	}
	check(os.MkdirAll(filepath.Join(repo, "src", "tree_sitter"), 0o755))
	headers, err := filepath.Glob(grammar + "/src/tree_sitter/*.h")
	check(err)
	for _, file := range append(headers, grammar+"/grammar.js", grammar+"/src/parser.c") {
		data, err := os.ReadFile(file)
		check(err)
		rel, err := filepath.Rel(grammar, file)
		check(err)
		check(os.WriteFile(filepath.Join(repo, rel), data, 0o644))
	}

	git("init", "--quiet")
	git("-c", "core.autocrlf=false", "add", "--all")
	if git("status", "--porcelain") != "" {
		git("-c", "user.name=ritual", "-c", "user.email=ritual@localhost", "-c", "commit.gpgsign=false",
			"commit", "--quiet", "--no-verify", "-m", "Grammar snapshot")
	}
	rev := git("rev-parse", "HEAD")

	dir, err := filepath.Abs(repo)
	check(err)
	url := "file:///" + strings.TrimPrefix(filepath.ToSlash(dir), "/")
	text := fmt.Sprintf("%s\n%s\nrepository = %q\nrev = %q\n", head, section, url, rev)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	check(os.WriteFile(manifest, []byte(text), 0o644))
	fmt.Printf("%s now uses grammar commit %s\n", manifest, rev)

	out, err := compiler.BuildFile(program, "")
	check(err)
	wasm, err := component(out.Wasm)
	check(err)
	check(os.WriteFile(library, wasm, 0o644))
	fmt.Printf("%s: %d bytes\n", library, len(wasm))
}

func git(args ...string) string {
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("git %s: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
