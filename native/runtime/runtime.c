// What a native program gets from outside. host/ does the same for wasm, in Go.
//
// The memory of the program is a piece of 8 GB of addresses of which only the
// start is there. Addresses have 32 bits, and so have the offsets that are added to
// them, so that every access is inside the piece, and one beyond the end stops
// the program without a check.
//
// native/build compiles this once for each combination of what programs may need, which are
// the USES_ below. With rituals in C, native/compile.go does, together with those.

#ifndef USES_FILES
#error "say with -D what the program uses: USES_FILES, USES_PICTURES, USES_CORES and USES_CARD, each 0 or 1"
#endif

#define __USE_MINGW_ANSI_STDIO 1
#define _GNU_SOURCE
#include <errno.h>
#include <float.h>
#include <math.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include "types.h"

#ifdef _WIN32
#include <windows.h>
#include <shellapi.h>
#include <fcntl.h>
#include <io.h>
#else
#include <dirent.h>
#include <fcntl.h>
#include <signal.h>
#include <sys/mman.h>
#include <sys/stat.h>
#include <unistd.h>
#endif


#define PAGE 65536u
#define RESERVED ((8ull << 30) + PAGE)
#define MOST 65535u // pages, so that the size in bytes still fits into 32 bits

typedef uint32_t ptr; // an address in the memory of the program

// What the graphics card has may be newer than the memory; see chants.c. So before the runtime
// reads a value of a program, it asks for it.
#if USES_CARD
static void look_up(ptr v, uint32_t type);
static void fetch(uint32_t reads, uint32_t writes);
static void current(ptr list, int change);
static void catch_up(void);
static void after_call(void);
static void moved_on_card(ptr from, ptr to);
static int redoing;
#define LOOK_AT_LIST(list) current(list, 0)
#define LOOK_AND_CHANGE(type) fetch(card_kinds[type], card_kinds[type])
#else
#define look_up(v, type) ((void)0)
#define LOOK_AT_LIST(list) ((void)0)
#define LOOK_AND_CHANGE(type) ((void)0)
#define catch_up() ((void)0)
#define after_call() ((void)0)
#define moved_on_card(from, to) ((void)0)
#define redoing 0
#endif

// From the program.
extern const uint8_t ritual_data[];
extern const uint32_t ritual_data_size, ritual_first_pages;
extern const uint32_t ritual_main_waits;
extern ptr ritual_main(void);       // its frame, if it waits
extern void ritual_run(ptr frame);  // continues a ritual that waits
extern double ritual_deadline(double time); // gives the previous one
extern ptr ritual_alloc(uint32_t size);
extern void ritual_save(ptr *to); // the end of the heap, and the global variables with addresses
extern void ritual_restore(const ptr *from);

// For the program.
uint8_t *ritual_memory;
uint32_t ritual_pages;

static int terminal; // whether somebody is watching

static _Noreturn void end(const char *message) {
  fflush(stdout);
  fprintf(stderr, "%s\n", message);
  fflush(stderr);
  _exit(1);
}

static void *or_end(void *p) {
  if (p == NULL) end("RuntimeError: out of memory");
  return p;
}

// ---- Memory ----

