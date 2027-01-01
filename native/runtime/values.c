// Values as words and as JSON, and JSON as values. host/values.go, host/words.go and
// host/json.go do the same, in Go, and explain how it should look.

#include <ctype.h>

// ---- Text that grows, in units of UTF-16 ----

typedef struct { uint16_t *units; size_t count, room; } text;

static void *or_end(void *p) {
  if (p == NULL) end("RuntimeError: out of memory");
  return p;
}

static void more(text *t, size_t n) {
  if (t->count + n <= t->room) return;
  t->room = 2 * (t->count + n) + 64;
  if (t->room > 1ull << 32) end("RuntimeError: out of memory"); // it would not fit into the program
  t->units = or_end(realloc(t->units, t->room * 2));
}

static void add_unit(text *t, uint32_t c) {
  more(t, 1);
  t->units[t->count++] = c;
}

static void add_code(text *t, uint32_t c) {
  if (c < 0x10000) {
    add_unit(t, c);
  } else {
    add_unit(t, 0xd800 + ((c - 0x10000) >> 10));
    add_unit(t, 0xdc00 + ((c - 0x10000) & 1023));
  }
}

// next_code reads UTF-8 that is known to be right.
static uint32_t next_code(const char **s) {
  const uint8_t *b = (const uint8_t *)*s;
  int n = b[0] < 0x80 ? 1 : b[0] < 0xe0 ? 2 : b[0] < 0xf0 ? 3 : 4;
  uint32_t c = n == 1 ? b[0] : b[0] & (0xff >> (n + 1));
  for (int i = 1; i < n; i++) c = c << 6 | (b[i] & 63);
  *s += n;
  return c;
}

static void add(text *t, const char *s) {
  while (*s) add_code(t, next_code(&s));
}

static void add_number(text *t, double x, int kind) {
  char out[64];
  write_number(out, kind == T_FLOAT || kind == T_HALF ? shortest(x, kind) : x);
  add(t, out);
}

// code_at gives the character at i and goes on. Half of a pair becomes U+FFFD.
static uint32_t code_at(const uint16_t *units, size_t n, size_t *i) {
  uint32_t c = units[(*i)++];
  if (c < 0xd800 || c >= 0xe000) return c;
  if (c < 0xdc00 && *i < n && units[*i] >= 0xdc00 && units[*i] < 0xe000)
    return 0x10000 + ((c - 0xd800) << 10) + (units[(*i)++] - 0xdc00);
  return 0xfffd;
}

static void add_units(text *t, const uint16_t *units, size_t n) {
  more(t, n);
  for (size_t i = 0; i < n;) add_code(t, code_at(units, n, &i));
}

static const uint16_t *units_of(ptr words) { return (const uint16_t *)(ritual_memory + words + 4); }

// What JSON.stringify does with words.
static void add_quoted(text *t, const uint16_t *units, size_t n, int toml) {
  more(t, n + 2);
  add_unit(t, '"');
  for (size_t i = 0; i < n;) {
    uint32_t c = code_at(units, n, &i);
    const char *known;
    if (c == '"' || c == '\\') {
      add_unit(t, '\\');
      add_unit(t, c);
    } else if (c < ' ' && c != 0 && (known = strchr("\b\t\n\f\r", c)) != NULL) {
      add_unit(t, '\\');
      add_unit(t, "btnfr"[known - "\b\t\n\f\r"]);
    } else if (c < ' ' || (toml && c == 127)) {
      char out[8];
      snprintf(out, sizeof out, "\\u%04x", c);
      add(t, out);
    } else {
      add_code(t, c);
    }
  }
  add_unit(t, '"');
}

static void add_quoted_name(text *t, const char *s) {
  text u = {0};
  add(&u, s);
  add_quoted(t, u.units, u.count, 0);
  free(u.units);
}

// A name in TOML has quotes if it is not plain.
static void add_key(text *t, const uint16_t *units, size_t n) {
  int bare = n > 0;
  for (size_t i = 0; i < n; i++) bare &= units[i] < 128 && (isalnum(units[i]) || units[i] == '_' || units[i] == '-');
  if (bare) add_units(t, units, n);
  else add_quoted(t, units, n, 1);
}

static void add_key_name(text *t, const char *s) {
  text u = {0};
  add(&u, s);
  add_key(t, u.units, u.count);
  free(u.units);
}

// room_for is ritual_alloc for sizes that may be too large.
static ptr room_for(uint64_t size) {
  if (size > MOST * (uint64_t)PAGE) end("RuntimeError: out of memory");
  return ritual_alloc(size);
}

// finish makes words of a text, which is gone then.
static ptr finish(text *t) {
  ptr out = room_for(4 + 2 * (uint64_t)t->count);
  store32(out, t->count);
  if (t->count) memcpy(ritual_memory + out + 4, t->units, 2 * t->count);
  free(t->units);
  *t = (text){0};
  return out;
}

// ---- Values ----

#define DEEPEST 10000

typedef struct around { ptr at; const struct around *next; } around; // the archetypes around a value

static int is_around(ptr at, const around *outer) {
  for (; outer; outer = outer->next)
    if (outer->at == at) return 1;
  return 0;
}

static void check_depth(int level) {
  if (level > DEEPEST) end("RangeError: this value is nested too deeply");
}

static double get_double(const uint8_t *at) {
  double x;
  memcpy(&x, at, 8);
  return x;
}

