#!/usr/bin/env bash
# Writes the licenses of everything that is inside of ritual: bash .github/licenses.sh > THIRD_PARTY_LICENSES.txt
set -euo pipefail

title() { printf '\n==== %s ====\n\n' "$1"; }

echo "ritual contains parts of these projects."
title Go
cat "$(go env GOROOT)/LICENSE"
go list -deps -tags llvm22,byollvm -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . ./native | sort -u |
  while read -r path version dir; do
    title "$path $version"
    dir=${dir//\\//}
    cat "$dir"/LICENSE*
    if [ -f "$dir/NOTICE" ]; then cat "$dir/NOTICE"; fi
  done
title "LLVM and lld"
echo "The license is that of tinygo.org/x/go-llvm above: Apache License 2.0 with LLVM Exceptions."

# What a C compiler adds to ritual, and to the programs that it makes.
if [ -n "${MSYSTEM:-}" ]; then
  for folder in "$MINGW_PREFIX"/share/licenses/{crt,headers,winpthreads,libwinpthread,gcc-libs,libc++,libunwind,compiler-rt,zlib,zstd}; do
    if [ -d "$folder" ]; then
      title "$(basename "$folder")"
      find "$folder" -type f -print0 | sort -z | xargs -0 cat
    fi
  done
elif [ "$(uname)" = Linux ]; then
  title "libgcc and libstdc++"
  cat /usr/share/doc/libgcc-s1/copyright
  title "the start files of glibc"
  cat /usr/share/doc/libc6-dev/copyright
fi
