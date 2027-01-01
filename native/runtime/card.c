// The graphics card, through the same library as in package gpu: wgpu-native, which is loaded
// when a program needs the card for the first time. What it does is explained there; here is
// only one program, so nobody has to share, and its buffers stay until it ends. What a program
// has on the card is in chants.c.

#if USES_CARD

#ifdef __x86_64__
#include <emmintrin.h>
#endif
#ifndef _WIN32
#include <dlfcn.h>
#endif

// ---- webgpu.h of version 27, as far as this needs it ----

typedef struct { const char *data; size_t length; } view;
typedef struct { void *next; uint32_t mode; void *call, *data1, *data2; } callback;
typedef struct { void *next; uint32_t kind; } chained;
typedef struct { chained c; uint64_t backends, flags; uint32_t a[4]; view b; uint32_t d[2]; void *e[2]; } instance_extras; // in wgpu.h
typedef struct { void *next; void *features; uint32_t waits; uint64_t most_waits; } instance_descriptor;
typedef struct { void *next; uint32_t level, power, fallback, backend; void *surface; } adapter_options;
typedef struct { void *next; view vendor, architecture, device, description; uint32_t backend, kind, ids[2], more[8]; } adapter_info;
typedef struct {
  void *next;
  uint32_t a[14];
  uint64_t uniform_binding, storage_binding;
  uint32_t b[2], vertex_buffers;
  uint64_t buffer_size;
  uint32_t c[11], more[8];
} limits_of;
typedef struct {
  void *next;
  view label;
  size_t feature_count;
  void *features;
  limits_of *limits;
  void *queue_next;
  view queue_label;
  callback lost;
  void *error_next, *error_call, *error_data1, *error_data2;
} device_descriptor;
typedef struct { void *next; view label; uint64_t usage, size; uint32_t mapped; } buffer_descriptor;
typedef struct { chained c; view code; } wgsl_source;
typedef struct { void *next; view label; } shader_descriptor;
typedef struct { void *next, *module; view entry; size_t constant_count; void *constants; } stage;
typedef struct { void *next; view label; void *layout; stage compute; } compute_descriptor;
typedef struct { void *next; uint32_t binding; void *buffer; uint64_t offset, size; void *sampler, *texture; } binding;
typedef struct { void *next; view label; void *layout; size_t count; const binding *entries; } group_descriptor;
typedef struct { uint32_t compare, fail, depth_fail, pass; } stencil_face;
typedef struct {
  void *next;
  uint32_t format, writes, compare;
  stencil_face front, back;
  uint32_t read_mask, write_mask;
  int32_t bias;
  float slope, clamp;
} depth_state;
typedef struct { void *next; uint32_t format; void *blend; uint64_t mask; } color_target;
typedef struct { stage s; size_t target_count; const color_target *targets; } fragment_state;
typedef struct {
  void *next;
  view label;
  void *layout;
  struct { stage s; size_t buffer_count; void *buffers; } vertex;
  struct { void *next; uint32_t topology, strip, front, cull, unclipped; } primitive;
  const depth_state *depth;
  struct { void *next; uint32_t count, mask, alpha; } samples;
  const fragment_state *fragment;
} render_descriptor;
typedef struct { void *next, *view; uint32_t slice; void *resolve; uint32_t load, store; double clear[4]; } color_attachment;
typedef struct { void *view; uint32_t load, store; float clear; uint32_t read_only, stencil[4]; } depth_attachment;
typedef struct { void *next; view label; size_t color_count; const color_attachment *colors; const depth_attachment *depth; void *queries, *times; } pass_descriptor;
typedef struct {
  void *next;
  view label;
  uint64_t usage;
  uint32_t dimension, size[3], format, levels, samples;
  size_t format_count;
  void *formats;
} texture_descriptor;

#define LIBRARY(F) \
  F(void *, CreateInstance, (const instance_descriptor *)) \
  F(uint64_t, InstanceRequestAdapter, (void *, const adapter_options *, callback)) \
  F(void, InstanceProcessEvents, (void *)) \
  F(void, InstanceRelease, (void *)) \
  F(uint32_t, AdapterGetInfo, (void *, adapter_info *)) \
  F(uint32_t, AdapterGetLimits, (void *, limits_of *)) \
  F(uint64_t, AdapterRequestDevice, (void *, const device_descriptor *, callback)) \
  F(void, AdapterRelease, (void *)) \
  F(void *, DeviceGetQueue, (void *)) \
  F(uint32_t, DevicePoll, (void *, uint32_t, const void *)) \
  F(void, DevicePushErrorScope, (void *, uint32_t)) \
  F(uint64_t, DevicePopErrorScope, (void *, callback)) \
  F(void *, DeviceCreateShaderModule, (void *, const shader_descriptor *)) \
  F(void, ShaderModuleRelease, (void *)) \
  F(void *, DeviceCreateComputePipeline, (void *, const compute_descriptor *)) \
  F(void *, ComputePipelineGetBindGroupLayout, (void *, uint32_t)) \
  F(void *, DeviceCreateBindGroup, (void *, const group_descriptor *)) \
  F(void, BindGroupRelease, (void *)) \
  F(void *, DeviceCreateBuffer, (void *, const buffer_descriptor *)) \
  F(void, BufferDestroy, (void *)) \
  F(void, BufferRelease, (void *)) \
  F(uint64_t, BufferMapAsync, (void *, uint64_t, size_t, size_t, callback)) \
  F(void *, BufferGetMappedRange, (void *, size_t, size_t)) \
  F(void, BufferUnmap, (void *)) \
  F(void, QueueWriteBuffer, (void *, void *, uint64_t, const void *, size_t)) \
  F(void, QueueSubmit, (void *, size_t, void *const *)) \
  F(void *, DeviceCreateCommandEncoder, (void *, const void *)) \
  F(void, CommandEncoderCopyBufferToBuffer, (void *, void *, uint64_t, void *, uint64_t, uint64_t)) \
  F(void *, CommandEncoderFinish, (void *, const void *)) \
  F(void, CommandEncoderRelease, (void *)) \
  F(void, CommandBufferRelease, (void *)) \
  F(void *, CommandEncoderBeginComputePass, (void *, const void *)) \
  F(void, ComputePassEncoderSetPipeline, (void *, void *)) \
  F(void, ComputePassEncoderSetBindGroup, (void *, uint32_t, void *, size_t, const uint32_t *)) \
  F(void, ComputePassEncoderDispatchWorkgroups, (void *, uint32_t, uint32_t, uint32_t)) \
  F(void, ComputePassEncoderEnd, (void *)) \
  F(void, ComputePassEncoderRelease, (void *)) \
  F(void *, DeviceCreateRenderPipeline, (void *, const render_descriptor *)) \
  F(void *, RenderPipelineGetBindGroupLayout, (void *, uint32_t)) \
  F(void *, CommandEncoderBeginRenderPass, (void *, const pass_descriptor *)) \
  F(void, RenderPassEncoderSetPipeline, (void *, void *)) \
  F(void, RenderPassEncoderSetBindGroup, (void *, uint32_t, void *, size_t, const uint32_t *)) \
  F(void, RenderPassEncoderDraw, (void *, uint32_t, uint32_t, uint32_t, uint32_t)) \
  F(void, RenderPassEncoderEnd, (void *)) \
  F(void, RenderPassEncoderRelease, (void *)) \
  F(void *, DeviceCreateTexture, (void *, const texture_descriptor *)) \
  F(void *, TextureCreateView, (void *, const void *)) \
  F(void, TextureDestroy, (void *)) \
  F(void, TextureRelease, (void *)) \
  F(void, TextureViewRelease, (void *))

