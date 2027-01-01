# Native programs

`ritual build tale.rit -native` makes `tale.exe`, or `tale` on Linux and macOS: a small program for the processor itself, which needs neither a browser nor
`ritual`. The compiler makes wasm as always, and [LLVM](https://llvm.org) turns that into machine code. This is an experiment, so `ritual` only has it if you
build it with LLVM 22 and a C compiler. On Windows, with [MSYS2](https://www.msys2.org) and its packages `mingw-w64-ucrt-x86_64-gcc` and
`mingw-w64-ucrt-x86_64-llvm`:

```powershell
$env:PATH = "C:\msys64\ucrt64\bin;$env:PATH"   # also for starting ritual-native
$env:CGO_LDFLAGS = "-lLLVM-22"
go build -tags "llvm22,byollvm" -o ritual-native.exe .
.\ritual-native build examples/liquid/measure.rit -native
.\examples\liquid\measure
```

On Linux and macOS, `go build -tags llvm22` finds LLVM where the usual packages put it. That has not been tried yet.

Five seconds of `examples/liquid` with 6,000 drops, on one core:

| | Seconds |
| --- | --- |
| Native | 1.7 |
| Node | 2.5 |
| `ritual run` | 4.5 |

- All three give the same digits. The exceptions are functions such as `Math.sin`, whose last digit depends on the C library.
- `-cpu x86-64-v3` is for processors with AVX2, and no others can run the result. Without it, any since about 2009 can.
- The whole language works, and memory is freed while a program waits, as elsewhere.
- Large matrices are multiplied by all cores; `tale -cores 1` takes one.
- `behold` opens no window. `tale -picture out.png` keeps the last picture that a program shows.
- `-gpu auto` or `-gpu on` when building lets a program use the graphics card, as described under [Graphics card](graphics.md). It needs the same library when it
  runs: beside the program, in the PATH or in `WGPU_NATIVE_PATH`. Without it, `auto` uses the processor and `on` is an error.
- Rituals that a program summons can be written in C, see below.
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

`go test -tags "llvm22,byollvm" ./native` compares every instruction, values of all kinds, thousands of damaged texts, files and some big programs
with `ritual run`.
