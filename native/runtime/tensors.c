// Hex and safetensors. host/grids.go and host/safetensors.go do the same, in Go, with the
// same messages; compiler/safetensors.js describes the format.

static ptr byte_list(const uint8_t *b, size_t n) { return new_list(&types[BYTE_LIST], n, b, n); }

ptr ritual_env_parse_hex(ptr words, uint32_t id, uint32_t unused) {
  uint32_t n = load32(words);
  const uint16_t *s = units_of(words);
  const char *why = n % 2 ? "hex needs two digits for every byte" : NULL;
  for (uint32_t i = 0; i < n; i++)
    if (hex(s[i]) < 0) why = "this is not hex";
  if (why) {
    wrong(NULL, why, "", "");
    falter(finish(&in.why));
    return 0;
  }
  bytes b = {0};
  for (uint32_t i = 0; i < n; i += 2) *more_bytes(&b, 1) = hex(s[i]) << 4 | hex(s[i + 1]);
  ptr out = room_for(16);
  put_value(ritual_memory + out, byte_list(b.bytes, b.size));
  free(b.bytes);
  return out;
}

enum { F64, F32, F16, BF16, I64, I32, I16, I8, U64, U32, U16, U8, IS_BOOL, KINDS };
static const struct { const char *name; int size; } tensor_kinds[] = {
  {"F64", 8}, {"F32", 4}, {"F16", 2}, {"BF16", 2}, {"I64", 8}, {"I32", 4}, {"I16", 2}, {"I8", 1}, {"U64", 8}, {"U32", 4}, {"U16", 2}, {"U8", 1}, {"BOOL", 1}};

// tensor_type says what a type becomes: its kind, or -1 if it is no tensor, and how many
// directions it has. A float3[] has a row for each.
static int tensor_type(const type *t, int *rank) {
  static const int known[] = {[T_NUMBER] = F64, [T_FLOAT] = F32, [T_HALF] = F16, [T_INT] = I32, [T_BYTE] = U8, [T_TINY] = I8, [T_THUTH] = IS_BOOL};
  *rank = 0;
  if (t->kind >= T_NUMBER && t->kind <= T_THUTH) return known[t->kind];
  *rank = t->kind == T_PACKED ? t->rank : 1;
  if (t->kind == T_VEC || t->kind == T_PACKED) return known[t->base];
  const type *of = &types[t->elem];
  if (t->kind != T_LIST || (of->kind != T_NUMBER && of->kind != T_VEC)) return -1;
  *rank = of->kind == T_VEC ? 2 : 1;
  return of->kind == T_VEC ? F32 : F64;
}

// width_of is what the last size of a tensor has to be for a small vector, or 0.
static uint32_t width_of(const type *t) {
  if (t->kind == T_LIST) t = &types[t->elem];
  return t->kind == T_VEC ? t->rank : strcmp(t->name, "float4x4") == 0 ? 4 : 0;
}

static text at_path; // where in the value we are, such as layers.0.weight

static size_t go_into(const char *name) {
  size_t before = at_path.count;
  if (before) add_unit(&at_path, '.');
  add(&at_path, name);
  return before;
}

static size_t go_into_item(uint32_t i) {
  char name[16];
  snprintf(name, sizeof name, "%u", i);
  return go_into(name);
}

// ---- To safetensors ----

typedef struct {
  text path;
  int kind, rank;
  uint32_t shape[16];
  const uint8_t *from;
  uint64_t count, take, step; // pieces, the bytes of each, and how far apart they are
  uint8_t one[8];             // of a single number
} tensor;

static struct {
  bytes tensors;
  text words; // as they are in the header
} saved;