#define F(result, name, given) static result (*wgpu##name) given;
LIBRARY(F)
#undef F

enum { COPY_SRC = 4, COPY_DST = 8, MAP_READ = 1, UNIFORM = 64, STORAGE = 128 };
enum { INPUT_USAGE = UNIFORM | COPY_DST, LIST_USAGE = STORAGE | COPY_DST | COPY_SRC, BACK_USAGE = MAP_READ | COPY_DST };

static int did[3]; // chants, operations and multiplications, for tests

// ---- Starting ----

static void *instance, *device, *queue;
static uint64_t card_limit; // for a buffer
static int failures;        // of multiplications
static char card_error[400]; // why the last thing did not work

static int card_fails(const char *why) {
  if (why != card_error) snprintf(card_error, sizeof card_error, "%s", why);
  return 0;
}

static int load_library(void) {
#ifdef _WIN32
  static wchar_t path[32768], all[32768];
  HMODULE lib = NULL;
  DWORD n = GetEnvironmentVariableW(L"WGPU_NATIVE_PATH", path, 32768);
  if (n > 0) {
    lib = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
    if (!lib) return card_fails("the library in WGPU_NATIVE_PATH cannot be loaded");
  }
  // The current folder does not count, since whoever can write there could make this run anything.
  for (int step = 0; !lib && step < 2; step++) {
    if (step == 0) {
      GetModuleFileNameW(NULL, all, 32768);
      wchar_t *last = wcsrchr(all, L'\\');
      if (last) *last = 0;
    } else {
      n = GetEnvironmentVariableW(L"PATH", all, 32768);
      if (n == 0 || n >= 32768) break;
    }
    for (wchar_t *dir = all, *next; !lib && dir; dir = next) {
      next = step ? wcschr(dir, L';') : NULL;
      if (next) *next++ = 0;
      size_t length = wcslen(dir);
      int whole = length > 2 && ((dir[1] == L':' && (dir[2] == L'\\' || dir[2] == L'/')) || (dir[0] == L'\\' && dir[1] == L'\\'));
      if (!whole || length > 32000) continue;
      _snwprintf(path, 32768, L"%ls\\wgpu_native.dll", dir);
      if (GetFileAttributesW(path) != INVALID_FILE_ATTRIBUTES) lib = LoadLibraryExW(path, NULL, LOAD_WITH_ALTERED_SEARCH_PATH);
    }
  }
  if (!lib) return card_fails("wgpu_native.dll is missing: put it beside this program, or its path into WGPU_NATIVE_PATH; it is in https://github.com/gfx-rs/wgpu-native/releases/tag/v27.0.4.0");
#define FIND(name) (void *)GetProcAddress(lib, name)
#else
#ifdef __APPLE__
  const char *name = "libwgpu_native.dylib";
#else
  const char *name = "libwgpu_native.so";
#endif
  const char *given = getenv("WGPU_NATIVE_PATH"), *from = getenv("PATH");
  void *lib = given && *given ? dlopen(given, RTLD_NOW) : NULL;
  char path[4096];
  for (const char *dir = from; !lib && dir && !(given && *given);) {
    const char *stop = strchr(dir, ':');
    size_t length = stop ? (size_t)(stop - dir) : strlen(dir);
    if (*dir == '/' && length < 3900) {
      snprintf(path, sizeof path, "%.*s/%s", (int)length, dir, name);
      if (access(path, R_OK) == 0) lib = dlopen(path, RTLD_NOW);
    }
    dir = stop ? stop + 1 : NULL;
  }
  if (!lib && !(given && *given)) lib = dlopen(name, RTLD_NOW); // the system knows more places
  if (!lib) return card_fails("libwgpu_native is missing: put its path into WGPU_NATIVE_PATH; it is in https://github.com/gfx-rs/wgpu-native/releases/tag/v27.0.4.0");
#define FIND(name) dlsym(lib, name)
#endif
#define F(result, name, given) if (!(wgpu##name = (result (*) given)FIND("wgpu" #name))) return card_fails("the library for it is of another version: it has no wgpu" #name);
  LIBRARY(F)
#undef F
  return 1;
}

typedef struct { int done; uint32_t status; void *got; } answer;

static void on_got(uint32_t status, void *got, view why, void *to, void *unused) {
  answer *a = to;
  *a = (answer){1, status, got};
  if (status != 1 && why.data && why.length < 300) snprintf(card_error, sizeof card_error, "%.*s", (int)why.length, why.data);
}

static void on_got_map(uint32_t status, view why, void *to, void *unused) { *(answer *)to = (answer){1, status}; }

static int surprises; // errors that belong to no try. Without a function for them, the library would end this program

static void on_surprise(void *const *of, uint32_t kind, view why, void *a, void *b) { __atomic_fetch_add(&surprises, 1, __ATOMIC_RELAXED); }