static double small_at(const uint8_t *data, int base, uint64_t i) {
  float f;
  uint16_t h;
  int32_t n;
  switch (base) {
  case T_FLOAT:
    memcpy(&f, data + 4 * i, 4);
    return f;
  case T_HALF:
    memcpy(&h, data + 2 * i, 2);
    return from_half(h);
  case T_INT:
    memcpy(&n, data + 4 * i, 4);
    return n;
  case T_BYTE:
    return data[i];
  }
  return (int8_t)data[i];
}

// what_is gives the type of the archetype at hand, also for a spirit.
static const type *what_is(const type *t, ptr at) { return t->kind == T_SPIRIT ? &types[kinds[load32(at - 8) - 1]] : t; }

// A list of any kind, to go through it. For a grid these are its rows.
typedef struct {
  uint32_t count;
  const uint8_t *data;
  const type *t;
  uint32_t sizes[16]; // of a grid
  int rank;           // 1 if there are numbers in it, 0 if it is a T_LIST
  uint64_t step;      // numbers in a row
} items;

static int is_list(const type *t) { return t->kind == T_VEC || t->kind == T_PACKED || t->kind == T_LIST; }

// open_list takes where the value is: an address, or the numbers themselves for a T_VEC.
static items open_list(const uint8_t *at, const type *t) {
  items l = {.t = t};
  if (t->kind == T_VEC) {
    l.count = t->rank;
    l.data = at;
    l.rank = l.step = 1;
    return l;
  }
  ptr list = get(at);
  l.count = load32(list);
  l.data = ritual_memory + load32(list + 8);
  if (t->kind == T_LIST) return l;
  l.rank = t->rank;
  l.step = 1;
  if (l.rank > 1) {
    for (int i = 0; i < l.rank; i++) l.sizes[i] = load32(list + 12 + 4 * i);
    for (int i = 1; i < l.rank; i++) l.step *= l.sizes[i];
    l.count = l.sizes[0];
  }
  return l;
}

// row is one of a grid.
static items row(const items *l, uint32_t i) {
  items r = *l;
  r.rank--;
  r.data = l->data + i * l->step * l->t->each;
  for (int k = 0; k < r.rank; k++) r.sizes[k] = l->sizes[k + 1];
  r.count = r.sizes[0];
  r.step = 1;
  for (int k = 1; k < r.rank; k++) r.step *= r.sizes[k];
  return r;
}

static const uint8_t *element(const items *l, uint32_t i) { return l->data + (uint64_t)i * l->t->each; }

static void add_words(text *t, ptr words) { add_units(t, units_of(words), load32(words)); }

// place_of finds a field of an artifact or a tome.
static const uint8_t *place_of(const type *t, ptr at, const char *name) {
  for (uint32_t i = 0; i < t->count; i++)
    if (strcmp(fields[t->first + i].name, name) == 0) return ritual_memory + at + fields[t->first + i].at;
  ritual_trap();
}

static const type *type_of(const type *t, const char *name) {
  for (uint32_t i = 0; i < t->count; i++)
    if (strcmp(fields[t->first + i].name, name) == 0) return &types[fields[t->first + i].type];
  ritual_trap();
}

// ---- On one line, as tell shows it ----

static void show(text *to, const uint8_t *at, const type *t, const around *outer, int level);

static void show_list(text *to, const items *l, const around *outer, int level) {
  const char *comma = outer ? ", " : l->rank > 1 ? "\n" : ",";
  if (outer) add(to, "[");
  for (uint32_t i = 0; i < l->count; i++) {
    if (i > 0) add(to, comma);
    if (l->rank == 0) {
      show(to, element(l, i), &types[l->t->elem], outer, level);
    } else if (l->rank == 1) {
      add_number(to, small_at(l->data, l->t->base, i), l->t->base);
    } else {
      items r = row(l, i);
      show_list(to, &r, outer, level);
    }
  }
  if (outer) add(to, "]");
}

static void show(text *to, const uint8_t *at, const type *t, const around *outer, int level) {
  check_depth(++level);
  if (t->kind == T_VEC || is_list(t)) {
    if (t->maybe && get(at) == 0) {
      add(to, "void");
      return;
    }
    items l = open_list(at, t);
    show_list(to, &l, outer, level);
    return;
  }
  if (t->kind <= T_TINY) {
    add_number(to, get_double(at), t->kind);
    return;
  }
  ptr v = get(at);
  if (t->kind == T_THUTH) {
    add(to, v ? "true" : "false");
    return;
  }
  if (t->kind == T_GLYPH) {
    add(to, names[t->first + v]);
    return;
  }
  if (v == 0 && t->maybe) {
    add(to, "void");
    return;
  }
  if (t->kind == T_WORDS) {
    if (outer) add_quoted(to, units_of(v), load32(v), 0);
    else add_words(to, v);
    return;
  }
  t = what_is(t, v);
  if (t->look == T_ARTIFACT) {
    ptr kind = get(place_of(t, v, "type"));
    char size[40];
    add_words(to, get(place_of(t, v, "name")));
    add(to, " (");
    if (load32(kind)) add_words(to, kind);
    else add(to, "unknown type");
    snprintf(size, sizeof size, ", %u bytes)", load32(get(place_of(t, v, "bytes"))));
    add(to, size);
    return;
  }
  if (is_around(v, outer)) { // it contains itself
    add(to, t->name);
    add(to, " { ... }");
    return;
  }
  around here = {v, outer};
  if (t->look == T_TOME) {
    items k = open_list(place_of(t, v, "keys"), type_of(t, "keys")), x = open_list(place_of(t, v, "values"), type_of(t, "values"));
    // Keys and values can be small numbers as well, and those are in packed lists.
    for (uint32_t i = 0; i < k.count; i++) {
      add(to, i ? ", " : "{ ");
      if (k.rank) add_number(to, small_at(k.data, k.t->base, i), k.t->base);
      else show(to, element(&k, i), &types[k.t->elem], &here, level);
      add(to, ": ");
      if (x.rank) add_number(to, small_at(x.data, x.t->base, i), x.t->base);
      else show(to, element(&x, i), &types[x.t->elem], &here, level);
    }
    add(to, k.count ? " }" : "{}");
    return;
  }
  add(to, t->name);
  add(to, " { ");
  for (uint32_t i = 0; i < t->count; i++) {
    const field *f = &fields[t->first + i];
    if (i > 0) add(to, ", ");
    add(to, f->name);
    add(to, ": ");
    show(to, ritual_memory + v + f->at, &types[f->type], &here, level);
  }
  add(to, " }");
}

