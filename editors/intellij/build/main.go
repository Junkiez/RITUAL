// Command build makes the plugin for IntelliJ, editors/intellij/ritual.zip. It needs no
// Gradle: an installed JetBrains editor has both a Java compiler and the libraries.
// Run it from the project root:
//
//	go run ./editors/intellij/build [-ide folder]
package main

import (
	"archive/zip"
	"bytes"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const home = "editors/intellij"

func main() {
	log.SetFlags(0)
	ide := flag.String("ide", "", "folder of IntelliJ IDEA or another JetBrains editor, 2026.1 or newer")
	flag.Parse()
	if _, err := os.Stat(home); err != nil {
		log.Fatalf("run this from the project root: %v", err)
	}
	if *ide == "" {
		if *ide = find(); *ide == "" {
			log.Fatal("no JetBrains editor found; say where one is: -ide <folder>")
		}
	}
	javac, lib := tools(*ide)
	if javac == "" {
		log.Fatalf("%s has no Java compiler", *ide)
	}

	classes, err := os.MkdirTemp("", "ritual-intellij-")
	check(err)
	err = compile(javac, lib, classes)
	if err == nil {
		err = pack(classes)
	}
	os.RemoveAll(classes)
	check(err)
	fmt.Printf("%s/ritual.zip is ready, compiled with %s\n", home, *ide)
}

// find returns an installed editor, IntelliJ IDEA if possible.
func find() string {
	var places []string
	user, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		for _, dir := range []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs"), filepath.Join(os.Getenv("ProgramFiles"), "JetBrains")} {
			places = append(places, filepath.Join(dir, "IntelliJ*"), filepath.Join(dir, "*"))
		}
	case "darwin":
		for _, dir := range []string{"/Applications", filepath.Join(user, "Applications")} {
			places = append(places, filepath.Join(dir, "IntelliJ*.app"), filepath.Join(dir, "*.app"))
		}
	default:
		for _, dir := range []string{filepath.Join(user, ".local/share/JetBrains/Toolbox/apps"), "/opt", "/snap"} {
			places = append(places, filepath.Join(dir, "*[iI]dea*"), filepath.Join(dir, "*"))
		}
	}
	for _, pattern := range places {
		found, _ := filepath.Glob(pattern)
		for _, dir := range found {
			if javac, _ := tools(dir); javac != "" {
				return dir
			}
		}
	}
	return ""
}

// tools returns the Java compiler of an editor, or "", and the folder of its libraries.
func tools(ide string) (javac, lib string) {
	name := "javac"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	for _, dir := range []string{"jbr", "Contents/jbr/Contents/Home"} {
		path := filepath.Join(ide, dir, "bin", name)
		root := ide
		if dir != "jbr" {
			root = filepath.Join(ide, "Contents")
		}
		lib = filepath.Join(root, "lib")
		if _, err := os.Stat(filepath.Join(lib, "app.jar")); err == nil {
			if _, err := os.Stat(path); err == nil {
				return path, lib
			}
		}
	}
	return "", ""
}

func compile(javac, lib, out string) error {
	args := []string{"--release", "21", "-encoding", "UTF-8", "-proc:none", "-nowarn", "-d", out, "-cp",
		filepath.Join(lib, "*") + string(filepath.ListSeparator) + filepath.Join(lib, "modules", "*")}
	err := filepath.WalkDir(home+"/src", func(path string, d fs.DirEntry, err error) error {
		if strings.HasSuffix(path, ".java") {
			args = append(args, path)
		}
		return err
	})
	if err != nil {
		return err
	}
	cmd := exec.Command(javac, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

// pack puts the classes and resources into ritual/lib/ritual.jar in the zip.
func pack(classes string) error {
	var jar, all bytes.Buffer
	w := zip.NewWriter(&jar)
	for _, dir := range []string{classes, home + "/resources"} {
		if err := w.AddFS(os.DirFS(dir)); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil {
		return err
	}
	z := zip.NewWriter(&all)
	f, err := z.Create("ritual/lib/ritual.jar")
	if err != nil {
		return err
	}
	if _, err := f.Write(jar.Bytes()); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return os.WriteFile(home+"/ritual.zip", all.Bytes(), 0o644)
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