static void on_scope(uint32_t status, uint32_t kind, view why, void *to, void *unused) {
  answer *a = to;
  *a = (answer){1, status == 1 ? kind : 99};
  if (kind != 1 && why.data) snprintf(card_error, sizeof card_error, "%.*s", why.length < 390 ? (int)why.length : 390, why.data);
}

static int surprises_before;

static void try_this(void) {
  wgpuDevicePushErrorScope(device, 1); // what is wrong
  wgpuDevicePushErrorScope(device, 2); // no memory
  surprises_before = __atomic_load_n(&surprises, __ATOMIC_RELAXED);
}

// tried reports whether all since try_this has worked.
static int tried(int good) {
  for (int i = 0; i < 2; i++) {
    answer a = {0};
    wgpuDevicePopErrorScope(device, (callback){NULL, 2, (void *)on_scope, &a, NULL});
    while (!a.done) wgpuInstanceProcessEvents(instance);
    if (a.status != 1) good = 0;
  }
  if (surprises_before != __atomic_load_n(&surprises, __ATOMIC_RELAXED)) {
    surprises_before = __atomic_load_n(&surprises, __ATOMIC_RELAXED);
    good = card_fails("the device failed");
  }
  return good;
}

static void *make_module(const char *library, const char *code) {
  size_t a = strlen(library), b = strlen(code);
  char *all = or_end(malloc(a + b + 1));
  memcpy(all, library, a);
  memcpy(all + a, code, b);
  wgsl_source source = {{NULL, 2}, {all, a + b}};
  shader_descriptor d = {&source};
  void *module = wgpuDeviceCreateShaderModule(device, &d);
  free(all);
  return module;
}

static void *make_pipeline(void *module) {
  compute_descriptor d = {.compute = {.module = module, .entry = {"main", 4}}};
  return wgpuDeviceCreateComputePipeline(device, &d);
}

static void *make_raw_buffer(uint64_t size, uint32_t usage) {
  buffer_descriptor d = {.usage = usage, .size = size};
  return wgpuDeviceCreateBuffer(device, &d);
}

static void *multiplier, *multiplier_layout, *multiplier_size;

static int start_card(void) {
  if (!load_library()) return 0;
  adapter_options options = {.power = 2};
#ifdef _WIN32
  const uint64_t drivers[] = {1, 8}; // Vulkan, Direct3D 12
#elif defined(__APPLE__)
  const uint64_t drivers[] = {4};
#else
  const uint64_t drivers[] = {1};
#endif
  answer a = {0};
  for (size_t i = 0; i < sizeof drivers / sizeof *drivers; i++) {
    instance_extras extras = {.c = {NULL, 0x00030006}, .backends = drivers[i]};
    instance_descriptor d = {&extras};
    if (!(instance = wgpuCreateInstance(&d))) continue;
    a = (answer){0};
    wgpuInstanceRequestAdapter(instance, &options, (callback){NULL, 2, (void *)on_got, &a, NULL});
    while (!a.done) wgpuInstanceProcessEvents(instance);
    if (a.status == 1 && a.got) break;
    a.got = NULL;
    wgpuInstanceRelease(instance);
  }
  void *adapter = a.got;
  if (!adapter) return *card_error ? 0 : card_fails("there is none");
  adapter_info info = {0};
  limits_of all = {0};
  if (wgpuAdapterGetInfo(adapter, &info) != 1 || wgpuAdapterGetLimits(adapter, &all) != 1) return card_fails("the driver does not say what it can do");
  if (info.kind == 3) return card_fails("it is only simulated");
  all.next = NULL;
  device_descriptor d = {.limits = &all, .error_call = (void *)on_surprise};
  a = (answer){0};
  wgpuAdapterRequestDevice(adapter, &d, (callback){NULL, 2, (void *)on_got, &a, NULL});
  while (!a.done) wgpuInstanceProcessEvents(instance);
  wgpuAdapterRelease(adapter);
  if (a.status != 1 || !(device = a.got)) return *card_error ? 0 : card_fails("the driver does not start it");
  card_limit = all.storage_binding < all.buffer_size ? all.storage_binding : all.buffer_size;
  if (card_limit > 1 << 30) card_limit = 1 << 30;
  queue = wgpuDeviceGetQueue(device);
  try_this();
  void *module = make_module("", multiply_code);
  if (module) {
    multiplier = make_pipeline(module);
    multiplier_size = make_raw_buffer(16, INPUT_USAGE);
    if (multiplier) multiplier_layout = wgpuComputePipelineGetBindGroupLayout(multiplier, 0);
    wgpuShaderModuleRelease(module);
  }
  return tried(multiplier && multiplier_size && multiplier_layout);
}

// has_card starts the card unless that was tried before.
static int has_card(void) {
  static int state;
  if (state == 0) state = start_card() ? 1 : 2;
  return state == 1;
}

// ---- Buffers ----

typedef struct { void *buffer; uint64_t size; uint32_t usage; } kept;

// held is what the card has of a list.
typedef struct { int refs; kept in; int lost; } held;

static kept have[7]; // for one job after the other: inputs, output and its copy, inputs of works, flags and their copy, steps of gradients
static kept spare[64]; // those that lists had
static int spare_count;

static void flush(void);

static uint64_t round_up(uint64_t n) { return (n + 3 < 16 ? 16 : n + 3) & ~3ull; }

static void destroy(kept *k) {
  if (k->buffer) {
    wgpuBufferDestroy(k->buffer);
    wgpuBufferRelease(k->buffer);
  }
  *k = (kept){0};
}

static int make_buffer(kept *to, uint64_t size, uint32_t usage) {
  uint64_t most = card_limit & ~15ull;
  *to = (kept){0};
  if (size > most) return card_fails("too much for a buffer");
  size = (size + 4095) & ~4095ull;
  if (size > most) size = most;
  void *b = make_raw_buffer(size, usage);
  if (!b) return card_fails("no memory");
  *to = (kept){b, size, usage};
  return 1;
}