// slot_of gives the place of a value that the program has at hand.
static const uint8_t *slot_of(const ptr *v, const type *t) { return t->kind == T_VEC ? ritual_memory + *v : (const uint8_t *)v; }

// look_in asks the graphics card about a value of which the program gives the address of a slot.
static void look_in(ptr at, uint32_t id) {
  if (types[id].kind >= T_WORDS) look_up(get(ritual_memory + at), id);
}

ptr ritual_env_val_to_str(ptr v, uint32_t id) {
  if (types[texts[id]].kind >= T_WORDS) look_up(v, texts[id]);
  const type *t = &types[texts[id]];
  text to = {0};
  show(&to, slot_of(&v, t), t, NULL, 0);
  return finish(&to);
}

// ---- On many lines, as `${value}` shows an archetype ----

// has_fields returns the type of an archetype that is shown with its fields, or NULL.
static const type *has_fields(const uint8_t *at, const type *t) {
  if (t->kind != T_ARCHETYPE && t->kind != T_SPIRIT) return NULL;
  ptr v = get(at);
  if (v == 0) return NULL;
  t = what_is(t, v);
  return t->look == T_PLAIN ? t : NULL;
}

static const type *is_section(const uint8_t *at, const type *t, const around *outer) {
  const type *is = has_fields(at, t);
  return is && !is_around(get(at), outer) ? is : NULL;
}

// A list of nothing but archetypes becomes sections, too.
static int are_sections(const uint8_t *at, const type *t, const around *outer) {
  if (t->kind != T_LIST || get(at) == 0 || load32(get(at)) == 0) return 0;
  items l = open_list(at, t);
  for (uint32_t i = 0; i < l.count; i++)
    if (!is_section(element(&l, i), &types[t->elem], outer)) return 0;
  return 1;
}

static void show_inline(text *to, const uint8_t *at, const type *t, const around *outer, int level);

static void inline_list(text *to, const items *l, const around *outer, int level);

static void inline_number(text *to, double x, int kind) {
  if (isnan(x)) add(to, "nan");
  else if (isinf(x)) add(to, x > 0 ? "inf" : "-inf");
  else add_number(to, x, kind);
}

static void inline_item(text *to, const items *l, uint32_t i, const around *outer, int level) {
  if (l->rank == 0) {
    show_inline(to, element(l, i), &types[l->t->elem], outer, level);
  } else if (l->rank == 1) {
    inline_number(to, small_at(l->data, l->t->base, i), l->t->base);
  } else {
    items r = row(l, i);
    inline_list(to, &r, outer, level);
  }
}

static void inline_list(text *to, const items *l, const around *outer, int level) {
  add(to, "[");
  for (uint32_t i = 0; i < l->count; i++) {
    if (i > 0) add(to, ", ");
    inline_item(to, l, i, outer, level);
  }
  add(to, "]");
}

static void show_inline(text *to, const uint8_t *at, const type *t, const around *outer, int level) {
  check_depth(++level);
  if (t->kind <= T_TINY) {
    inline_number(to, get_double(at), t->kind);
    return;
  }
  ptr v = t->kind == T_VEC ? 1 : get(at);
  if (t->kind == T_GLYPH) {
    add_quoted_name(to, names[t->first + v]);
    return;
  }
  if (t->kind == T_THUTH || v == 0) {
    add(to, t->kind != T_THUTH ? "void" : v ? "true" : "false");
    return;
  }
  if (is_list(t)) {
    items l = open_list(at, t);
    inline_list(to, &l, outer, level);
    return;
  }
  if (t->kind == T_WORDS) {
    add_quoted(to, units_of(v), load32(v), 0);
    return;
  }
  const type *is = what_is(t, v);
  if (is != t && t->kind == T_SPIRIT) {
    add(to, is->name);
    add(to, " ");
  }
  if (is->look == T_ARTIFACT) {
    text s = {0};
    show(&s, at, t, NULL, level);
    add_quoted(to, s.units, s.count, 0);
    free(s.units);
    return;
  }
  if (is_around(v, outer)) {
    add(to, "{ ... }");
    return;
  }
  around here = {v, outer};
  if (is->look == T_TOME) {
    items k = open_list(place_of(is, v, "keys"), type_of(is, "keys")), x = open_list(place_of(is, v, "values"), type_of(is, "values"));
    for (uint32_t i = 0; i < k.count; i++) {
      add(to, i ? ", " : "{ ");
      text key = {0};
      if (k.rank) add_number(&key, small_at(k.data, k.t->base, i), k.t->base);
      else show(&key, element(&k, i), &types[k.t->elem], NULL, level);
      add_key(to, key.units, key.count);
      free(key.units);
      add(to, " = ");
      inline_item(to, &x, i, &here, level);
    }
    add(to, k.count ? " }" : "{}");
    return;
  }
  for (uint32_t i = 0; i < is->count; i++) {
    const field *f = &fields[is->first + i];
    add(to, i ? ", " : "{ ");
    add_key_name(to, f->name);
    add(to, " = ");
    show_inline(to, ritual_memory + v + f->at, &types[f->type], &here, level);
  }
  add(to, is->count ? " }" : "{}");
}