static void save_value(const uint8_t *at, const type *t, const around *outer) {
  int rank, kind = tensor_type(t, &rank);
  if (kind >= 0) {
    tensor x = {.kind = kind, .rank = rank, .count = 1};
    add_units(&x.path, at_path.units, at_path.count);
    x.take = tensor_kinds[kind].size;
    if (rank == 0) {
      bytes b = {0};
      if (kind == F64) memcpy(x.one, at, 8);
      else if (kind == IS_BOOL) x.one[0] = get(at) != 0;
      else {
        put_small(&b, get_double(at), t->kind);
        memcpy(x.one, b.bytes, b.size);
        free(b.bytes);
      }
    } else if (t->kind == T_VEC) {
      x.shape[0] = t->rank;
      x.take = 4 * t->rank;
      x.from = at;
    } else {
      ptr list = get(at);
      x.count = load32(list);
      x.from = ritual_memory + load32(list + 8);
      x.step = t->each;
      x.shape[0] = x.count;
      if (t->kind == T_PACKED && rank > 1)
        for (int i = 0; i < rank; i++) x.shape[i] = load32(list + 12 + 4 * i);
      if (t->kind == T_LIST && rank == 2) {
        x.shape[1] = types[t->elem].rank;
        x.take = 4 * x.shape[1];
      }
    }
    memcpy(more_bytes(&saved.tensors, sizeof x), &x, sizeof x);
    return;
  }
  ptr v = get(at);
  if (t->kind == T_LIST) {
    items l = open_list(at, t);
    for (uint32_t i = 0; i < l.count; i++) {
      size_t before = go_into_item(i);
      save_value(element(&l, i), &types[t->elem], outer);
      at_path.count = before;
    }
  } else if (t->kind == T_ARCHETYPE) {
    if (is_around(v, outer)) end("TypeError: this archetype contains itself, so it cannot become safetensors");
    around here = {v, outer};
    for (uint32_t i = 0; i < t->count; i++) {
      const field *f = &fields[t->first + i];
      size_t before = go_into(f->name);
      save_value(ritual_memory + v + f->at, &types[f->type], &here);
      at_path.count = before;
    }
  } else {
    if (saved.words.count) add_unit(&saved.words, ',');
    add_quoted(&saved.words, at_path.units, at_path.count, 0);
    add_unit(&saved.words, ':');
    if (t->kind == T_GLYPH) add_quoted_name(&saved.words, names[t->first + v]);
    else add_quoted(&saved.words, units_of(v), load32(v), 0);
  }
}

ptr ritual_env_to_safetensors(ptr at, uint32_t id) {
  look_in(at, texts[id]);
  at_path.count = 0;
  save_value(ritual_memory + at, &types[texts[id]], NULL);
  tensor *all = (tensor *)saved.tensors.bytes;
  size_t n = saved.tensors.size / sizeof *all;
  text header = {0};
  add_unit(&header, '{');
  if (saved.words.count) {
    add(&header, "\"__metadata__\":{");
    add_units(&header, saved.words.units, saved.words.count);
    add_unit(&header, '}');
  }
  uint64_t size = 0;
  for (int each = 8; each > 0; each /= 2) { // the largest numbers go first, so that all of them are aligned
    for (size_t i = 0; i < n; i++) {
      tensor *x = &all[i];
      if (tensor_kinds[x->kind].size != each) continue;
      char part[96];
      if (header.count > 1) add_unit(&header, ',');
      add_quoted(&header, x->path.units, x->path.count, 0);
      snprintf(part, sizeof part, ":{\"dtype\":\"%s\",\"shape\":[", tensor_kinds[x->kind].name);
      add(&header, part);
      for (int k = 0; k < x->rank; k++) {
        snprintf(part, sizeof part, k ? ",%u" : "%u", x->shape[k]);
        add(&header, part);
      }
      uint64_t more = x->count * x->take;
      snprintf(part, sizeof part, "],\"data_offsets\":[%llu,%llu]}", (unsigned long long)size, (unsigned long long)(size + more));
      add(&header, part);
      size += more;
    }
  }
  add_unit(&header, '}');
  bytes b = utf8_of(header.units, header.count);
  while (b.size % 8) *more_bytes(&b, 1) = ' ';
  uint64_t length = b.size;
  ptr out = new_list(&types[BYTE_LIST], 0, NULL, 0);
  if (8 + length + size > UINT32_MAX) end("RuntimeError: out of memory");
  ptr data = room_for(8 + length + size);
  store32(out, 8 + length + size);
  store32(out + 4, 8 + length + size);
  store32(out + 8, data);
  uint8_t *to = ritual_memory + data;
  memcpy(to, &length, 8);
  memcpy(to + 8, b.bytes, length);
  to += 8 + length;
  for (int each = 8; each > 0; each /= 2) {
    for (size_t i = 0; i < n; i++) {
      const tensor *x = &all[i];
      if (tensor_kinds[x->kind].size != each) continue;
      const uint8_t *from = x->from ? x->from : x->one;
      if (x->take == x->step) {
        memcpy(to, from, x->count * x->take);
        to += x->count * x->take;
      } else {
        for (uint64_t k = 0; k < x->count; k++, to += x->take) memcpy(to, from + k * x->step, x->take);
      }
    }
  }
  for (size_t i = 0; i < n; i++) free(all[i].path.units);
  saved.tensors.size = saved.words.count = 0;
  free(header.units);
  free(b.bytes);
  return out;
}