// new_list takes a buffer that nobody needs anymore, or makes one. Used says which it was.
static int new_list_buffer(kept *to, uint64_t size, int *used) {
  int best = -1;
  for (int i = 0; i < spare_count; i++)
    if (spare[i].size >= size && spare[i].size <= 2 * size + 4096 && (best < 0 || spare[i].size < spare[best].size)) best = i;
  if (used) *used = best >= 0;
  if (best < 0) return make_buffer(to, size, LIST_USAGE);
  *to = spare[best];
  memmove(&spare[best], &spare[best + 1], (--spare_count - best) * sizeof *spare);
  return 1;
}

static void put_away(kept *k) {
  if (k->buffer) {
    if (spare_count == 64) {
      flush(); // what waits may need it
      destroy(&spare[0]);
      memmove(&spare[0], &spare[1], --spare_count * sizeof *spare);
    }
    spare[spare_count++] = *k;
  }
  *k = (kept){0};
}

static void *job_buffer(int i, uint64_t size, uint32_t usage) {
  kept *k = &have[i];
  if (k->buffer && k->size >= size) return k->buffer;
  destroy(k);
  make_buffer(k, size, usage);
  return k->buffer;
}

static held *new_held(void) {
  held *h = or_end(calloc(1, sizeof *h));
  h->refs = 1;
  return h;
}

static void let_go_held(held *h) {
  if (h && --h->refs == 0) {
    put_away(&h->in);
    free(h);
  }
}

// map_back lets this program read a buffer that work which was sent has written, and gives its
// memory. What the processor has cached of it may be older, and some drivers do not tell it.
static const void *map_back(void *buffer, uint64_t size) {
  answer a = {0};
  wgpuDevicePoll(device, 1, NULL); // without this, the last numbers are now and then those of before
  wgpuBufferMapAsync(buffer, 1, 0, size, (callback){NULL, 2, (void *)on_got_map, &a, NULL});
  while (!a.done) {
    wgpuDevicePoll(device, 0, NULL);
    wgpuInstanceProcessEvents(instance);
  }
  if (a.status != 1) return NULL;
  const char *from = wgpuBufferGetMappedRange(buffer, 0, size);
#ifdef __x86_64__
  if (from) {
    _mm_mfence();
    for (const char *line = (const char *)((uintptr_t)from & ~63ull); line < from + size; line += 64) _mm_clflush(line);
    _mm_mfence();
  }
#endif
  return from;
}

// send_commands finishes some commands and sends them. The library ends this program if it gets
// something that is wrong, so that has to be known before.
static int send_commands(void *encoder) {
  void *commands = wgpuCommandEncoderFinish(encoder, NULL);
  wgpuCommandEncoderRelease(encoder);
  int good = tried(commands != NULL);
  try_this();
  if (good) wgpuQueueSubmit(queue, 1, &commands);
  if (commands) wgpuCommandBufferRelease(commands);
  return good;
}

static void *make_group(void *layout, const binding *entries, size_t count) {
  group_descriptor d = {.layout = layout, .count = count, .entries = entries};
  return wgpuDeviceCreateBindGroup(device, &d);
}

static binding buffer_at(uint32_t i, void *buffer, uint64_t offset, uint64_t size) { return (binding){.binding = i, .buffer = buffer, .offset = offset, .size = size}; }

// ---- Multiplying ----

static kept factors[4]; // a, b, c, and c for reading

// A system may think that a card hangs if it takes seconds, so this is how many pairs of numbers
// are multiplied at once.
#define MOST_PAIRS (1ull << 32)

static int multiply_now(const uint8_t *a, const uint8_t *b, uint64_t size_b, uint8_t *out, uint64_t rows, uint64_t k, uint64_t cols) {
  uint64_t wide_k = (k + 3) & ~3ull, wide_cols = (cols + 3) & ~3ull; // what the shader wants
  uint64_t size_a = rows * wide_k * 4, size_c = rows * wide_cols * 4, sizes[] = {size_a, size_b, size_c, size_c};
  static const uint32_t usages[] = {STORAGE | COPY_DST, STORAGE | COPY_DST, STORAGE | COPY_SRC, BACK_USAGE};
  for (int i = 0; i < 4; i++) {
    if (factors[i].buffer && factors[i].size >= sizes[i]) continue;
    destroy(&factors[i]);
    if (!make_buffer(&factors[i], (sizes[i] + 65535) & ~65535ull, usages[i])) return 0;
  }
  binding entries[] = {buffer_at(0, factors[0].buffer, 0, size_a), buffer_at(1, factors[1].buffer, 0, size_b), buffer_at(2, factors[2].buffer, 0, size_c), buffer_at(3, multiplier_size, 0, 16)};
  void *group = make_group(multiplier_layout, entries, 4);
  if (!group) return 0;
  if (wide_k == k) {
    wgpuQueueWriteBuffer(queue, factors[0].buffer, 0, a, size_a);
  } else {
    uint8_t *wide = or_end(calloc(size_a, 1));
    for (uint64_t r = 0; r < rows; r++) memcpy(wide + r * wide_k * 4, a + r * k * 4, k * 4);
    wgpuQueueWriteBuffer(queue, factors[0].buffer, 0, wide, size_a);
    free(wide);
  }
  wgpuQueueWriteBuffer(queue, factors[1].buffer, 0, b, size_b);
  uint64_t step = MOST_PAIRS / (k * cols) / 32 * 32;
  if (step < 32) step = 32;
  int good = 1;
  for (uint64_t first = 0; good && first < rows; first += step) {
    uint64_t last = first + step < rows ? first + step : rows;
    uint32_t size[] = {last, k, cols, first};
    wgpuQueueWriteBuffer(queue, multiplier_size, 0, size, 16);
    void *encoder = wgpuDeviceCreateCommandEncoder(device, NULL), *pass = wgpuCommandEncoderBeginComputePass(encoder, NULL);
    wgpuComputePassEncoderSetPipeline(pass, multiplier);
    wgpuComputePassEncoderSetBindGroup(pass, 0, group, 0, NULL);
    wgpuComputePassEncoderDispatchWorkgroups(pass, (cols + 31) / 32, (last - first + 31) / 32, 1);
    wgpuComputePassEncoderEnd(pass);
    wgpuComputePassEncoderRelease(pass);
    if (last == rows) wgpuCommandEncoderCopyBufferToBuffer(encoder, factors[2].buffer, 0, factors[3].buffer, 0, size_c);
    good = send_commands(encoder);
    if (good) wgpuDevicePoll(device, 1, NULL);
  }
  wgpuBindGroupRelease(group);
  const uint8_t *from = good ? map_back(factors[3].buffer, size_c) : NULL;
  if (!from) return 0;
  if (wide_cols == cols) memcpy(out, from, size_c);
  else
    for (uint64_t r = 0; r < rows; r++) memcpy(out + r * cols * 4, from + r * wide_cols * 4, cols * 4);
  wgpuBufferUnmap(factors[3].buffer);
  return 1;
}