typedef struct path { const struct path *outer; const char *name; uint32_t index; } path; // name is NULL for an index

static void add_path(text *to, const path *p) {
  if (p == NULL) return;
  add_path(to, p->outer);
  if (p->outer) add(to, ".");
  add_key_name(to, p->name);
}

static void show_section(text *to, ptr v, const type *t, const path *where, const around *outer, int level);

static void add_section(text *to, const uint8_t *at, const type *t, const path *where, int many, const around *outer, int level) {
  const type *is = has_fields(at, t);
  add(to, many ? "\n\n[[" : "\n\n[");
  add_path(to, where);
  add(to, many ? "]]" : "]");
  if (t->kind == T_SPIRIT) {
    add(to, " # ");
    add(to, is->name);
  }
  show_section(to, get(at), is, where, outer, level);
}

static void show_section(text *to, ptr v, const type *t, const path *where, const around *outer, int level) {
  check_depth(++level);
  around here = {v, outer};
  int later = 0;
  for (uint32_t i = 0; i < t->count; i++) {
    const field *f = &fields[t->first + i];
    const uint8_t *at = ritual_memory + v + f->at;
    if (is_section(at, &types[f->type], &here) || are_sections(at, &types[f->type], &here)) {
      later = 1;
      continue;
    }
    add(to, "\n");
    add_key_name(to, f->name);
    add(to, " = ");
    show_inline(to, at, &types[f->type], &here, level);
  }
  for (uint32_t i = 0; later && i < t->count; i++) {
    const field *f = &fields[t->first + i];
    const uint8_t *at = ritual_memory + v + f->at;
    path inner = {where, f->name};
    if (is_section(at, &types[f->type], &here)) {
      add_section(to, at, &types[f->type], &inner, 0, &here, level);
    } else if (are_sections(at, &types[f->type], &here)) {
      items l = open_list(at, &types[f->type]);
      for (uint32_t k = 0; k < l.count; k++) add_section(to, element(&l, k), &types[l.t->elem], &inner, 1, &here, level);
    }
  }
}

ptr ritual_env_to_words(ptr v, uint32_t id) {
  if (types[texts[id]].kind >= T_WORDS) look_up(v, texts[id]);
  const type *t = &types[texts[id]];
  const uint8_t *at = slot_of(&v, t);
  text to = {0};
  const type *is = has_fields(at, t);
  if (is) {
    add(&to, is->name);
    show_section(&to, v, is, NULL, NULL, 0);
  } else {
    show(&to, at, t, NULL, 0);
  }
  return finish(&to);
}

// ---- To JSON ----

static void json(text *to, const uint8_t *at, const type *t, const around *outer, int level);

static void json_number(text *to, double x, int kind) {
  if (isfinite(x)) add_number(to, x, kind);
  else add(to, "null");
}

static void json_list(text *to, const items *l, const around *outer, int level) {
  add_unit(to, '[');
  for (uint32_t i = 0; i < l->count; i++) {
    if (i > 0) add_unit(to, ',');
    if (l->rank == 0) {
      json(to, element(l, i), &types[l->t->elem], outer, level);
    } else if (l->rank == 1) {
      json_number(to, small_at(l->data, l->t->base, i), l->t->base);
    } else {
      items r = row(l, i);
      json_list(to, &r, outer, level);
    }
  }
  add_unit(to, ']');
}

static void json(text *to, const uint8_t *at, const type *t, const around *outer, int level) {
  check_depth(++level);
  if (is_list(t)) {
    items l = open_list(at, t);
    json_list(to, &l, outer, level);
    return;
  }
  if (t->kind <= T_TINY) {
    json_number(to, get_double(at), t->kind);
    return;
  }
  ptr v = get(at);
  switch (t->kind) {
  case T_THUTH:
    add(to, v ? "true" : "false");
    return;
  case T_GLYPH:
    add_quoted_name(to, names[t->first + v]);
    return;
  case T_WORDS:
    add_quoted(to, units_of(v), load32(v), 0);
    return;
  }
  if (is_around(v, outer)) end("TypeError: this archetype contains itself, so it cannot become JSON");
  around here = {v, outer};
  add_unit(to, '{');
  for (uint32_t i = 0; i < t->count; i++) {
    const field *f = &fields[t->first + i];
    if (i > 0) add_unit(to, ',');
    add_quoted_name(to, f->name);
    add_unit(to, ':');
    json(to, ritual_memory + v + f->at, &types[f->type], &here, level);
  }
  add_unit(to, '}');
}

ptr ritual_env_to_json(ptr at, uint32_t id) {
  look_in(at, texts[id]);
  text to = {0};
  json(&to, ritual_memory + at, &types[texts[id]], NULL, 0);
  return finish(&to);
}

// ---- To TOML, which is also how tell shows an archetype ----

static void toml_inline(text *to, const uint8_t *at, const type *t, const around *outer, int level);

static void toml_number(text *to, double x, int kind) {
  size_t from = to->count;
  inline_number(to, x, kind);
  if (!isfinite(x) || fabs(x) < 0x1p63) return;
  for (size_t i = from; i < to->count; i++)
    if (to->units[i] == 'e') return;
  add(to, ".0"); // an integer has to fit in 64 bits, other numbers need not
}

