//go:build llvm22

package native

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

//go:embed runtime
var runtimeC embed.FS

// compile makes the program with a C compiler, which compiles the runtime together with the
// rituals that the program summons from C. It also links.
func compile(dir, out string, files []string, made *objects, opts Options) error {
	cc, err := findC()
	if err != nil {
		return err
	}
	if err := os.CopyFS(dir, runtimeC); err != nil {
		return err
	}
	c, code := filepath.Join(dir, "runtime", "program.c"), "#include \"runtime.c\"\n"
	if len(opts.With) > 0 {
		code += "#include \"ritual.h\"\n" + made.inC
	}
	if err := errors.Join(os.WriteFile(c, []byte(code), 0o644), os.WriteFile(filepath.Join(dir, "runtime", "ritual.h"), []byte(made.header), 0o644)); err != nil {
		return err
	}
	args := append([]string{"-O2", "-s", "-I", filepath.Dir(c), "-o", out, c}, files...)
	args = append(append(append(args, made.uses.Flags()...), opts.With...), "-lm")
	if runtime.GOOS == "windows" {
		args = append(args, "-static", "-Wl,--stack,67108864")
	} else {
		args = append(args, "-pthread", "-ldl")
	}
	if said, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w\n%s", cc, err, said)
	}
	return nil
}

// findC returns a C compiler, which also knows how to link here.
func findC() (string, error) {
	for _, cc := range []string{os.Getenv("CC"), "clang", "gcc", "cc"} {
		if cc == "" {
			continue
		}
		if path, err := exec.LookPath(cc); err == nil {
			return path, nil
		}
	}
	return "", errors.New("this needs a C compiler: clang or gcc, or set CC")
}