static int multiply(const uint8_t *a, const uint8_t *b, uint64_t size_b, uint8_t *out, uint64_t rows, uint64_t k, uint64_t cols) {
  uint64_t most = card_limit & ~15ull;
  if (failures > 2 || rows * ((k + 3) & ~3ull) * 4 > most || rows * ((cols + 3) & ~3ull) * 4 > most || size_b > most) return 0;
  flush();
  try_this();
  if (tried(multiply_now(a, b, size_b, out, rows, k, cols))) return ++did[2];
  failures++;
  for (int i = 0; i < 4; i++) destroy(&factors[i]);
  return 0;
}

// ---- Shaders ----

enum { GROUP = 64 }; // rounds, as in the shaders
#define MOST_ONCE (65535 * GROUP) // that a card can start at once

typedef struct {
  int state; // 0: nobody has compiled it, 1: it works, 2: it does not
  void *pipeline, *layout;
  double rate; // rounds for each second
  int room;    // which of tapes it needs
  // For a chant that looks at triangles, which are drawn first; see gpu/triangles.go.
  int draws;
  void *draw_pipeline, *draw_layout;
  int words[2], corners;
  uint32_t size[2];
  void *textures[2], *views[2]; // what the pixels get, and how far away that is
} shader;

enum { HIT_FORMAT = 0x23, DEPTH_FORMAT = 0x2a };

static int make_drawing(shader *s, void *module, const char *code) {
  if (strncmp(code, "// draw ", 8) != 0) return 1;
  if (sscanf(code, "// draw %d %d %d", &s->words[0], &s->words[1], &s->corners) != 3) return 0;
  depth_state depth = {.format = DEPTH_FORMAT, .writes = 1, .compare = 2};
  color_target target = {.format = HIT_FORMAT, .mask = 15};
  fragment_state fragment = {{.module = module, .entry = {"pixel", 5}}, 1, &target};
  render_descriptor d = {.vertex = {.s = {.module = module, .entry = {"corner", 6}}}, .primitive = {.topology = 4, .front = 1, .cull = 1},
    .depth = &depth, .samples = {.count = 1, .mask = ~0u}, .fragment = &fragment};
  s->draw_pipeline = wgpuDeviceCreateRenderPipeline(device, &d);
  if (!s->draw_pipeline) return 0;
  s->draw_layout = wgpuRenderPipelineGetBindGroupLayout(s->draw_pipeline, 0);
  return s->draws = 1;
}

static int compile(shader *s, const char *library, const char *code) {
  if (s->state) return s->state == 1;
  try_this();
  void *module = make_module(library, code);
  int good = module && (s->pipeline = make_pipeline(module));
  if (good) s->layout = wgpuComputePipelineGetBindGroupLayout(s->pipeline, 0);
  good = good && make_drawing(s, module, code);
  if (module) wgpuShaderModuleRelease(module);
  good = tried(good);
  s->state = good ? 1 : 2;
  return good;
}

static int fit_drawing(shader *s, const uint32_t *inputs) { // makes the textures as large as the picture
  uint32_t size[2] = {inputs[s->words[0]], inputs[s->words[1]]};
  if (s->views[0] && s->size[0] == size[0] && s->size[1] == size[1]) return 1;
  for (int i = 0; i < 2; i++) {
    if (s->views[i]) wgpuTextureViewRelease(s->views[i]);
    if (s->textures[i]) {
      wgpuTextureDestroy(s->textures[i]);
      wgpuTextureRelease(s->textures[i]);
    }
    s->views[i] = s->textures[i] = NULL;
  }
  if (size[0] > 8192 || size[1] > 8192 || size[0] == 0 || size[1] == 0) return card_fails("the picture is too large");
  for (int i = 0; i < 2; i++) {
    texture_descriptor d = {.usage = i ? 16 : 16 | 4, .dimension = 2, .size = {size[0], size[1], 1}, .format = i ? DEPTH_FORMAT : HIT_FORMAT, .levels = 1, .samples = 1};
    if (!(s->textures[i] = wgpuDeviceCreateTexture(device, &d)) || !(s->views[i] = wgpuTextureCreateView(s->textures[i], NULL))) return 0;
  }
  s->size[0] = size[0], s->size[1] = size[1];
  return 1;
}

static int draw_triangles(shader *s, void *encoder, void *corners, uint64_t size) {
  binding entry = buffer_at(2 + s->corners, corners, 0, round_up(size));
  void *group = make_group(s->draw_layout, &entry, 1);
  if (!group) return 0;
  color_attachment color = {.view = s->views[0], .slice = ~0u, .load = 2, .store = 1, .clear = {-1, 0, 0, 1}};
  depth_attachment depth = {.view = s->views[1], .load = 2, .store = 2, .clear = 1};
  pass_descriptor d = {.color_count = 1, .colors = &color, .depth = &depth};
  void *pass = wgpuCommandEncoderBeginRenderPass(encoder, &d);
  if (pass) {
    wgpuRenderPassEncoderSetPipeline(pass, s->draw_pipeline);
    wgpuRenderPassEncoderSetBindGroup(pass, 0, group, 0, NULL);
    wgpuRenderPassEncoderDraw(pass, size / 48 * 3, 1, 0, 0);
    wgpuRenderPassEncoderEnd(pass);
    wgpuRenderPassEncoderRelease(pass);
  }
  wgpuBindGroupRelease(group);
  return pass != NULL;
}

// ---- Chants ----

typedef struct {
  held *held;          // what the card has of it, or NULL
  const uint8_t *data; // otherwise, this is what it gets
  uint64_t size;
  int write;
  int fresh;  // it was not on the card before
  kept saved; // a copy of what the chant changes, until it has worked
} job_list;