static void toml_list(text *to, const items *l, const around *outer, int level) {
  add(to, "[");
  for (uint32_t i = 0; i < l->count; i++) {
    if (i > 0) add(to, ", ");
    if (l->rank == 0) {
      toml_inline(to, element(l, i), &types[l->t->elem], outer, level);
    } else if (l->rank == 1) {
      toml_number(to, small_at(l->data, l->t->base, i), l->t->base);
    } else {
      items r = row(l, i);
      toml_list(to, &r, outer, level);
    }
  }
  add(to, "]");
}

static void not_around(ptr v, const around *outer) {
  if (is_around(v, outer)) end("TypeError: this archetype contains itself, so it cannot become TOML");
}

static void toml_inline(text *to, const uint8_t *at, const type *t, const around *outer, int level) {
  check_depth(++level);
  if (is_list(t)) {
    items l = open_list(at, t);
    toml_list(to, &l, outer, level);
    return;
  }
  if (t->kind <= T_TINY) {
    toml_number(to, get_double(at), t->kind);
    return;
  }
  ptr v = get(at);
  if (t->kind == T_THUTH) {
    add(to, v ? "true" : "false");
  } else if (t->kind == T_GLYPH) {
    add_quoted_name(to, names[t->first + v]);
  } else if (t->kind == T_WORDS) {
    add_quoted(to, units_of(v), load32(v), 1);
  } else if (t->count == 0) {
    add(to, "{}");
  } else {
    not_around(v, outer);
    around here = {v, outer};
    for (uint32_t i = 0; i < t->count; i++) {
      const field *f = &fields[t->first + i];
      add(to, i ? ", " : "{ ");
      add_key_name(to, f->name);
      add(to, " = ");
      toml_inline(to, ritual_memory + v + f->at, &types[f->type], &here, level);
    }
    add(to, " }");
  }
}

static void toml_section(text *to, ptr v, const type *t, const path *where, const around *outer, int level) {
  check_depth(++level);
  not_around(v, outer);
  around here = {v, outer};
  for (int sections = 0; sections < 2; sections++) { // these come last
    for (uint32_t i = 0; i < t->count; i++) {
      const field *f = &fields[t->first + i];
      const type *is = &types[f->type];
      const uint8_t *at = ritual_memory + v + f->at;
      int many = is->kind == T_LIST && types[is->elem].kind == T_ARCHETYPE && load32(get(at)) > 0;
      if ((many || is->kind == T_ARCHETYPE) != sections) continue;
      if (!sections) {
        add_key_name(to, f->name);
        add(to, " = ");
        toml_inline(to, at, is, &here, level);
        add(to, "\n");
        continue;
      }
      path inner = {where, f->name};
      uint32_t n = many ? load32(get(at)) : 1;
      for (uint32_t k = 0; k < n; k++) {
        ptr one = many ? load32(load32(get(at) + 8) + k * is->each) : get(at);
        not_around(one, &here);
        if (to->count > 0) add(to, "\n");
        add(to, many ? "[[" : "[");
        add_path(to, &inner);
        add(to, many ? "]]\n" : "]\n");
        toml_section(to, one, many ? &types[is->elem] : is, &inner, &here, level);
      }
    }
  }
}

ptr ritual_env_to_toml(ptr at, uint32_t id, uint32_t unused) {
  look_in(at, texts[id]);
  text to = {0};
  toml_section(&to, load32(at), &types[texts[id]], NULL, NULL, 0);
  return finish(&to);
}

// ---- From JSON ----
//
// First everything is checked, and the end of each {} and [] noted. Then values can be
// read in the order of the fields, and what nobody wants can be skipped at once.

typedef struct { size_t from, to; } span;

static struct {
  const uint16_t *s;
  size_t n, i;
  span *spans;
  size_t count, room;
  int with_nan; // -nan is a number too; TOML needs that
  text why;
} in;

static void skip_space(void) {
  while (in.i < in.n && (in.s[in.i] == ' ' || in.s[in.i] == '\t' || in.s[in.i] == '\n' || in.s[in.i] == '\r')) in.i++;
}

static uint32_t peek(void) { return in.i < in.n ? in.s[in.i] : 0x10000; } // that is no unit

static int digits(void) {
  size_t from = in.i;
  while (peek() >= '0' && peek() <= '9') in.i++;
  return in.i > from;
}

static int hex(uint32_t c) { return c >= '0' && c <= '9' ? c - '0' : c >= 'a' && c <= 'f' ? c - 'a' + 10 : c >= 'A' && c <= 'F' ? c - 'A' + 10 : -1; }

static int check_string(void) {
  if (peek() != '"') return 0;
  for (in.i++; peek() != '"'; in.i++) {
    if (peek() < ' ' || peek() == 0x10000) return 0;
    if (peek() != '\\') continue;
    in.i++;
    if (peek() == 'u') {
      for (int k = 0; k < 4; k++)
        if (in.i++, peek() == 0x10000 || hex(peek()) < 0) return 0;
    } else if (peek() == 0 || peek() > 127 || !strchr("\"\\/bfnrt", peek())) {
      return 0;
    }
  }
  in.i++;
  return 1;
}

