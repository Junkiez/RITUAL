# Native programs

```
ritual build tale.rit -o tale.exe   # on Windows
ritual build tale.rit -o tale       # on Linux and macOS
```

This makes a small program for the processor itself, which needs neither a browser nor `ritual`. The [released](https://github.com/Junkiez/RITUAL/releases/latest)
`ritual` does that alone: nothing else has to be installed. `-native` instead of `-o` names the program after the file.

The compiler makes wasm as always. [LLVM](https://llvm.org), which is inside of `ritual`, turns that into machine code, and its linker into a program.
It is for the system and the kind of processor on which `ritual` runs: to get a program for Linux, build it on Linux. There, programs need glibc.
On Linux and macOS, `ritual` unpacks the part with LLVM into your cache folder the first time.

Five seconds of `examples/liquid` with 6,000 drops, on one core:

| | Seconds |
| --- | --- |
| Native | 1.7 |
| Node | 2.5 |
| `ritual run` | 4.5 |

- All three give the same digits. The exceptions are `**` and functions such as `Math.sin`, whose last digit depends on the C library.
- `-cpu x86-64-v3` is for processors with AVX2, and no others can run the result. Without it, any since about 2009 can.
- The whole language works, and memory is freed while a program waits, as elsewhere.
- Large matrices are multiplied by all cores; `tale -cores 1` takes one.
- `behold` opens no window. `tale -picture out.png` keeps the last picture that a program shows.
- `-gpu auto` or `-gpu on` when building lets a program use the graphics card, as described under [Graphics card](graphics.md). It needs the same library when it
  runs: beside the program, in the PATH or in `WGPU_NATIVE_PATH`. Without it, `auto` uses the processor and `on` is an error.
- Rituals that a program summons can be written in C, see below. Only that takes a C compiler, `clang` or `gcc`.
- A program that summons `read`, `write`, `erase` or `list` is told its folder when it starts: `tale -files folder`, and `-readonly` if you like. As
  described in [Files and services](realm.md), it cannot leave that folder. Pictures work as well, except that JPEGs in CMYK are refused, and that the colors of other JPEGs may be a
  little different from those of `ritual run`.
- A program that looks outside of its memory is stopped, as with wasm.

## Summoning C

```
summon ritual blend(a: float[], by: number): words;
tell(blend([1, 2], 0.5));
```

`ritual build tale.rit -native -header tale.h` writes what such rituals have to look like in C. The same is there as `ritual.h` for the files given with
`-with`, which can be repeated:

```c
#include "ritual.h"
#include <stdio.h>

const char *summoned_blend(ritual_float_list a, double by) { // the program sees what this changes in a list
  for (uint32_t i = 0; i < a.count; i++) a.data[i] *= by;
  char *out = ritual_room(40); // freed after the call
  snprintf(out, 40, "%u numbers", a.count);
  return out;
}
```

```
ritual build tale.rit -native -with blend.c
```

Call `ritual_falter("why")` in a ritual that `falters words`. A `distant` ritual is called the same way, and its result arrives at the
next turn of the program.
C cannot have types with `?`, tomes, archetypes that contain themselves, or falters other than `words`. A missing ritual is an error when building, which
shows what to write.

## Building ritual with LLVM

A plain `go build` makes a `ritual` without LLVM: it is small and builds in seconds, but only makes wasm. This makes the whole one, of 40 to 80 MB:

```
go run ./native/build
```

It takes LLVM 22 with `lld`, both as static libraries, and a C and C++ compiler. Programs that this `ritual` makes need none of it.

The usual packages lack some of the static libraries, or have another version. So this downloads the source of LLVM (167 MB) and builds what is needed, which takes
CMake, Ninja, Python and up to an hour:

```
bash .github/llvm.sh ~/llvm22
export LLVM_CONFIG=~/llvm22/bin/llvm-config
```

On Windows, do all of this in the UCRT64 shell of [MSYS2](https://www.msys2.org), after
`pacman -S mingw-w64-ucrt-x86_64-{gcc,cmake,ninja,python}`, and write the second line as `export LLVM_CONFIG=$(cygpath -m ~/llvm22/bin/llvm-config)`. Go has to be in the
`PATH` there, for which `MSYS2_PATH_TYPE=inherit` is one way.

`go run ./native/build test ./native` compares every instruction, values of all kinds, thousands of damaged texts, files and some big programs
with `ritual run`. Anything else after `build` goes to `go` in the same way.