typedef struct {
  const char *code;
  shader *shader;
  uint64_t count; // of rounds
  uint32_t *inputs, input_count;
  job_list *lists;
  int list_count;
  uint32_t *totals; // what each round adds
  uint64_t total_count;
  held *sums; // the totals, if nobody waited
  int fault;  // the rounds came upon something that only the program can deal with
  int tape;   // they go back for a gradient, and need a buffer for their steps
  int later, sent; // nobody has to wait for them; and whether nobody did
} chant_job;

static void free_job(chant_job *j) {
  if (!j) return;
  for (int i = 0; i < j->list_count; i++) put_away(&j->lists[i].saved);
  let_go_held(j->sums);
  free(j->inputs);
  free(j->lists);
  free(j->totals);
  free(j);
}

enum { MOST_FLAGS = 256 }; // of which nobody knows yet what they say

static chant_job *sent_jobs[2 * MOST_FLAGS];
static int sent_count, seen_count; // how many were sent, and of how many of those it is known how they went

// How many rounds at once share how many bytes for their steps on the way back of a gradient.
// If that is not enough for some, the next one is.
static const struct { int rounds; uint32_t size; } tapes[] = {{16384, 64 << 20}, {4096, 64 << 20}, {1024, 64 << 20}, {1024, 256 << 20}, {256, 256 << 20}, {64, 256 << 20}, {64, 1 << 30}};
enum { TAPES = sizeof tapes / sizeof *tapes };

// look_at_flags finds out how the chants went that were sent. If that fails, their lists are lost.
static void look_at_flags(void) {
  int n = sent_count - seen_count;
  if (n == 0) return;
  chant_job **news = sent_jobs + seen_count;
  seen_count = sent_count;
  uint64_t size = 4 * n < 16 ? 16 : 4 * n;
  try_this();
  void *result = job_buffer(5, 4 * MOST_FLAGS, BACK_USAGE);
  const uint32_t *from = NULL;
  if (result) {
    void *encoder = wgpuDeviceCreateCommandEncoder(device, NULL);
    wgpuCommandEncoderCopyBufferToBuffer(encoder, have[4].buffer, 0, result, 0, size);
    if (send_commands(encoder) && (from = map_back(result, size))) {
      for (int i = 0; i < n; i++) news[i]->fault = from[i] != 0;
      wgpuBufferUnmap(result);
    }
  }
  if (tried(from != NULL)) return;
  for (int i = 0; i < n; i++) {
    for (int k = 0; k < news[i]->list_count; k++) news[i]->lists[k].held->lost = 1;
    if (news[i]->sums) news[i]->sums->lost = 1;
  }
}

// settle_jobs waits for the chants that were sent, and returns how many of them are right, from
// the first one on. For the others, it takes back what they did. The result is -1 if their
// lists are lost.
static int settle_jobs(void) {
  look_at_flags();
  int good = 0, lost = 0, n = sent_count;
  while (good < n && !sent_jobs[good]->fault) good++;
  for (int i = 0; i < n; i++)
    for (int k = 0; k < sent_jobs[i]->list_count; k++) lost |= sent_jobs[i]->lists[k].held->lost;
  for (int i = n - 1; i >= 0; i--) {
    for (int k = 0; k < sent_jobs[i]->list_count; k++) {
      job_list *l = &sent_jobs[i]->lists[k];
      if (i >= good && !lost && (l->fresh || l->saved.buffer)) {
        put_away(&l->held->in);
        l->held->in = l->saved;
        l->saved = (kept){0};
      }
      put_away(&l->saved);
    }
  }
  sent_count = seen_count = 0;
  return lost ? -1 : good;
}

enum { WORKED, FAILED, NO_ROOM };

