#!/usr/bin/env bash
# Builds what ritual needs of LLVM, for this computer's processor only: bash .github/llvm.sh <folder>
# The packages of Ubuntu and Homebrew do not have all of it as static libraries.
set -euo pipefail

version=22.1.3
sum=2488c33a959eafba1c44f253e5bbe7ac958eb53fa626298a3a5f4b87373767cd
to=$1
work=$(mktemp -d)
cd "$work"

curl -fsSL --retry 3 -o llvm.tar.xz "https://github.com/llvm/llvm-project/releases/download/llvmorg-$version/llvm-project-$version.src.tar.xz"
if command -v sha256sum > /dev/null; then
  echo "$sum  llvm.tar.xz" | sha256sum -c
else
  echo "$sum  llvm.tar.xz" | shasum -a 256 -c
fi
src=llvm-project-$version.src
tar -xJf llvm.tar.xz "$src/llvm" "$src/lld" "$src/cmake" "$src/third-party" "$src/libunwind/include"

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
cp build/bin/llvm-config "$to/bin/"
"$to/bin/llvm-config" --version
