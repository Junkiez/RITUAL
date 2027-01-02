// Package kit has what a native program is linked from, apart from the program itself: the
// runtime, which is compiled already, and what every program of the system starts with.
// native/build makes it, and with the tag "lld" it is inside of ritual.
package kit

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Uses says which parts of the runtime a program needs.
type Uses struct{ Files, Pictures, Cores, Card bool }

// All returns every combination.
func All() (out []Uses) {
	for i := range 16 {
		out = append(out, Uses{i&1 != 0, i&2 != 0, i&4 != 0, i&8 != 0})
	}
	return out
}

type part struct {
	name string
	used bool
}

func (u Uses) parts() []part {
	return []part{{"files", u.Files}, {"pictures", u.Pictures}, {"cores", u.Cores}, {"card", u.Card}}
}

// Flags tells a C compiler about it.
func (u Uses) Flags() (out []string) {
	for _, p := range u.parts() {
		value := "=0"
		if p.used {
			value = "=1"
		}
		out = append(out, "-DUSES_"+strings.ToUpper(p.name)+value)
	}
	return out
}

const runtimeName = "runtime"

// Name is the file for this combination.
func (u Uses) Name() string {
	name := runtimeName
	for _, p := range u.parts() {
		if p.used {
			name += "-" + p.name
		}
	}
	return name + ".o"
}

// Args is the file with the arguments for the linker, in JSON. An argument "$objects" stands
// for the program and its runtime; "$dir" and "$out", also as a part of one, for where the
// kit is, and for the program to write.
const Args = "args.json"

// Unpack writes what a program needs into a folder, and returns the linker's arguments.
func Unpack(packed []byte, uses Uses, dir, out string, objects ...string) ([]string, error) {
	z, err := zip.NewReader(bytes.NewReader(packed), int64(len(packed)))
	if err != nil {
		return nil, err
	}
	var args []string
	for _, f := range z.File {
		if strings.HasPrefix(f.Name, runtimeName) && f.Name != uses.Name() {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(r)
		if err == nil && f.Name == Args {
			err = json.Unmarshal(b, &args)
		} else if err == nil {
			err = os.WriteFile(filepath.Join(dir, f.Name), b, 0o644)
		}
		if err := errors.Join(err, r.Close()); err != nil {
			return nil, err
		}
	}
	objects = append(objects, filepath.Join(dir, uses.Name()))
	var given []string
	for _, a := range args {
		if a == "$objects" {
			given = append(given, objects...)
		} else {
			given = append(given, strings.NewReplacer("$dir", dir, "$out", out).Replace(a))
		}
	}
	return given, nil
}