static int chant_once(chant_job *job) {
  shader *s = job->shader;
  binding *entries = or_end(calloc(job->list_count + 4, sizeof *entries));
  int entry_count = 0, outcome = FAILED, copied = 0;
  void *group = NULL, *result = NULL, *flags = NULL;
  uint64_t input_size = (4 * (uint64_t)job->input_count + 15) & ~15ull, totals = round_up(4 + 4 * job->total_count);
  for (int i = 0; i < job->list_count; i++) job->lists[i].fresh = job->lists[i].held == NULL;

  try_this();
  void *in_ = job_buffer(0, input_size, INPUT_USAGE), *out = job_buffer(1, totals, LIST_USAGE);
  int good = in_ && out;
  if (good) {
    static const uint32_t none[4];
    wgpuQueueWriteBuffer(queue, in_, 0, job->inputs, 4 * job->input_count);
    if (input_size > 4 * job->input_count) wgpuQueueWriteBuffer(queue, in_, 4 * job->input_count, none, input_size - 4 * job->input_count);
    wgpuQueueWriteBuffer(queue, out, 0, none, 4); // no fault yet
    entries[entry_count++] = buffer_at(0, in_, 0, input_size);
    entries[entry_count++] = buffer_at(1, out, 0, totals);
  }
  for (int i = 0; good && i < job->list_count; i++) {
    job_list *l = &job->lists[i];
    uint64_t size = round_up(l->size);
    if (l->held) {
      good = !l->held->lost;
      if (good && l->write) good = new_list_buffer(&l->saved, size, NULL);
    } else {
      l->held = new_held();
      good = new_list_buffer(&l->held->in, size, NULL);
      if (good && l->size) wgpuQueueWriteBuffer(queue, l->held->in.buffer, 0, l->data, l->size);
    }
    entries[entry_count++] = buffer_at(2 + i, l->held->in.buffer, 0, size);
  }
  if (good) good = (result = job_buffer(2, totals, BACK_USAGE)) != NULL;
  if (good && job->tape) {
    uint64_t size = tapes[s->room].size < (card_limit & ~15ull) ? tapes[s->room].size : card_limit & ~15ull;
    void *tape = job_buffer(6, size, LIST_USAGE);
    good = tape != NULL;
    entries[entry_count] = buffer_at(entry_count, tape, 0, size);
    entry_count++;
  }
  if (good && s->draws) {
    good = fit_drawing(s, job->inputs);
    entries[entry_count] = (binding){.binding = entry_count, .texture = s->views[0]};
    entry_count++;
  }
  if (good) good = (group = make_group(s->layout, entries, entry_count)) != NULL;
  if (good && job->later) {
    if (sent_count - seen_count >= MOST_FLAGS || sent_count == 2 * MOST_FLAGS) look_at_flags();
    if (job->total_count) {
      job->sums = new_held();
      good = new_list_buffer(&job->sums->in, round_up(4 * job->total_count), NULL);
    }
    good = good && (flags = job_buffer(4, 4 * MOST_FLAGS, LIST_USAGE));
  }
  good = tried(good);

  const double pause = 0.05;            // seconds that the card may work before it looks around
  const uint64_t carefully = 256 * GROUP; // how many the first time, when nobody knows how long they take
  for (uint64_t first = 0; good && first < job->count;) {
    uint64_t n = carefully;
    if (s->rate > 0) {
      double more = s->rate * pause < MOST_ONCE ? s->rate * pause : MOST_ONCE;
      n = (uint64_t)more / GROUP * GROUP;
      if (n < GROUP) n = GROUP;
    }
    if (job->tape && n > (uint64_t)tapes[s->room].rounds) n = tapes[s->room].rounds;
    if (n > job->count - first) n = job->count - first;
    int last = first + n >= job->count;
    double start = ritual_env_now();
    try_this();
    if (first > 0) {
      uint32_t at = first;
      wgpuQueueWriteBuffer(queue, in_, 0, &at, 4);
    }
    void *encoder = wgpuDeviceCreateCommandEncoder(device, NULL);
    for (int i = 0; first == 0 && i < job->list_count; i++) {
      job_list *l = &job->lists[i];
      if (l->saved.buffer) wgpuCommandEncoderCopyBufferToBuffer(encoder, l->held->in.buffer, 0, l->saved.buffer, 0, round_up(l->size));
    }
    if (s->draws && first == 0) good = draw_triangles(s, encoder, job->lists[s->corners].held->in.buffer, job->lists[s->corners].size);
    void *pass = wgpuCommandEncoderBeginComputePass(encoder, NULL);
    wgpuComputePassEncoderSetPipeline(pass, s->pipeline);
    wgpuComputePassEncoderSetBindGroup(pass, 0, group, 0, NULL);
    wgpuComputePassEncoderDispatchWorkgroups(pass, (n + GROUP - 1) / GROUP, 1, 1);
    wgpuComputePassEncoderEnd(pass);
    wgpuComputePassEncoderRelease(pass);
    if (last && job->later) {
      wgpuCommandEncoderCopyBufferToBuffer(encoder, out, 0, flags, 4 * (sent_count - seen_count), 4);
      if (job->sums) wgpuCommandEncoderCopyBufferToBuffer(encoder, out, 4, job->sums->in.buffer, 0, 4 * job->total_count);
    } else if (last) {
      wgpuCommandEncoderCopyBufferToBuffer(encoder, out, 0, result, 0, totals);
    }
    int ready = send_commands(encoder);
    copied |= ready;
    if (ready && !(job->later && last)) wgpuDevicePoll(device, 1, NULL); // the card has to look around in between
    good = tried(good && ready);
    if (good && job->later && last) {
      job->sent = 1;
      sent_jobs[sent_count++] = job;
      outcome = WORKED;
      goto done;
    }
    first += n;
    // A few rounds say little, because starting takes time as well.
    double rate = n / ((ritual_env_now() - start) / 1000 + 1e-9), most = 4 * s->rate > carefully / pause * 4 ? 4 * s->rate : carefully / pause * 4;
    if (n >= carefully || s->rate == 0) s->rate = rate < most ? rate : most;
  }
  if (good) {
    try_this();
    const uint32_t *words = map_back(result, totals);
    if (words) {
      if (job->tape && words[0] == 2) {
        outcome = NO_ROOM;
        card_fails("a round takes more steps than there is room for");
      } else if (words[0] != 0) {
        job->fault = 1;
      } else {
        if (job->total_count) memcpy(job->totals, words + 1, 4 * job->total_count);
        outcome = WORKED;
      }
      wgpuBufferUnmap(result);
    }
    if (!tried(1)) outcome = FAILED;
  }
done:
  if (group) wgpuBindGroupRelease(group);
  free(entries);
  if (outcome == WORKED && job->sent) return outcome;
  let_go_held(job->sums);
  job->sums = NULL;
  for (int i = 0; i < job->list_count; i++) {
    job_list *l = &job->lists[i];
    if (outcome == WORKED) {
      put_away(&l->saved);
    } else if (l->fresh) {
      let_go_held(l->held);
      l->held = NULL;
    } else if (l->saved.buffer && !copied) { // nothing has happened yet
      put_away(&l->saved);
    } else if (l->saved.buffer) { // as it was before
      put_away(&l->held->in);
      l->held->in = l->saved;
      l->saved = (kept){0};
    }
  }
  return outcome;
}

// run_chant reports whether the card has done all rounds. Otherwise the lists are as before.
static int run_chant(chant_job *job) {
  if (failures > 2 || !compile(job->shader, chant_library, job->code)) return 0;
  flush();
  int outcome = chant_once(job);
  while (outcome == NO_ROOM && job->shader->room + 1 < TAPES) {
    job->shader->room++;
    outcome = chant_once(job);
  }
  did[0] += outcome == WORKED;
  return outcome == WORKED;
}

// read_held copies a list from the card.
static int read_held(held *h, uint8_t *to, uint64_t size) {
  extern double batch_ahead;
  if (!h->in.buffer) return 0;
  flush();
  if (h->lost) return 0;
  batch_ahead = 0;
  if (size == 0) return 1;
  uint64_t all = round_up(size);
  try_this();
  void *result = job_buffer(2, all, BACK_USAGE);
  const void *from = NULL;
  if (result) {
    void *encoder = wgpuDeviceCreateCommandEncoder(device, NULL);
    wgpuCommandEncoderCopyBufferToBuffer(encoder, h->in.buffer, 0, result, 0, all);
    if (send_commands(encoder) && (from = map_back(result, all))) {
      memcpy(to, from, size);
      wgpuBufferUnmap(result);
    }
  }
  return tried(from != NULL);
}

