//go:build lld

#include <cstdlib>
#include <cstring>
#include <string>
#include <string_view>

#include "lld/Common/Driver.h"
#include "llvm/Support/raw_ostream.h"

// Each system only needs its own linker.
#if defined(_WIN32)
LLD_HAS_DRIVER(mingw)
#define DRIVER {lld::MinGW, &lld::mingw::link}
#elif defined(__APPLE__)
LLD_HAS_DRIVER(macho)
#define DRIVER {lld::Darwin, &lld::macho::link}
#else
LLD_HAS_DRIVER(elf)
#define DRIVER {lld::Gnu, &lld::elf::link}
#endif

extern "C" int ritual_link(int count, char **args, char **said) {
  std::string text;
  llvm::raw_string_ostream out(text);
  const lld::DriverDef drivers[] = {DRIVER};
  lld::Result r = lld::lldMain(llvm::ArrayRef<const char *>(args, count), out, out, drivers);
  out.flush();
  *said = strdup(text.c_str());
  return r.retCode;
}

// LLVM and its linker prepare the processors of the whole world, which makes them several
// times as large. Here these are empty for all but this one, so that the real ones, and all
// that is behind them, are left out.
#define EMPTY_(T, what) extern "C" void LLVMInitialize##T##what(void) {}
#define EMPTY(T, what) EMPTY_(T, what)
#if defined(__x86_64__)
#define X86 RitualIsHere
#elif defined(__aarch64__)
#define AArch64 RitualIsHere
#endif

#define LLVM_TARGET(T) EMPTY(T, TargetInfo) EMPTY(T, Target) EMPTY(T, TargetMC)
#include "llvm/Config/Targets.def"
#define LLVM_ASM_PRINTER(T) EMPTY(T, AsmPrinter)
#include "llvm/Config/AsmPrinters.def"
#define LLVM_ASM_PARSER(T) EMPTY(T, AsmParser)
#include "llvm/Config/AsmParsers.def"
#define LLVM_DISASSEMBLER(T) EMPTY(T, Disassembler)
#include "llvm/Config/Disassemblers.def"

// Nor does anything here run programs of LLVM itself.
extern "C" void LLVMLinkInInterpreter(void) {}
extern "C" void LLVMLinkInMCJIT(void) {}

#ifdef _WIN32
// The linker can merge manifests, which takes a library for XML. Programs here have none.
extern "C" {
static void never(void) { abort(); }
#define NEVER(name) void (*__imp_##name)(void) = never;
NEVER(xmlAddChild) NEVER(xmlCopyNamespace) NEVER(xmlDocDumpFormatMemoryEnc) NEVER(xmlDocGetRootElement) NEVER(xmlDocSetRootElement)
NEVER(xmlFree) NEVER(xmlFreeDoc) NEVER(xmlFreeNode) NEVER(xmlFreeNs) NEVER(xmlNewDoc) NEVER(xmlNewNs) NEVER(xmlNewProp)
NEVER(xmlReadMemory) NEVER(xmlSetGenericErrorFunc) NEVER(xmlStrdup) NEVER(xmlUnlinkNode)
}

// The linker in MSYS2 is made for LLVM as a DLL, and expects the address of this one.
namespace llvm { std::string demangle(std::string_view name); }
#ifdef _LIBCPP_VERSION
#define DEMANGLE "_ZN4llvm8demangleENSt3__117basic_string_viewIcNS0_11char_traitsIcEEEE"
#else
#define DEMANGLE "_ZN4llvm8demangleB5cxx11ESt17basic_string_viewIcSt11char_traitsIcEE"
#endif
extern std::string (*const demangle_in_dll)(std::string_view) __asm__("__imp_" DEMANGLE);
std::string (*const demangle_in_dll)(std::string_view) = llvm::demangle;
#endif
