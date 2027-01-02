#!/usr/bin/env bash
# Builds what ritual needs of LLVM, for this computer's processor only: bash .github/llvm.sh <folder>
# The packages of Ubuntu and Homebrew do not have all of it as static libraries, and MSYS2 only
# has the newest LLVM. On Windows, run this in a shell of MSYS2.
set -euo pipefail

version=22.1.3
sum=2488c33a959eafba1c44f253e5bbe7ac958eb53fa626298a3a5f4b87373767cd
mkdir -p "$1"
to=$(cd "$1" && pwd)
exe=
if command -v cygpath > /dev/null; then # CMake wants the paths of Windows
  to=$(cygpath -m "$to")
  exe=.exe
fi
work=$(mktemp -d)
cd "$work"

curl -fsSL --retry 3 -o llvm.tar.xz "https://github.com/llvm/llvm-project/releases/download/llvmorg-$version/llvm-project-$version.src.tar.xz"
if [ "$(uname)" = Darwin ]; then # its sha256sum is another one
  echo "$sum  llvm.tar.xz" | shasum -a 256 -c
else
  echo "$sum  llvm.tar.xz" | sha256sum -c
fi
src=llvm-project-$version.src
# What is left out has symbolic links, which are a problem on Windows. LLVM wants the folders to be there.
tar -xJf llvm.tar.xz --exclude="$src/llvm/utils/mlgo-utils/*.py" --exclude="$src/llvm/test" --exclude="$src/lld/test" "$src/llvm" "$src/lld" "$src/cmake" "$src/third-party" "$src/libunwind/include"

cmake -S "$src/llvm" -B build -G Ninja \
  -DCMAKE_BUILD_TYPE=Release \
  -DCMAKE_INSTALL_PREFIX="$to" \
  -DLLVM_ENABLE_PROJECTS=lld \
  -DLLVM_TARGETS_TO_BUILD=Native \
  -DLLVM_BUILD_TOOLS=OFF -DLLD_BUILD_TOOLS=OFF \
  -DLLVM_INCLUDE_TESTS=OFF -DLLVM_INCLUDE_BENCHMARKS=OFF -DLLVM_INCLUDE_EXAMPLES=OFF -DLLVM_INCLUDE_DOCS=OFF \
  -DLLVM_ENABLE_ZLIB=OFF -DLLVM_ENABLE_ZSTD=OFF -DLLVM_ENABLE_LIBXML2=OFF -DLLVM_ENABLE_LIBEDIT=OFF \
  -DLLVM_ENABLE_FFI=OFF -DLLVM_ENABLE_Z3_SOLVER=OFF -DLLVM_ENABLE_BINDINGS=OFF
cmake --build build
cmake --build build --target llvm-config
cmake --install build
mkdir -p "$to/bin"
cp "build/bin/llvm-config$exe" "$to/bin/"
"$to/bin/llvm-config" --version