// ---- From safetensors ----

typedef struct {
  text name;
  size_t at; // of its value in the header
  int kind;  // KINDS if it is another one
  text kind_name;
  double *shape;
  size_t rank;
  const uint8_t *data;
  size_t size;
} entry_of;

typedef struct { entry_of *all; size_t count, room; } entries;

static struct { entries tensors, words; } opened;

static text string_here(void) {
  text t = {0};
  in.i++;
  for (int32_t c; (c = next_in_string()) >= 0;) add_code(&t, c);
  return t;
}

static int same_text(const text *a, const text *b) { return a->count == b->count && (a->count == 0 || memcmp(a->units, b->units, 2 * a->count) == 0); }

static entry_of *entry_named(const entries *in_these, const text *name) {
  for (size_t i = 0; i < in_these->count; i++)
    if (same_text(&in_these->all[i].name, name)) return &in_these->all[i];
  return NULL;
}

// read_names goes through an archetype of JSON. If a name is there twice, the last one counts.
static void read_names(entries *to) {
  in.i++;
  skip_space();
  int go = peek() != '}';
  if (!go) in.i++;
  while (go) {
    text name = string_here();
    skip_space();
    in.i++; // :
    skip_space();
    entry_of *e = entry_named(to, &name);
    if (e) {
      free(name.units);
    } else {
      if (to->count == to->room) {
        to->room = 2 * to->room + 16;
        to->all = or_end(realloc(to->all, to->room * sizeof *to->all));
      }
      e = &to->all[to->count++];
      *e = (entry_of){.name = name};
    }
    e->at = in.i;
    skip_value();
    go = after_item();
  }
}

static void forget(entries *e) {
  for (size_t i = 0; i < e->count; i++) {
    free(e->all[i].name.units);
    free(e->all[i].kind_name.units);
    free(e->all[i].shape);
  }
  free(e->all);
  *e = (entries){0};
}

// whole_numbers reads a list of sizes or places.
static int whole_numbers(size_t at, double **out, size_t *count) {
  bytes b = {0};
  in.i = at;
  int good = peek() == '[';
  for (int go = good && into_list(); go; go = after_item()) {
    double x = -1;
    if (is_number_here()) read_number(&x, T_NUMBER, NULL);
    else skip_value();
    good = good && x == trunc(x) && x >= 0 && x <= 0x1p53 - 1;
    memcpy(more_bytes(&b, 8), &x, 8);
  }
  *out = (double *)b.bytes;
  *count = b.size / 8;
  return good;
}

static int read_entry(entry_of *e, const uint8_t *data, size_t size) {
  entries parts = {0};
  double *at = NULL;
  size_t places = 0;
  const entry_of *kind, *shape, *offsets;
  in.i = e->at;
  if (peek() != '{') return 0;
  read_names(&parts);
  kind = shape = offsets = NULL;
  for (size_t i = 0; i < parts.count; i++) {
    if (is_name(&parts.all[i].name, "dtype")) kind = &parts.all[i];
    if (is_name(&parts.all[i].name, "shape")) shape = &parts.all[i];
    if (is_name(&parts.all[i].name, "data_offsets")) offsets = &parts.all[i];
  }
  int good = kind && shape && offsets && in.s[kind->at] == '"' && whole_numbers(shape->at, &e->shape, &e->rank) && whole_numbers(offsets->at, &at, &places);
  good = good && places == 2 && at[0] <= at[1] && at[1] <= (double)size;
  if (good) {
    in.i = kind->at;
    e->kind_name = string_here();
    for (e->kind = 0; e->kind < KINDS && !is_ascii(&e->kind_name, tensor_kinds[e->kind].name);) e->kind++;
    e->data = data + (size_t)at[0];
    e->size = at[1] - at[0];
    double n = e->kind < KINDS ? tensor_kinds[e->kind].size : 0;
    for (size_t i = 0; i < e->rank; i++) n *= e->shape[i];
    good = e->kind == KINDS || n == (double)e->size;
  }
  free(at);
  forget(&parts);
  return good;
}