static int check_json(int level) {
  skip_space();
  uint32_t c = peek();
  if (c == '{' || c == '[') {
    if (level >= DEEPEST) return 0;
    if (in.count == in.room) {
      in.room = in.room ? 2 * in.room : 64;
      in.spans = or_end(realloc(in.spans, in.room * sizeof *in.spans));
    }
    size_t mine = in.count++;
    in.spans[mine].from = in.i++;
    uint32_t last = c == '{' ? '}' : ']';
    skip_space();
    if (peek() != last) {
      for (;;) {
        if (c == '{') {
          skip_space();
          if (!check_string()) return 0;
          skip_space();
          if (peek() != ':') return 0;
          in.i++;
        }
        if (!check_json(level + 1)) return 0;
        skip_space();
        if (peek() == last) break;
        if (peek() != ',') return 0;
        in.i++;
      }
    }
    in.spans[mine].to = ++in.i;
    return 1;
  }
  if (c == '"') return check_string();
  if (c == '-' || (c >= '0' && c <= '9')) {
    if (c == '-') in.i++;
    if (in.with_nan && peek() == 'n') {
      in.i += 3;
      return 1;
    }
    if (peek() == '0') in.i++;
    else if (!digits()) return 0;
    if (peek() == '.') {
      in.i++;
      if (!digits()) return 0;
    }
    if (peek() == 'e' || peek() == 'E') {
      in.i++;
      if (peek() == '+' || peek() == '-') in.i++;
      if (!digits()) return 0;
    }
    return 1;
  }
  const char *word = c == 't' ? "true" : c == 'f' ? "false" : c == 'n' ? "null" : NULL;
  if (word == NULL) return 0;
  for (; *word; word++, in.i++)
    if (peek() != (uint32_t)*word) return 0;
  return 1;
}

// skip_value goes behind a value; everything is known to be right from here on.
static void skip_value(void) {
  uint32_t c = peek();
  if (c == '{' || c == '[') {
    size_t a = 0, b = in.count;
    while (b - a > 1) {
      size_t m = (a + b) / 2;
      if (in.spans[m].from <= in.i) a = m;
      else b = m;
    }
    in.i = in.spans[a].to;
  } else if (c == '"') {
    for (in.i++; peek() != '"'; in.i++)
      if (peek() == '\\') in.i++;
    in.i++;
  } else {
    while (peek() != 0x10000 && (peek() == '-' || peek() == '+' || peek() == '.' || (peek() < 128 && isalnum(peek())))) in.i++;
  }
}

static uint32_t escaped(void) { // four digits
  uint32_t c = 0;
  for (int k = 0; k < 4; k++) c = c << 4 | hex(in.s[in.i++]);
  return c;
}

// next_in_string gives one character, or -1 at the end.
static int32_t next_in_string(void) {
  uint32_t c = in.s[in.i];
  if (c == '"') {
    in.i++;
    return -1;
  }
  if (c != '\\') return code_at(in.s, in.n, &in.i);
  c = in.s[in.i + 1];
  in.i += 2;
  switch (c) {
  case 'b': return '\b';
  case 'f': return '\f';
  case 'n': return '\n';
  case 'r': return '\r';
  case 't': return '\t';
  case 'u': break;
  default: return c;
  }
  c = escaped();
  if (c < 0xd800 || c >= 0xe000) return c;
  if (c < 0xdc00 && in.i + 6 <= in.n && in.s[in.i] == '\\' && in.s[in.i + 1] == 'u') {
    size_t here = in.i;
    in.i += 2;
    uint32_t low = escaped();
    if (low >= 0xdc00 && low < 0xe000) return 0x10000 + ((c - 0xd800) << 10) + (low - 0xdc00);
    in.i = here;
  }
  return 0xfffd;
}

// string_is compares a string with a name, and goes behind the string.
static int string_is(const char *name) {
  size_t from = in.i;
  in.i++;
  for (;;) {
    int32_t c = next_in_string();
    if (c < 0) {
      if (*name == 0) return 1;
      break;
    }
    if (*name == 0 || next_code(&name) != (uint32_t)c) break;
  }
  in.i = from;
  skip_value();
  return 0;
}

static void add_where(const path *p) {
  if (p == NULL) return;
  add_where(p->outer);
  if (p->name == NULL) {
    char out[16];
    snprintf(out, sizeof out, "[%u]", p->index);
    add(&in.why, out);
  } else {
    if (p->outer) add(&in.why, ".");
    add(&in.why, p->name);
  }
}

static int wrong_more(const char *a, const char *b, const char *c) {
  add(&in.why, a);
  add(&in.why, b);
  add(&in.why, c);
  return 0;
}

static int wrong(const path *where, const char *a, const char *b, const char *c) {
  in.why.count = 0;
  add_where(where);
  if (where) add(&in.why, ": ");
  return wrong_more(a, b, c);
}

static int not_a_glyph(const type *t) {
  wrong_more("expected one of the ", t->name, " values (");
  for (uint32_t i = 0; i < t->count; i++) {
    if (i) add(&in.why, ", ");
    add(&in.why, names[t->first + i]);
  }
  add(&in.why, ")");
  return 0;
}

static int unexpected(const type *t, const path *where) {
  uint32_t c = peek();
  const char *got = c == 'n' ? ", got null" : c == 't' || c == 'f' ? ", got a thuth" : c == '"' ? ", got words" : c == '[' ? ", got an array" : c == '{' ? ", got an archetype" : ", got a number";
  return wrong(where, "expected ", t->shown, got);
}