// copy_held makes another one on the card.
static held *copy_held(held *h, uint64_t size) {
  flush();
  if (!h->in.buffer || h->lost) return NULL;
  held *to = new_held();
  try_this();
  int good = new_list_buffer(&to->in, round_up(size), NULL);
  if (good) {
    void *encoder = wgpuDeviceCreateCommandEncoder(device, NULL);
    wgpuCommandEncoderCopyBufferToBuffer(encoder, h->in.buffer, 0, to->in.buffer, 0, round_up(size));
    good = send_commands(encoder);
  }
  if (tried(good)) return to;
  let_go_held(to);
  return NULL;
}

// ---- Operations on whole matrices, which wait here until there are some; see gpu/works.go ----

enum { SLOT = 256, TOGETHER = 64 };
#define MOST_STEPS (1ull << 30) // for one shader, before the card may do something else
#define ENOUGH 134217728.0      // steps that are worth sending at once
#define MOST_AHEAD 34359738368.0 // steps that nobody has waited for

typedef struct {
  const char *code;
  shader *shader;
  uint64_t count, cost; // rounds, and the steps of each
  uint32_t *inputs, input_count;
  job_list lists[8];
  int list_count;
} work_job;

static struct {
  void *encoder, *pass;
  void *groups[TOGETHER];
  uint8_t inputs[TOGETHER * SLOT];
  int parts;
  held **made; // results
  int made_count, made_room;
  double steps;
} batch;
double batch_ahead; // steps that were sent since somebody has waited

static void flush(void) {
  if (!batch.pass) return;
  try_this();
  wgpuComputePassEncoderEnd(batch.pass);
  wgpuComputePassEncoderRelease(batch.pass);
  void *commands = wgpuCommandEncoderFinish(batch.encoder, NULL);
  wgpuCommandEncoderRelease(batch.encoder);
  int good = tried(commands != NULL);
  if (good) {
    try_this();
    wgpuQueueWriteBuffer(queue, have[3].buffer, 0, batch.inputs, batch.parts * SLOT);
    wgpuQueueSubmit(queue, 1, &commands);
    good = tried(1);
  }
  if (commands) wgpuCommandBufferRelease(commands);
  for (int i = 0; i < batch.parts; i++) wgpuBindGroupRelease(batch.groups[i]);
  batch.pass = batch.encoder = NULL; // before lists go, which might flush again
  batch.parts = 0;
  for (int i = 0; i < batch.made_count; i++) {
    if (!good) batch.made[i]->lost = 1;
    let_go_held(batch.made[i]);
  }
  batch.made_count = 0;
  batch_ahead += batch.steps;
  batch.steps = 0;
  if (batch_ahead > MOST_AHEAD) {
    wgpuDevicePoll(device, 1, NULL);
    batch_ahead = 0;
  }
}

// run_work sends an operation and returns at once. If it returns 0, nothing has happened.
static int run_work(work_job *job) {
  if (failures > 2 || !compile(job->shader, work_library, job->code)) return 0;
  uint64_t most = MOST_STEPS / (job->cost ? job->cost : 1);
  if (most > MOST_ONCE) most = MOST_ONCE;
  most = most / GROUP * GROUP;
  if (most < GROUP) most = GROUP;
  uint64_t parts = (job->count + most - 1) / most;
  if (parts > TOGETHER) return 0;
  if (batch.parts + parts > TOGETHER) flush();
  binding entries[9];
  void *groups[TOGETHER];
  int made = 0;
  try_this();
  void *in_ = job_buffer(3, TOGETHER * SLOT, INPUT_USAGE);
  int good = in_ != NULL;
  for (int i = 0; i < job->list_count; i++) job->lists[i].fresh = job->lists[i].held == NULL;
  for (int i = 0; good && i < job->list_count; i++) {
    job_list *l = &job->lists[i];
    uint64_t size = round_up(l->size);
    if (l->held) {
      good = !l->held->lost;
    } else {
      int used;
      l->held = new_held();
      good = new_list_buffer(&l->held->in, size, &used);
      if (good && l->data && l->size) {
        if (used) flush(); // what waits may still need what was there before
        wgpuQueueWriteBuffer(queue, l->held->in.buffer, 0, l->data, l->size);
      }
    }
    entries[1 + i] = buffer_at(2 + i, l->held->in.buffer, 0, size);
  }
  for (; good && made < (int)parts; made++) {
    entries[0] = buffer_at(0, in_, (batch.parts + made) * SLOT, 4 * job->input_count);
    if (!(groups[made] = make_group(job->shader->layout, entries, 1 + job->list_count))) good = 0;
    if (!good) break;
  }
  if (!tried(good)) {
    for (int i = 0; i < made; i++) wgpuBindGroupRelease(groups[i]);
    for (int i = 0; i < job->list_count; i++) {
      if (!job->lists[i].fresh) continue;
      let_go_held(job->lists[i].held);
      job->lists[i].held = NULL;
    }
    return 0;
  }
  if (!batch.pass) {
    batch.encoder = wgpuDeviceCreateCommandEncoder(device, NULL);
    batch.pass = wgpuCommandEncoderBeginComputePass(batch.encoder, NULL);
  }
  wgpuComputePassEncoderSetPipeline(batch.pass, job->shader->pipeline);
  for (uint64_t part = 0; part < parts; part++) {
    uint32_t first = part * most;
    uint64_t rounds = job->count - first < most ? job->count - first : most;
    uint8_t *to = batch.inputs + batch.parts * SLOT;
    memset(to, 0, SLOT);
    memcpy(to, job->inputs, 4 * job->input_count);
    memcpy(to, &first, 4);
    wgpuComputePassEncoderSetBindGroup(batch.pass, 0, groups[part], 0, NULL);
    wgpuComputePassEncoderDispatchWorkgroups(batch.pass, (rounds + GROUP - 1) / GROUP, 1, 1);
    batch.groups[batch.parts++] = groups[part];
  }
  for (int i = 0; i < job->list_count; i++) {
    if (!job->lists[i].write) continue;
    if (batch.made_count == batch.made_room) {
      batch.made_room = 2 * batch.made_room + 16;
      batch.made = or_end(realloc(batch.made, batch.made_room * sizeof *batch.made));
    }
    job->lists[i].held->refs++;
    batch.made[batch.made_count++] = job->lists[i].held;
  }
  did[1]++;
  batch.steps += (double)job->count * job->cost;
  if (batch.steps > ENOUGH || batch.parts == TOGETHER) flush();
  return 1;
}

#endif