static int open_safetensors(const uint8_t *file, size_t size) {
  uint64_t n = 0;
  if (size < 8) return 0;
  memcpy(&n, file, 8);
  if (n > size - 8 || !is_utf8(file + 8, n)) return 0;
  static text header; // what in.s is
  header.count = 0;
  more(&header, n + 1);
  for (const char *s = (const char *)file + 8; s < (const char *)file + 8 + n;) add_code(&header, next_code(&s));
  size_t from = 0;
#define BLANK(c) ((is_space(c) && (c) != 0xfeff) || (c) == 0x85)
  while (header.count > 0 && BLANK(header.units[header.count - 1])) header.count--;
  while (from < header.count && BLANK(header.units[from])) from++;
  in.s = header.units;
  in.n = header.count;
  in.i = from;
  in.count = 0;
  in.with_nan = 0;
  if (!check_json(0) || in.i != in.n || header.units[from] != '{') return 0;
  in.i = from;
  read_names(&opened.tensors);
  for (size_t i = 0; i < opened.tensors.count; i++) {
    entry_of *e = &opened.tensors.all[i];
    if (!is_name(&e->name, "__metadata__")) {
      if (!read_entry(e, file + 8 + n, size - 8 - n)) return 0;
      continue;
    }
    in.i = e->at;
    if (peek() != '{') return 0;
    read_names(&opened.words);
    for (size_t k = 0; k < opened.words.count; k++)
      if (in.s[opened.words.all[k].at] != '"') return 0;
    free(e->name.units); // it is none of them
    *e = opened.tensors.all[--opened.tensors.count];
    i--;
  }
  return 1;
}

static double number_in(const entry_of *e, size_t i) {
  const uint8_t *at = e->data + i * tensor_kinds[e->kind].size;
  uint64_t wide = 0;
  memcpy(&wide, at, tensor_kinds[e->kind].size);
  uint32_t word = e->kind == BF16 ? wide << 16 : wide;
  float f;
  double d;
  memcpy(&f, &word, 4);
  memcpy(&d, &wide, 8);
  switch (e->kind) {
  case F64: return d;
  case F32: case BF16: return f;
  case F16: return from_half(wide);
  case I64: return (int64_t)wide;
  case I32: return (int32_t)wide;
  case I16: return (int16_t)wide;
  case I8: return (int8_t)wide;
  case IS_BOOL: return wide != 0;
  }
  return wide;
}

static int fits_kind(const entry_of *e, int want) {
  int k = e->kind;
  if (want == I32) return k == I32 || k == I16 || k == U16 || k == I8 || k == U8 || k == IS_BOOL;
  if (want == U8) return k == U8 || k == IS_BOOL;
  if (want == I8 || want == IS_BOOL) return k == want;
  return k != KINDS;
}

static int wrong_here(const char *after) {
  wrong(NULL, "'", "", "");
  add_units(&in.why, at_path.units, at_path.count);
  add(&in.why, after);
  return 0;
}

static int by_number(const void *a, const void *b) {
  uint32_t x = *(const uint32_t *)a, y = *(const uint32_t *)b;
  return x < y ? -1 : x > y;
}

// find_items collects which items of a list are there.
static void find_items(bytes *to, const entries *e) {
  for (size_t i = 0; i < e->count; i++) {
    const text *n = &e->all[i].name;
    size_t at = 0;
    if (at_path.count) {
      at = at_path.count + 1;
      if (n->count < at || n->units[at - 1] != '.' || memcmp(n->units, at_path.units, 2 * (at - 1)) != 0) continue;
    }
    uint32_t item = 0;
    size_t k = at;
    for (; k < n->count && n->units[k] >= '0' && n->units[k] <= '9' && k - at < 10; k++) item = item * 10 + n->units[k] - '0';
    if (k == at || k - at > 9 || (k < n->count && n->units[k] != '.') || (k - at > 1 && n->units[at] == '0')) continue;
    memcpy(more_bytes(to, 4), &item, 4);
  }
}