// fit rounds a number to what its kind can hold, or says why that cannot be.
static const char *fit(double *x, int kind) {
  double v = *x;
  int is_whole = v == trunc(v);
  if (kind == T_INT && !(is_whole && v >= INT32_MIN && v <= INT32_MAX)) return "expected an int (-2147483648 to 2147483647)";
  if (kind == T_BYTE && !(is_whole && v >= 0 && v <= 255)) return "expected a byte (0 to 255)";
  if (kind == T_TINY && !(is_whole && v >= -128 && v <= 127)) return "expected a tiny (-128 to 127)";
  if (kind == T_FLOAT) *x = (float)v;
  if (kind == T_HALF) *x = from_half(to_half(v));
  if (kind == T_INT || kind == T_BYTE || kind == T_TINY) *x = v + 0.0; // no -0
  return NULL;
}

static int read_number(double *x, int kind, const path *where) {
  char small[64], *s = small;
  size_t from = in.i;
  skip_value();
  size_t n = in.i - from;
  if (n >= sizeof small) s = or_end(malloc(n + 1));
  for (size_t i = 0; i < n; i++) s[i] = in.s[from + i];
  s[n] = 0;
  *x = strcmp(s, "-nan") == 0 ? NAN : read_decimal(s);
  if (s != small) free(s);
  const char *problem = fit(x, kind);
  return problem ? wrong(where, problem, "", "") : 1;
}

static int is_number_here(void) { return peek() == '-' || (peek() >= '0' && peek() <= '9'); }

typedef struct { uint8_t *bytes; size_t size, room; } bytes;

static uint8_t *more_bytes(bytes *b, size_t n) {
  if (b->size + n > b->room) {
    b->room = 2 * (b->size + n) + 64;
    b->bytes = or_end(realloc(b->bytes, b->room));
  }
  b->size += n;
  return b->bytes + b->size - n;
}

static void put_small(bytes *to, double x, int base) {
  float f = x;
  int32_t n;
  uint16_t h;
  switch (base) {
  case T_FLOAT:
    memcpy(more_bytes(to, 4), &f, 4);
    return;
  case T_HALF:
    h = to_half(x);
    memcpy(more_bytes(to, 2), &h, 2);
    return;
  case T_INT:
    n = x;
    memcpy(more_bytes(to, 4), &n, 4);
    return;
  }
  *more_bytes(to, 1) = (int32_t)x;
}

// into_list goes to the first element behind [, or returns 0 if there is none.
static int into_list(void) {
  in.i++;
  skip_space();
  return peek() != ']' ? 1 : (in.i++, 0);
}

// after_item goes to the next element, or returns 0 behind the end.
static int after_item(void) {
  skip_space();
  int is_more = in.s[in.i++] == ',';
  skip_space();
  return is_more;
}

// How deep a type that is a row of t is called, for messages: float[,] for float[,,].
static int unexpected_row(const type *t, int rank, const path *where) {
  char name[64];
  snprintf(name, sizeof name, "%s", t->shown);
  char *open = strchr(name, '[');
  if (open == NULL) return unexpected(&(type){.shown = "float[]"}, where); // of a float4x4
  memset(open + 1, ',', rank - 1);
  strcpy(open + rank, "]");
  return unexpected(&(type){.shown = name}, where);
}

// read_rows reads a packed list, or one with more directions, and how long each is.
static int read_rows(bytes *to, const type *t, int rank, uint32_t *sizes, const path *where, int level) {
  if (level > 1000) return wrong(NULL, "this is nested too deeply", "", "");
  memset(sizes, 0, rank * sizeof *sizes);
  if (peek() != '[') return unexpected_row(t, rank, where);
  int fits = 1;
  uint32_t n = 0;
  for (int go = into_list(); go; go = after_item(), n++) {
    path here = {where, NULL, n};
    if (rank == 1) {
      static const char *const numbers[] = {[T_FLOAT] = "float", [T_HALF] = "half", [T_INT] = "int", [T_BYTE] = "byte", [T_TINY] = "tiny"};
      double x;
      if (level + 1 > 1000) return wrong(NULL, "this is nested too deeply", "", "");
      if (!is_number_here()) return unexpected(&(type){.shown = numbers[t->base]}, &here);
      if (!read_number(&x, t->base, &here)) return 0;
      put_small(to, x, t->base);
      continue;
    }
    uint32_t inner[16];
    if (!read_rows(to, t, rank - 1, inner, &here, level + 1)) return 0;
    if (n == 0) memcpy(sizes + 1, inner, (rank - 1) * sizeof *inner);
    else if (memcmp(sizes + 1, inner, (rank - 1) * sizeof *inner) != 0) fits = 0;
  }
  sizes[0] = n;
  return fits ? 1 : wrong(where, "all rows must be as long as the first", "", "");
}

static void put_value(uint8_t *slot, uint64_t v) { memcpy(slot, &v, 8); }

// new_list makes a list of any kind from its elements.
static ptr new_list(const type *t, uint32_t count, const void *data, uint64_t size) {
  ptr list = room_for(t->head), to = room_for(size);
  store32(list, count);
  store32(list + 4, count);
  store32(list + 8, to);
  if (size) memcpy(ritual_memory + to, data, size);
  return list;
}

// new_archetype makes one with nothing in it but what a spirit has to know.
static ptr new_archetype(const type *t) {
  ptr made = room_for((uint64_t)t->size + t->before) + t->before;
  memset(ritual_memory + made - t->before, 0, t->size + t->before);
  for (uint32_t tag = 0; t->before && tag < sizeof kinds / sizeof *kinds - 1; tag++)
    if (&types[kinds[tag]] == t) store32(made - 8, tag + 1);
  return made;
}