// reserve takes addresses, without anything there; commit_at puts memory at some.
#ifdef _WIN32
static uint8_t *reserve(void) { return VirtualAlloc(NULL, RESERVED, MEM_RESERVE, PAGE_NOACCESS); }
static int commit_at(uint8_t *from, size_t size) { return size == 0 || VirtualAlloc(from, size, MEM_COMMIT, PAGE_READWRITE) != NULL; }
static void release_at(uint8_t *from, size_t size) { VirtualFree(from, size, MEM_DECOMMIT); }
#else
static uint8_t *reserve(void) {
  void *p = mmap(NULL, RESERVED, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
  return p == MAP_FAILED ? NULL : p;
}
static int commit_at(uint8_t *from, size_t size) { return size == 0 || mprotect(from, size, PROT_READ | PROT_WRITE) == 0; }
static void release_at(uint8_t *from, size_t size) {
  mmap(from, size, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE | MAP_FIXED, -1, 0);
}
#endif

// memory.grow: the old number of pages, or -1.
uint32_t ritual_grow(uint32_t more) {
  uint32_t before = ritual_pages;
  if (more > MOST - before || !commit_at(ritual_memory + (uint64_t)before * PAGE, (size_t)more * PAGE)) return UINT32_MAX;
  ritual_pages += more;
  return before;
}

// Instructions that wasm stops at, such as a division by zero.
_Noreturn void ritual_trap(void) { end("RuntimeError: unreachable, or a number that does not fit"); }

#ifdef _WIN32
static LONG WINAPI crashed(EXCEPTION_POINTERS *e) {
  switch (e->ExceptionRecord->ExceptionCode) {
  case EXCEPTION_ACCESS_VIOLATION:
    // A driver of a graphics card may have handlers of its own.
    if (USES_CARD && e->ExceptionRecord->ExceptionInformation[1] - (ULONG_PTR)ritual_memory >= RESERVED) break;
    end("RuntimeError: out of bounds memory access");
  case EXCEPTION_STACK_OVERFLOW:
    end("RuntimeError: stack overflow");
  }
  return EXCEPTION_CONTINUE_SEARCH;
}
#else
static void crashed(int signal, siginfo_t *info, void *context) {
  uint8_t *at = info->si_addr;
  if (at >= ritual_memory && at < ritual_memory + RESERVED) end("RuntimeError: out of bounds memory access");
  end("RuntimeError: stack overflow");
}
#endif

static void prepare(void) {
#ifdef _WIN32
  ULONG spare = 65536; // for the handler, when the stack is full
  SetThreadStackGuarantee(&spare);
  AddVectoredExceptionHandler(1, crashed);
  _setmode(_fileno(stdout), _O_BINARY);
  terminal = _isatty(_fileno(stdout));
  if (terminal) SetConsoleOutputCP(CP_UTF8);
#else
  static uint8_t spare[65536];
  stack_t stack = {.ss_sp = spare, .ss_size = sizeof spare};
  sigaltstack(&stack, NULL);
  struct sigaction act = {.sa_sigaction = crashed, .sa_flags = SA_SIGINFO | SA_ONSTACK};
  sigaction(SIGSEGV, &act, NULL);
  sigaction(SIGBUS, &act, NULL);
  terminal = isatty(1);
#endif
  ritual_memory = reserve();
  if (ritual_memory == NULL || ritual_grow(ritual_first_pages) == UINT32_MAX) end("RuntimeError: out of memory");
  memcpy(ritual_memory, ritual_data, ritual_data_size);
  setvbuf(stdout, NULL, _IOFBF, 1 << 16);
}

static void store32(ptr at, uint32_t v) { memcpy(ritual_memory + at, &v, 4); }

// ---- Words: a length, and then units of UTF-16 ----

static uint32_t load32(ptr at) {
  uint32_t v;
  memcpy(&v, ritual_memory + at, 4);
  return v;
}

static void print(FILE *to, ptr words) {
  uint32_t n = load32(words);
  const uint8_t *units = ritual_memory + words + 4;
  for (uint32_t i = 0; i < n; i++) {
    uint32_t c = units[2 * i] | units[2 * i + 1] << 8;
    if (c >= 0xd800 && c < 0xe000) { // half of a pair
      uint32_t low = i + 1 < n ? units[2 * i + 2] | units[2 * i + 3] << 8 : 0;
      if (c < 0xdc00 && low >= 0xdc00 && low < 0xe000) {
        c = 0x10000 + ((c - 0xd800) << 10) + (low - 0xdc00);
        i++;
      } else {
        c = 0xfffd;
      }
    }
    if (c < 0x80) {
      putc(c, to);
    } else if (c < 0x800) {
      putc(0xc0 | c >> 6, to);
      putc(0x80 | (c & 63), to);
    } else if (c < 0x10000) {
      putc(0xe0 | c >> 12, to);
      putc(0x80 | (c >> 6 & 63), to);
      putc(0x80 | (c & 63), to);
    } else {
      putc(0xf0 | c >> 18, to);
      putc(0x80 | (c >> 12 & 63), to);
      putc(0x80 | (c >> 6 & 63), to);
      putc(0x80 | (c & 63), to);
    }
  }
}

static ptr words(const char *ascii) {
  uint32_t n = strlen(ascii);
  ptr out = ritual_alloc(4 + 2 * n);
  memcpy(ritual_memory + out, &n, 4);
  for (uint32_t i = 0; i < n; i++) {
    ritual_memory[out + 4 + 2 * i] = ascii[i];
    ritual_memory[out + 5 + 2 * i] = 0;
  }
  return out;
}

void ritual_env_log(ptr message) {
  print(stdout, message);
  putc('\n', stdout);
  if (terminal) fflush(stdout);
}

static const double tens[] = {1, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11, 1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22};

// few_digits finds n and k with x = n / 10^k, for the least k, if n is below most. All of
// these are exact, and a division rounds like reading the digits would, so that the result
// is certain. It is far faster than trying with printf. For a large float it would be wrong:
// fewer digits than those before the point can be enough there.
static int few_digits(double x, double most, int as_float, double *n, int *k) {
  x = fabs(x);
  if (!(x >= 1e-6 && x < most)) return 0;
  for (*k = 0; *k < 22; ++*k) {
    *n = round(x * tens[*k]);
    if (*n >= most) return 0;
    double y = *n / tens[*k];
    if (y == x || (as_float && (float)y == (float)x)) return 1;
  }
  return 0;
}

// read_exact gives the double that is closest to a decimal number, like strtod should. The one
// of MinGW is sometimes wrong, and takes 9007199254740991.49999999999999999999999 for 2.

typedef struct { int count; uint32_t part[200]; } large; // the least part comes first

static void times(large *w, uint32_t by, uint32_t more) {
  uint64_t carry = more;
  for (int i = 0; i < w->count; i++) {
    carry += (uint64_t)w->part[i] * by;
    w->part[i] = carry;
    carry >>= 32;
  }
  if (carry) w->part[w->count++] = carry;
}

static void times_often(large *w, uint32_t by, int step, uint32_t by_step, int often) { // by_step is by to the power of step
  for (; often >= step; often -= step) times(w, by_step, 0);
  for (; often > 0; often--) times(w, by, 0);
}

// from_halfway compares n * 10^tens with what is halfway between x and the next double.
static int from_halfway(const large *n, int tens_, double x) {
  uint64_t bits;
  memcpy(&bits, &x, 8);
  int e = bits >> 52;
  uint64_t m = (bits & ((1ull << 52) - 1)) | (uint64_t)(e > 0) << 52;
  e = (e > 0 ? e : 1) - 1076;
  m = 2 * m + 1; // and now it is m * 2^e
  large a = *n, b = {2, {m, m >> 32}};
  if (b.part[1] == 0) b.count = 1;
  times_often(tens_ > 0 ? &a : &b, 10, 9, 1000000000, abs(tens_));
  times_often(e > 0 ? &b : &a, 2, 31, 1u << 31, abs(e));
  if (a.count != b.count) return a.count - b.count;
  for (int i = a.count - 1; i >= 0; i--)
    if (a.part[i] != b.part[i]) return a.part[i] < b.part[i] ? -1 : 1;
  return 0;
}

static double read_exact(const char *s) {
  const char *c = s + (*s == '-' || *s == '+'), *first = NULL;
  uint64_t n = 0, bits; // n has the first 19 digits
  int digits = 0, point = 0, tens_ = 0;
  for (; *c == '.' || (*c >= '0' && *c <= '9'); c++) {
    if (*c == '.') {
      point = 1;
      continue;
    }
    tens_ -= point;
    if (digits == 0 && *c == '0') continue;
    if (digits == 0) first = c;
    if (++digits <= 19) n = 10 * n + (*c - '0');
  }
  if (*c == 'e' || *c == 'E') {
    int minus = *++c == '-', e = 0;
    for (c += *c == '-' || *c == '+'; *c >= '0' && *c <= '9'; c++)
      if (e < 100000000) e = 10 * e + (*c - '0');
    tens_ += minus ? -e : e;
  }
  double sign = *s == '-' ? -1 : 1, x;
  if (digits == 0 || digits + tens_ < -330) return sign * 0.0;
  if (digits + tens_ > 310) return sign * INFINITY;

  // About right
  int p = tens_ + (digits > 19 ? digits - 19 : 0);
  long double y = n, ten = 10;
  for (int i = abs(p); i > 0; i >>= 1, ten *= ten)
    if (i & 1) y = p < 0 ? y / ten : y * ten;
  x = y;
#if LDBL_MANT_DIG == 64
  // This has 11 bits more than a double. If they are not close to halfway, x is right.
  memcpy(&bits, &y, 8);
  if (abs((int)(bits & 2047) - 1024) > 100 && y > 1e-300L && y < 1e300L) return sign * x;
#endif
  if (!isfinite(x)) x = DBL_MAX;

  // Exactly right. What is halfway between two doubles has at most 767 digits.
  large all = {0};
  int seen = 0, more = 0;
  for (c = first; *c == '.' || (*c >= '0' && *c <= '9'); c++) {
    if (*c == '.') continue;
    if (seen++ < 800) times(&all, 10, *c - '0');
    else more |= *c != '0';
  }
  if (seen > 800) tens_ += seen - 800;
  if (more) {
    times(&all, 10, 1);
    tens_--;
  }
  for (;;) {
    int way = from_halfway(&all, tens_, x);
    memcpy(&bits, &x, 8);
    if (way < 0 || (way == 0 && !(bits & 1))) break;
    bits++; // the next one, which may be Infinity
    memcpy(&x, &bits, 8);
    if (!isfinite(x)) return sign * x;
  }
  for (; x > 0; x = nextafter(x, 0)) {
    int way = from_halfway(&all, tens_, nextafter(x, 0));
    memcpy(&bits, &x, 8);
    if (way > 0 || (way == 0 && !(bits & 1))) break;
  }
  return sign * x;
}

// read_decimal is read_exact for a number that is right, and faster for short ones.
static double read_decimal(const char *s) {
  const char *c = s;
  uint64_t n = 0;
  int digits = 0, behind = 0, exponent = 0, minus = *c == '-';
  if (*c == '-' || *c == '+') c++;
  for (; (*c >= '0' && *c <= '9') || (*c == '.' && behind == 0 && digits < 99); c++) {
    if (*c == '.') {
      behind = 1;
      continue;
    }
    n = n * 10 + (*c - '0');
    if (n > 0 && ++digits > 15) return read_exact(s);
    if (behind) behind++;
  }
  if (behind) behind--;
  if (*c == 'e' || *c == 'E') {
    exponent = atoi(c + 1);
  } else if (*c) {
    return read_exact(s);
  }
  if (exponent > 99 || exponent < -99) return read_exact(s);
  exponent -= behind;
  if (exponent > 22 || exponent < -22) return read_exact(s);
  double x = exponent < 0 ? n / tens[-exponent] : n * tens[exponent]; // one exact number by another
  return minus ? -x : x;
}

// with_digits writes x like -1.2345e-07, with so many digits behind the point.
static void with_digits(char out[40], int digits, double x) {
#if defined(_WIN32) && defined(_UCRT)
  if (fabs(x) < DBL_MIN) { // the printf of MinGW is wrong about these on ARM, and that of Windows is right
    _snprintf(out, 40, "%.*e", digits, x);
    return;
  }
#endif
  snprintf(out, 40, "%.*e", digits, x);
}

// write_number puts a number into out like JavaScript: with the fewest digits that give
// the same number again.
static void write_number(char *out, double x) {
  if (isnan(x)) { strcpy(out, "NaN"); return; }
  if (isinf(x)) { strcpy(out, x > 0 ? "Infinity" : "-Infinity"); return; }
  if (x == 0) { strcpy(out, "0"); return; }
  if (fabs(x) < 1e15 && x == trunc(x)) { sprintf(out, "%.0f", x); return; }
  double short_n;
  int k;
  if (few_digits(x, 1e15, 0, &short_n, &k)) {
    if (x < 0) *out++ = '-';
    uint64_t n = short_n;
    char digit[24];
    int count = 0;
    for (; n > 0 || count <= k; n /= 10) digit[count++] = '0' + n % 10;
    while (count > 0) {
      if (count == k) *out++ = '.';
      *out++ = digit[--count];
    }
    *out = 0;
    return;
  }
  char e[40];
  // If 15 digits or fewer are enough, then 15 are, with zeros at the end. Very small numbers are not that exact.
  for (int digits = fabs(x) < 1e-300 ? 0 : 14; digits < 17; digits++) {
    with_digits(e, digits, x);
    if (read_exact(e) == x) break;
    // Below a power of two, numbers are closer together than above it. So there the next text
    // may be read as x, although the nearest one is not.
    if (digits == 15 && frexp(fabs(x), &k) == 0.5) {
      char *last = strchr(e, 'e') - 1;
      while (last > e && (*last == '9' || *last == '.')) {
        if (*last == '9') *last = '0';
        last--;
      }
      ++*last;
      if (read_exact(e) == x) break;
    }
  }
  // e is like -1.2345e-07
  const char *from = e;
  if (*from == '-') *out++ = *from++;
  char digit[20];
  int n = 0;
  for (; *from != 'e'; from++)
    if (*from != '.') digit[n++] = *from;
  int exponent = atoi(from + 1);
  while (n > 1 && digit[n - 1] == '0') n--;
  if (exponent >= 21 || exponent < -6) {
    *out++ = digit[0];
    if (n > 1) *out++ = '.';
    for (int i = 1; i < n; i++) *out++ = digit[i];
    sprintf(out, "e%+d", exponent);
    return;
  }
  if (exponent < 0) {
    *out++ = '0';
    *out++ = '.';
    for (int i = -1; i > exponent; i--) *out++ = '0';
  }
  for (int i = 0; i < n || i <= exponent; i++) {
    if (i == exponent + 1 && exponent >= 0) *out++ = '.';
    *out++ = i < n ? digit[i] : '0';
  }
  *out = 0;
}

ptr ritual_env_num_to_str(double x) {
  char out[64];
  write_number(out, x);
  return words(out);
}

// Halves of 16 bits, as a program makes them; see toHalf in host/grids.go.
static uint16_t to_half(float f) {
  uint32_t w, b;
  memcpy(&w, &f, 4);
  uint32_t bias = w << 1 & 0xff000000;
  if (bias < 0x71000000) bias = 0x71000000;
  bias = (bias >> 1) + 0x07800000;
  float base;
  memcpy(&base, &bias, 4);
  base += (fabsf(f) * 0x1p112f) * 0x1p-110f;
  memcpy(&b, &base, 4);
  uint32_t h = (b >> 13 & 0x7c00) + (b & 0xfff);
  if (f != f) h = 0x7e00;
  return (w >> 16 & 0x8000) | h;
}

static double from_half(uint16_t h) {
  uint32_t b = (uint32_t)(h & 0x7fff) << 13;
  float x;
  memcpy(&x, &b, 4);
  x *= 0x1p112f;
  memcpy(&b, &x, 4);
  if (x >= 65536 || x != x) b |= 0x7f800000;
  b |= (uint32_t)(h & 0x8000) << 16;
  memcpy(&x, &b, 4);
  return x;
}

// shortest leaves out the digits of a float or half that only come from rounding.
static double shortest(double x, int kind) {
  if (!isfinite(x) || x == 0 || (x == trunc(x) && (kind == T_HALF || fabs(x) < 1e6))) return x;
  double n;
  int k;
  if (kind == T_FLOAT && (float)x != x) return x; // a gradient may leave more digits in a field
  if (kind == T_FLOAT && fabs(x) < 8e6 && few_digits(x, 1e9, 1, &n, &k)) return copysign(n / tens[k], x);
  char e[40];
  for (int digits = kind == T_FLOAT && fabs(x) > 1e-37 ? 5 : 0; digits < 9; digits++) {
    // One more digit, to see whether x is halfway: then it goes away from zero, unlike in printf.
    with_digits(e, digits + 1, x);
    double from = read_exact(e) == x && strchr(e, 'e')[-1] == '5' ? nextafter(x, x > 0 ? INFINITY : -INFINITY) : x;
    with_digits(e, digits, from);
    double shown = read_exact(e);
    if (kind == T_FLOAT ? (float)shown == (float)x : from_half(to_half(shown)) == x) return shown;
  }
  return x;
}

ptr ritual_env_float_to_str(double x) {
  char out[64];
  write_number(out, shortest(x, T_FLOAT));
  return words(out);
}

ptr ritual_env_half_to_str(double x) {
  char out[64];
  write_number(out, shortest(x, T_HALF));
  return words(out);
}

static uint32_t unit(ptr words, uint32_t i) {
  const uint8_t *at = ritual_memory + words + 4 + 2 * (uint64_t)i;
  return at[0] | at[1] << 8;
}

static int is_space(uint32_t c) {
  return (c >= 9 && c <= 13) || c == ' ' || c == 0xa0 || c == 0x1680 || (c >= 0x2000 && c <= 0x200a) ||
         c == 0x2028 || c == 0x2029 || c == 0x202f || c == 0x205f || c == 0x3000 || c == 0xfeff;
}

// whole reads a number with 1, 3 or 4 bits for each digit, and rounds it to the nearest.
static double whole(const char *s, int bits) {
  uint64_t top = 0;
  int exponent = 0, rest = 0;
  for (; *s; s++) {
    int c = *s, digit = c >= '0' && c <= '9' ? c - '0' : (c | 32) >= 'a' && (c | 32) <= 'f' ? (c | 32) - 'a' + 10 : 99;
    if (digit >= 1 << bits) return NAN;
    for (int i = bits - 1; i >= 0; i--) {
      int bit = digit >> i & 1;
      if (top < 1ull << 62) {
        top = top << 1 | bit;
      } else {
        rest |= bit;
        if (exponent < 100000) exponent++;
      }
    }
  }
  return ldexp((double)(top | rest), exponent);
}

static int is_decimal(const char *s) {
  int digits = 0;
  if (*s == '+' || *s == '-') s++;
  for (; *s >= '0' && *s <= '9'; s++) digits++;
  if (*s == '.')
    for (s++; *s >= '0' && *s <= '9'; s++) digits++;
  if (digits == 0) return 0;
  if (*s == 'e' || *s == 'E') {
    s++;
    if (*s == '+' || *s == '-') s++;
    if (*s == 0) return 0;
    while (*s >= '0' && *s <= '9') s++;
  }
  return *s == 0;
}

// What Number(s) does in JavaScript.
static double number_of(const uint16_t *units, uint32_t to) {
  uint32_t from = 0;
  while (from < to && is_space(units[from])) from++;
  while (from < to && is_space(units[to - 1])) to--;
  if (from == to) return 0;
  char small[64], *s = to - from < sizeof small ? small : malloc((size_t)(to - from) + 1);
  if (s == NULL) end("RuntimeError: out of memory");
  double out = NAN;
  uint32_t n = 0;
  for (; from + n < to; n++) {
    uint32_t c = units[from + n];
    if (c == 0 || c >= 0x80) goto done;
    s[n] = c;
  }
  s[n] = 0;
  if (strcmp(s, "Infinity") == 0 || strcmp(s, "+Infinity") == 0) {
    out = INFINITY;
  } else if (strcmp(s, "-Infinity") == 0) {
    out = -INFINITY;
  } else if (is_decimal(s)) {
    out = read_decimal(s);
  } else if (s[0] == '0' && n > 2) {
    int bits = (s[1] | 32) == 'x' ? 4 : (s[1] | 32) == 'o' ? 3 : (s[1] | 32) == 'b' ? 1 : 0;
    if (bits) out = whole(s + 2, bits);
  }
done:
  if (s != small) free(s);
  return out;
}

double ritual_env_str_to_num(ptr words) { return number_of((const uint16_t *)(ritual_memory + words + 4), load32(words)); }

static ptr part(ptr words, uint32_t from, uint32_t to) {
  uint32_t n = to - from;
  ptr out = ritual_alloc(4 + 2 * n);
  memcpy(ritual_memory + out, &n, 4);
  memcpy(ritual_memory + out + 4, ritual_memory + words + 4 + 2 * (uint64_t)from, 2 * (size_t)n);
  return out;
}

// What s.split(by) does in JavaScript; without a separator it gives every unit.
ptr ritual_env_split(ptr words, ptr by) {
  uint32_t n = load32(words), step = load32(by), count = 1;
  const uint8_t *units = ritual_memory + words + 4, *what = ritual_memory + by + 4;
#define IS_HERE(i) (memcmp(units + 2 * (uint64_t)(i), what, 2 * (size_t)step) == 0)
  if (step == 0) count = n;
  for (uint32_t i = 0; step && i + (uint64_t)step <= n;)
    if (IS_HERE(i)) count++, i += step;
    else i++;
  ptr list = ritual_alloc(12), items = ritual_alloc(8 * count);
  uint32_t head[3] = {count, count, items};
  memcpy(ritual_memory + list, head, 12);
  uint32_t from = 0, i = 0;
  for (uint32_t k = 0; k < count; k++) {
    uint32_t to = n, next = n;
    if (step == 0) {
      to = next = k + 1;
    } else {
      while (i + (uint64_t)step <= n && !IS_HERE(i)) i++;
      if (i + (uint64_t)step <= n) to = i, next = i = i + step;
    }
    uint64_t item = part(words, from, to);
    memcpy(ritual_memory + items + 8 * (uint64_t)k, &item, 8);
    from = next;
  }
  return list;
}

// ---- Mistakes ----

_Noreturn void ritual_env_doom(ptr message) {
  catch_up(); // something before this may have been wrong
  fflush(stdout);
  fputs("Doom: ", stderr);
  print(stderr, message);
  end("");
}

_Noreturn void ritual_env_fail(double index, double length) {
  catch_up();
  if (length == -1) end("RangeError: cannot pop: the array is empty");
  if (length == -2) end("Error: this archetype was used before it was made");
  char i[64], n[64], out[200];
  write_number(i, index);
  write_number(n, length);
  snprintf(out, sizeof out, "RangeError: index %s is beyond the end (length %s)", i, n);
  end(out);
}

// ---- Time ----

// Milliseconds since the start.
double ritual_env_now(void) {
#ifdef _WIN32
  static LARGE_INTEGER start, second;
  LARGE_INTEGER now;
  QueryPerformanceCounter(&now);
  if (second.QuadPart == 0) {
    QueryPerformanceFrequency(&second);
    start = now;
  }
  return (double)(now.QuadPart - start.QuadPart) * 1000 / (double)second.QuadPart;
#else
  static struct timespec start;
  struct timespec now;
  clock_gettime(CLOCK_MONOTONIC, &now);
  if (start.tv_sec == 0 && start.tv_nsec == 0) start = now;
  return (now.tv_sec - start.tv_sec) * 1e3 + (now.tv_nsec - start.tv_nsec) / 1e6;
#endif
}

// ---- Rituals that wait ----
//
// This is like host/host.go; see also compiler/waiting.go.

enum { // addresses, and places in a frame
  FAULT = 16,
  CURRENT = 44,
  REGION = 48,
  PARENT = 8,
  STATUS = 12,
  RESULT = 16,
  WHY = 24, // also an address
  BUSY = 24,
  VARS = 32,
};

typedef struct job job; // something else than time that a ritual waits for; see files.c
static void drop_job(job *j);
static void finish_job(job *j, ptr leaf);
static void collect(void);

typedef struct { double due; ptr leaf; job *job; } timer;
static timer *timers; // the next one last
static uint32_t timer_count, timer_room;

static int depth;      // of calls into the program
static double since;   // when the innermost began, or had its last turn
static ptr main_frame; // 0 when it has finished

static void add_timer(double due, ptr leaf, job *j) {
  if (timer_count == timer_room) {
    timer_room = timer_room ? 2 * timer_room : 64;
    timers = realloc(timers, timer_room * sizeof *timers);
    if (timers == NULL) end("RuntimeError: out of memory");
  }
  uint32_t i = timer_count++;
  for (; i > 0 && timers[i - 1].due <= due; i--) timers[i] = timers[i - 1]; // equal ones stay in order
  timers[i] = (timer){due, leaf, j};
}

void ritual_env_slumber(double ms, ptr leaf) {
  add_timer(ritual_env_now() + (ms >= 1 ? trunc(ms) : 1), leaf, NULL); // also for NaN
}

static int is_due(double now) { return timer_count > 0 && timers[timer_count - 1].due <= now; }

static void mark_busy(ptr frame, uint32_t by) {
  for (; frame != 0; frame = load32(frame + PARENT)) store32(frame + BUSY, load32(frame + BUSY) + by);
}

// enter continues a frame. What is running already stays as it is.
static void enter(ptr frame) {
  double deadline = ritual_deadline(INFINITY);
  ptr below = load32(CURRENT);
  mark_busy(below, 1);
  store32(CURRENT, 0);
  depth++;
  since = ritual_env_now();
  ritual_run(frame);
  after_call();
  depth--;
  store32(CURRENT, below);
  mark_busy(below, UINT32_MAX);
  ritual_deadline(deadline);
}

static void fire(void) { // ends the first slumber
  timer t = timers[--timer_count];
  if (load32(t.leaf + STATUS) != 0) { // cancelled
    drop_job(t.job);
    return;
  }
  if (t.job) finish_job(t.job, t.leaf);
  else store32(t.leaf + STATUS, 1);
  enter(load32(t.leaf + PARENT));
  collect();
}

// A calculation makes room for rituals whose slumber is over every 10 ms.
double ritual_env_turn(void) {
  double now = ritual_env_now();
  if (!is_due(now) || now - since < 10 || depth >= 50 || redoing) return now;
  while (is_due(now)) fire();
  ptr top = ritual_alloc(0);
  for (ptr r = load32(REGION); r != 0; r = load32(r)) store32(r + 4, top); // others may refer to what is there now
  return since = ritual_env_now();
}

void ritual_env_done(ptr frame) {
  if (frame == main_frame) main_frame = 0;
}

static void slumber_until(double due) {
  double ms = due - ritual_env_now();
  if (ms <= 0) return;
  fflush(stdout);
#ifdef _WIN32
  if (ms > 1e9) ms = 1e9;
  // Sleep is up to 16 ms late. Windows 10 has better timers, since 2018.
#ifndef CREATE_WAITABLE_TIMER_HIGH_RESOLUTION
#define CREATE_WAITABLE_TIMER_HIGH_RESOLUTION 2
#endif
  static HANDLE fine;
  static int tried;
  if (!tried) fine = CreateWaitableTimerExW(NULL, NULL, CREATE_WAITABLE_TIMER_HIGH_RESOLUTION, TIMER_ALL_ACCESS);
  tried = 1;
  LARGE_INTEGER when = {.QuadPart = -(LONGLONG)ceil(ms * 1e4)}; // from now, in units of 100 ns
  if (fine == NULL || !SetWaitableTimer(fine, &when, 0, NULL, NULL, FALSE) || WaitForSingleObject(fine, INFINITE) != WAIT_OBJECT_0) Sleep((DWORD)ceil(ms));
#else
  struct timespec t = {(time_t)(ms / 1000), (long)(fmod(ms, 1000) * 1e6)};
  nanosleep(&t, NULL);
#endif
}

#include "collect.c"

static void start(void) {
  prepare_collecting();
  ritual_deadline(INFINITY);
  depth = 1;
  ptr frame = ritual_main();
  after_call();
  depth = 0;
  if (!ritual_main_waits) return;
  main_frame = frame;
  enter(frame);
  collect();
  while (main_frame != 0) {
    if (timer_count == 0) end("RuntimeError: the program waits for something that never comes");
    slumber_until(timers[timer_count - 1].due);
    for (double now = ritual_env_now(); main_frame != 0 && is_due(now);) fire();
  }
}

// ---- Mathematics ----

double ritual_env_fmod(double a, double b) { return fmod(a, b); }

#define MATH1(name) double ritual_Math_##name(double x) { return name(x); }
#define MATH2(name) double ritual_Math_##name(double x, double y) { return name(x, y); }
MATH1(sin) MATH1(cos) MATH1(tan) MATH1(asin) MATH1(acos) MATH1(atan)
MATH1(exp) MATH1(log) MATH1(log2) MATH1(log10) MATH1(cbrt)
MATH2(atan2) MATH2(hypot)

double ritual_Math_round(double x) { // halves go up
  double r = floor(x);
  return copysign(x - r >= 0.5 ? r + 1 : r, x);
}

double ritual_Math_sign(double x) { return x == 0 || isnan(x) ? x : copysign(1, x); }

double ritual_Math_pow(double x, double y) {
  return isnan(y) || (fabs(x) == 1 && isinf(y)) ? NAN : pow(x, y);
}

double ritual_Math_random(void) { // xorshift64*
  static uint64_t state;
  if (state == 0) {
    ritual_env_now();
    state = (uint64_t)time(NULL) * 0x9e3779b97f4a7c15u ^ (uintptr_t)ritual_memory ^ (uint64_t)clock();
#ifdef _WIN32
    LARGE_INTEGER now;
    QueryPerformanceCounter(&now);
    state ^= (uint64_t)now.QuadPart << 20;
#endif
    if (state == 0) state = 1;
  }
  state ^= state >> 12;
  state ^= state << 25;
  state ^= state >> 27;
  return (double)(state * 0x2545f4914f6cdd1du >> 11) * 0x1p-53;
}

#include "values.c"
#include "formats.c"
#include "pictures.c"
#include "files.c"
#include "tensors.c"
#include "cores.c"
#include "card.c"
#include "chants.c"
#include "summon.c"
#include "options.c"

int main(int count, char **given) {
#if OPTIONS
#ifdef _WIN32
  wchar_t **all = CommandLineToArgvW(GetCommandLineW(), &count); // given has only the letters of one language
  if (all == NULL) end("RuntimeError: out of memory");
  read_options(count, all);
#else
  read_options(count, given);
#endif
#endif
  prepare();
  ritual_env_now();
#if USES_CARD
  prepare_chants();
  if (ALWAYS_CARD && !has_card()) {
    fprintf(stderr, "no graphics card: %s\n", card_error);
    return 1;
  }
#endif
  start();
  leave_picture();
#if USES_CARD
  if (facts.count_card) printf("card: %d chants, %d operations, %d multiplications, %d taken back\n", did[0], did[1], did[2], undone);
#endif
  fflush(stdout);
  return 0;
}