static int load_value(uint8_t *slot, const type *t) {
  int rank, kind = tensor_type(t, &rank);
  if (kind >= 0) {
    const entry_of *e = entry_named(&opened.tensors, &at_path);
    if (e == NULL) return wrong_here("' is missing");
    const char *shown = t->shown;
    if (!fits_kind(e, kind)) {
      const char *of = t->kind == T_LIST ? types[t->elem].kind == T_VEC ? "float" : "number" : t->kind == T_PACKED || t->kind == T_VEC ? NULL : shown;
      if (of == NULL) of = kind == F32 ? "float" : kind == F16 ? "half" : kind == I32 ? "int" : kind == U8 ? "byte" : "tiny";
      wrong_here("' holds ");
      add_units(&in.why, e->kind_name.units, e->kind_name.count);
      return wrong_more(", which does not fit ", of, "");
    }
    size_t n = e->size / tensor_kinds[e->kind].size;
    uint32_t wide = width_of(t);
    if ((e->rank != (size_t)rank && !(rank == 0 && n == 1)) || (wide && e->shape[rank - 1] != wide) || (wide && t->kind == T_PACKED && e->shape[0] != 4)) {
      wrong_here("' has the shape [");
      for (size_t i = 0; i < e->rank; i++) {
        char size[32];
        snprintf(size, sizeof size, i ? ", %.0f" : "%.0f", e->shape[i]);
        add(&in.why, size);
      }
      return wrong_more("], which does not fit ", shown, "");
    }
    if (rank == 0) {
      double x = number_in(e, 0);
      if (kind == IS_BOOL) {
        put_value(slot, x != 0);
      } else {
        fit(&x, t->kind);
        memcpy(slot, &x, 8);
      }
      return 1;
    }
    if (n > UINT32_MAX) end("RuntimeError: out of memory");
    bytes b = {0};
    if (t->kind == T_LIST && !wide) {
      for (size_t i = 0; i < n; i++) {
        double x = number_in(e, i);
        memcpy(more_bytes(&b, 8), &x, 8);
      }
    } else {
      for (size_t i = 0; i < n; i++) {
        put_small(&b, number_in(e, i), t->kind == T_PACKED ? t->base : T_FLOAT);
        if (t->kind == T_LIST && wide == 3 && i % 3 == 2) put_small(&b, 0, T_FLOAT); // a float3 takes as much as a float4
      }
    }
    if (t->kind == T_VEC) {
      memset(slot, 0, wide > 2 ? 16 : 8);
      memcpy(slot, b.bytes, b.size);
    } else {
      ptr list = new_list(t, t->kind == T_LIST && wide ? n / wide : n, b.bytes, b.size);
      if (t->kind == T_PACKED && rank > 1)
        for (int i = 0; i < rank; i++) store32(list + 12 + 4 * i, e->shape[i]);
      put_value(slot, list);
    }
    free(b.bytes);
    return 1;
  }
  if (t->kind == T_LIST) { // what is there, in order; there may be gaps
    bytes found = {0}, b = {0};
    find_items(&found, &opened.tensors);
    find_items(&found, &opened.words);
    uint32_t *which = (uint32_t *)found.bytes, count = 0;
    size_t n = found.size / 4;
    if (n) qsort(which, n, 4, by_number);
    int good = 1;
    for (size_t i = 0; good && i < n; i++) {
      if (i > 0 && which[i] == which[i - 1]) continue;
      uint8_t item[16];
      size_t before = go_into_item(which[i]);
      good = load_value(item, &types[t->elem]);
      at_path.count = before;
      if (good) memcpy(more_bytes(&b, t->each), item, t->each), count++;
    }
    if (good) put_value(slot, new_list(t, count, b.bytes, b.size));
    free(found.bytes);
    free(b.bytes);
    return good;
  }
  if (t->kind == T_ARCHETYPE) {
    ptr made = new_archetype(t);
    for (uint32_t i = 0; i < t->count; i++) {
      const field *f = &fields[t->first + i];
      size_t before = go_into(f->name);
      int good = load_value(ritual_memory + made + f->at, &types[f->type]);
      at_path.count = before;
      if (!good) return 0;
    }
    put_value(slot, made);
    return 1;
  }
  const entry_of *e = entry_named(&opened.words, &at_path);
  if (e == NULL) return wrong_here("' is missing");
  in.i = e->at;
  text word = string_here();
  if (t->kind == T_WORDS) {
    put_value(slot, finish(&word));
    return 1;
  }
  for (uint32_t i = 0; i < t->count; i++) {
    if (is_name(&word, names[t->first + i])) {
      free(word.units);
      put_value(slot, i);
      return 1;
    }
  }
  free(word.units);
  wrong_here("': ");
  return not_a_glyph(t);
}

ptr ritual_env_parse_safetensors(ptr file, uint32_t id) {
  LOOK_AT_LIST(file);
  ptr out = room_for(16);
  at_path.count = 0;
  int good = open_safetensors(ritual_memory + load32(file + 8), load32(file));
  if (!good) wrong(NULL, "this is not safetensors", "", "");
  else good = load_value(ritual_memory + out, &types[texts[id]]);
  forget(&opened.tensors);
  forget(&opened.words);
  if (good) return out;
  falter(finish(&in.why));
  return 0;
}