// read_value puts a value of type t into a slot of 8 or 16 bytes. What can go wrong is
// in in.why, and the result is 0 then.
static int read_value(uint8_t *slot, const type *t, const path *where, int level) {
  if (level > 1000) return wrong(NULL, "this is nested too deeply", "", "");
  if (is_number_here() && t->kind >= T_NUMBER && t->kind <= T_TINY) {
    double x;
    if (!read_number(&x, t->kind, where)) return 0;
    memcpy(slot, &x, 8);
    return 1;
  }
  uint32_t c = peek();
  if (t->maybe) return unexpected(t, where);
  switch (t->kind) {
  case T_THUTH:
    if (c != 't' && c != 'f') break;
    skip_value();
    put_value(slot, c == 't');
    return 1;
  case T_WORDS: {
    if (c != '"') break;
    text s = {0};
    in.i++;
    for (int32_t x; (x = next_in_string()) >= 0;) add_code(&s, x);
    put_value(slot, finish(&s));
    return 1;
  }
  case T_GLYPH: {
    if (c != '"') break;
    for (uint32_t i = 0; i < t->count; i++) {
      size_t from = in.i;
      if (string_is(names[t->first + i])) {
        put_value(slot, i);
        return 1;
      }
      in.i = from;
    }
    wrong(where, "", "", "");
    return not_a_glyph(t);
  }
  case T_VEC: {
    if (c != '[') break;
    bytes b = {0};
    uint32_t n;
    int good = read_rows(&b, t, 1, &n, where, level);
    if (good && n != t->rank) {
      char out[80];
      snprintf(out, sizeof out, "a %s has %u numbers, got %u", t->name, t->rank, n);
      good = wrong(where, out, "", "");
    }
    if (good) {
      memset(slot, 0, t->rank > 2 ? 16 : 8);
      memcpy(slot, b.bytes, b.size);
    }
    free(b.bytes);
    return good;
  }
  case T_PACKED: {
    if (c != '[') break;
    bytes b = {0};
    uint32_t sizes[16];
    int good = read_rows(&b, t, t->rank, sizes, where, level);
    if (good && strcmp(t->name, "float4x4") == 0 && (sizes[0] != 4 || sizes[1] != 4)) good = wrong(where, "a float4x4 has 4 rows with 4 numbers each", "", "");
    if (good) {
      ptr list = new_list(t, b.size / t->each, b.bytes, b.size);
      if (t->rank > 1) memcpy(ritual_memory + list + 12, sizes, 4 * t->rank);
      put_value(slot, list);
    }
    free(b.bytes);
    return good;
  }
  case T_LIST: {
    if (c != '[') break;
    bytes b = {0};
    uint32_t n = 0;
    for (int go = into_list(); go; go = after_item(), n++) {
      path here = {where, NULL, n};
      uint8_t item[16];
      if (!read_value(item, &types[t->elem], &here, level + 1)) {
        free(b.bytes);
        return 0;
      }
      memcpy(more_bytes(&b, t->each), item, t->each);
    }
    put_value(slot, new_list(t, n, b.bytes, b.size));
    free(b.bytes);
    return 1;
  }
  case T_ARCHETYPE: {
    if (c != '{') break;
    size_t few[32], *at = t->count > 32 ? or_end(malloc(t->count * sizeof *at)) : few; // where the fields are
    memset(at, 0, t->count * sizeof *at);
    uint32_t next = 0; // most come in order
    for (int go = (in.i++, skip_space(), peek() != '}' ? 1 : (in.i++, 0)); go; go = after_item()) {
      size_t key = in.i;
      uint32_t found = t->count;
      for (uint32_t k = 0; k < t->count && found == t->count; k++) {
        uint32_t f = (next + k) % t->count;
        in.i = key;
        if (string_is(fields[t->first + f].name)) found = f;
      }
      if (t->count == 0) skip_value();
      skip_space();
      in.i++; // :
      skip_space();
      if (found < t->count) {
        at[found] = in.i; // the last one counts
        next = found + 1;
      }
      skip_value();
    }
    size_t behind = in.i;
    ptr made = new_archetype(t);
    int good = 1;
    for (uint32_t i = 0; good && i < t->count; i++) {
      const field *f = &fields[t->first + i];
      if (at[i] == 0) {
        good = wrong(where, "'", f->name, "' is missing");
        break;
      }
      path here = {where, f->name};
      in.i = at[i];
      good = read_value(ritual_memory + made + f->at, &types[f->type], &here, level + 1);
    }
    in.i = behind;
    if (at != few) free(at);
    put_value(slot, made);
    return good;
  }
  }
  return unexpected(t, where);
}

// falter tells the program that something went wrong. What it gets must be words.
static void falter(ptr why) {
  store32(WHY, why);
  store32(FAULT, 1);
}

// value_from gives the address of a value, because that need not fit into 32 bits. If the
// text is wrong it gives 0, and in.why says why.
static ptr value_from(const uint16_t *json, size_t n, const type *t, int with_nan) {
  in.s = json;
  in.n = n;
  in.i = in.count = 0;
  in.with_nan = with_nan;
  int good = check_json(0);
  if (good) {
    skip_space();
    good = in.i == in.n;
  }
  ptr out = 0;
  if (!good) {
    wrong(NULL, "this is not JSON", "", "");
  } else {
    in.i = 0;
    skip_space();
    out = room_for(16);
    good = read_value(ritual_memory + out, t, NULL, 0);
  }
  if (in.room > 1 << 16) {
    free(in.spans);
    in.spans = NULL;
    in.room = 0;
  }
  return good ? out : 0;
}

ptr ritual_env_parse_json(ptr words, uint32_t id) {
  ptr out = value_from(units_of(words), load32(words), &types[texts[id]], 0);
  if (out == 0) falter(finish(&in.why));
  return out;
}
