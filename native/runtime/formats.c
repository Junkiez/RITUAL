// CSV, and reading TOML. host/csv.go and host/toml.go do the same, in Go, with the same
// messages.

#include <setjmp.h>

// clean copies words without a mark at the start, and with U+FFFD for halves of pairs.
static text clean(ptr words) {
  text t = {0};
  add_words(&t, words);
  if (t.count > 0 && t.units[0] == 0xfeff) memmove(t.units, t.units + 1, 2 * --t.count);
  return t;
}

static int wrong_line(uint32_t line, const char *a, const char *b, const char *c) {
  char where[24];
  snprintf(where, sizeof where, "line %u", line);
  return wrong(NULL, where, "", "") | wrong_more(a, b, c);
}

// ---- To CSV ----

static void add_cell(text *to, uint32_t i, uint32_t count, const uint16_t *units, size_t n, const text *by) {
  if (i > 0) add_units(to, by->units, by->count);
  int quotes = count == 1 && n == 0;
  for (size_t k = 0; k < n && !quotes; k++) {
    uint16_t c = units[k];
    quotes = c == '"' || c == '\n' || c == '\r' || c == 0xfeff || ((k == 0 || k == n - 1) && (c == ' ' || c == '\t'));
    for (size_t b = 0; b < by->count; b++) quotes |= c == by->units[b];
  }
  if (!quotes) {
    add_units(to, units, n);
    return;
  }
  add_unit(to, '"');
  for (size_t k = 0; k < n; k++) {
    if (units[k] == '"') add_unit(to, '"');
    add_unit(to, units[k]);
  }
  add_unit(to, '"');
}

ptr ritual_env_to_csv(ptr at, uint32_t id, ptr separator) {
  look_in(at, texts[id]);
  const type *t = &types[texts[id]];
  text to = {0}, by = {0}, cell = {0};
  add_words(&by, separator);
  items rows = open_list(ritual_memory + at, t);
  const type *r = t->kind == T_LIST ? &types[t->elem] : t;
  int with_names = t->kind == T_LIST && !is_list(r);
  for (uint32_t i = 0; with_names && i < r->count; i++) {
    cell.count = 0;
    add(&cell, fields[r->first + i].name);
    add_cell(&to, i, r->count, cell.units, cell.count, &by);
  }
  if (with_names) add_unit(&to, '\n');
  // Any outer archetype would put quotes around words, and none puts none.
  for (uint32_t i = 0; i < rows.count; i++) {
    items cells = {0};
    if (!with_names) cells = rows.rank ? row(&rows, i) : open_list(element(&rows, i), r);
    uint32_t n = with_names ? r->count : cells.count;
    for (uint32_t k = 0; k < n; k++) {
      cell.count = 0;
      if (with_names) show(&cell, ritual_memory + get(element(&rows, i)) + fields[r->first + k].at, &types[fields[r->first + k].type], NULL, 0);
      else if (cells.rank) add_number(&cell, small_at(cells.data, cells.t->base, k), cells.t->base);
      else show(&cell, element(&cells, k), &types[cells.t->elem], NULL, 0);
      add_cell(&to, k, n, cell.units, cell.count, &by);
    }
    add_unit(&to, '\n');
  }
  free(by.units);
  free(cell.units);
  return finish(&to);
}

// ---- From CSV ----

typedef struct { size_t from, to; int quotes; } cell;
typedef struct { uint32_t line; size_t first, count; } csv_row;

static struct {
  text s;
  bytes cells, rows;
  text one; // the cell at hand
} csv;

// split_csv finds the rows and their cells.
static int split_csv(uint32_t by) {
  const uint16_t *s = csv.s.units;
  size_t n = csv.s.count, i = 0;
  uint32_t line = 1;
#define AT_NEWLINE() (i < n && s[i] == '\n' ? 1 : i + 1 < n && s[i] == '\r' && s[i + 1] == '\n' ? 2 : 0)
  while (i < n) {
    int end_of_line = AT_NEWLINE();
    if (end_of_line) { // an empty line
      i += end_of_line;
      line++;
      continue;
    }
    csv_row r = {line, csv.cells.size / sizeof(cell), 0};
    for (;;) {
      cell c = {i, i, 0};
      if (i < n && s[i] == '"') {
        c = (cell){i + 1, i + 1, 1};
        for (;; c.to++) {
          if (c.to >= n) return wrong_line(line, ": this quote is never closed", "", "");
          if (s[c.to] != '"') continue;
          if (c.to + 1 >= n || s[c.to + 1] != '"') break;
          c.to++;
        }
        for (size_t k = c.from; k < c.to; k++) line += s[k] == '\n';
        i = c.to + 1;
      } else {
        while (c.to < n && s[c.to] != by && s[c.to] != '\n' && s[c.to] != '"') c.to++;
        if (c.to < n && s[c.to] == '"') return wrong_line(line, ": a cell with quotes in it must be in quotes itself", "", "");
        if (c.to < n && s[c.to] == '\n' && c.to > i && s[c.to - 1] == '\r') c.to--;
        i = c.to;
      }
      memcpy(more_bytes(&csv.cells, sizeof c), &c, sizeof c);
      r.count++;
      if (i >= n) break;
      end_of_line = AT_NEWLINE();
      if (end_of_line) {
        i += end_of_line;
        line++;
        break;
      }
      if (s[i] != by) return wrong_line(line, ": expected the end of the cell after the quote", "", "");
      i++;
    }
    memcpy(more_bytes(&csv.rows, sizeof r), &r, sizeof r);
  }
  return 1;
}

static void take_cell(size_t i) {
  cell c = ((cell *)csv.cells.bytes)[i];
  csv.one.count = 0;
  for (size_t k = c.from; k < c.to; k++) {
    add_unit(&csv.one, csv.s.units[k]);
    if (c.quotes && csv.s.units[k] == '"') k++; // there are two
  }
}

static int is_ascii(const text *t, const char *s) {
  size_t n = strlen(s);
  if (t->count != n) return 0;
  for (size_t i = 0; i < n; i++)
    if (t->units[i] != (uint8_t)s[i]) return 0;
  return 1;
}

static int is_name(const text *t, const char *s) {
  for (size_t i = 0; i < t->count;)
    if (*s == 0 || next_code(&s) != code_at(t->units, t->count, &i)) return 0;
  return *s == 0;
}

// read_cell puts the cell at hand into a slot.
static int read_cell(uint8_t *slot, const type *t, uint32_t line, const char *name) {
  const text *c = &csv.one;
  char before[16] = ", ";
  if (t->kind == T_WORDS) {
    text copy = {0};
    add_units(&copy, c->units, c->count);
    put_value(slot, finish(&copy));
    return 1;
  }
  if (t->kind >= T_NUMBER && t->kind <= T_TINY) {
    int empty = 1;
    for (size_t i = 0; i < c->count; i++) empty &= is_space(c->units[i]);
    double x = number_of(c->units, c->count);
    if (empty || (isnan(x) && !is_ascii(c, "NaN"))) return wrong_line(line, before, name, ": expected number");
    const char *problem = fit(&x, t->kind);
    if (problem) {
      wrong_line(line, before, name, ": ");
      return wrong_more(problem, "", "");
    }
    memcpy(slot, &x, 8);
    return 1;
  }
  if (t->kind == T_THUTH) {
    int yes = is_ascii(c, "true") || is_ascii(c, "TRUE") || is_ascii(c, "True");
    if (!yes && !is_ascii(c, "false") && !is_ascii(c, "FALSE") && !is_ascii(c, "False")) return wrong_line(line, before, name, ": expected true or false");
    put_value(slot, yes);
    return 1;
  }
  for (uint32_t i = 0; i < t->count; i++) {
    if (is_name(c, names[t->first + i])) {
      put_value(slot, i);
      return 1;
    }
  }
  wrong_line(line, before, name, ": ");
  return not_a_glyph(t);
}

// read_cells makes a list of the cells in a row, of type t.
static int read_cells(uint8_t *slot, const type *t, const csv_row *r) {
  static const type small[] = {[T_FLOAT] = {T_FLOAT}, [T_HALF] = {T_HALF}, [T_INT] = {T_INT}, [T_BYTE] = {T_BYTE}, [T_TINY] = {T_TINY}};
  bytes b = {0};
  int good = 1;
  for (size_t i = 0; good && i < r->count; i++) {
    char name[32];
    uint8_t item[16];
    snprintf(name, sizeof name, "cell %zu", i + 1);
    take_cell(r->first + i);
    good = read_cell(item, t->kind == T_LIST ? &types[t->elem] : &small[t->base], r->line, name);
    if (good && t->kind == T_LIST) memcpy(more_bytes(&b, t->each), item, t->each);
    else if (good) put_small(&b, get_double(item), t->base);
  }
  if (good && t->kind == T_VEC) {
    if (r->count != t->rank) {
      char why[80];
      snprintf(why, sizeof why, "a %s has %u numbers, got %zu", t->name, t->rank, r->count);
      end(why);
    }
    memset(slot, 0, 16);
    memcpy(slot, b.bytes, b.size);
  } else if (good) {
    put_value(slot, new_list(t, r->count, b.bytes, b.size));
  }
  free(b.bytes);
  return good;
}

static int read_grid(uint8_t *slot, const type *t) {
  const csv_row *rows = (csv_row *)csv.rows.bytes;
  size_t n = csv.rows.size / sizeof *rows;
  bytes b = {0};
  int good = 1;
  for (size_t i = 0; good && i < n; i++) {
    for (size_t k = 0; good && k < rows[i].count; k++) {
      char name[32];
      double x;
      snprintf(name, sizeof name, "cell %zu", k + 1);
      take_cell(rows[i].first + k);
      good = read_cell((uint8_t *)&x, &(type){.kind = t->base}, rows[i].line, name);
      if (good) put_small(&b, x, t->base);
    }
  }
  for (size_t i = 1; good && i < n; i++)
    if (rows[i].count != rows[0].count) good = wrong(NULL, "all rows must be as long as the first", "", "");
  if (good && strcmp(t->name, "float4x4") == 0 && (n != 4 || rows[0].count != 4)) good = wrong(NULL, "a float4x4 has 4 rows with 4 numbers each", "", "");
  if (good) {
    uint32_t sizes[2] = {n, n ? rows[0].count : 0};
    ptr grid = new_list(t, b.size / t->each, b.bytes, b.size);
    memcpy(ritual_memory + grid + 12, sizes, 8);
    put_value(slot, grid);
  }
  free(b.bytes);
  return good;
}

// read_columns finds the column of each field in the first row.
static int read_columns(size_t *columns, const type *t, const csv_row *header) {
  for (uint32_t f = 0; f < t->count; f++) {
    const char *name = fields[t->first + f].name;
    int found = 0;
    for (size_t i = 0; header && i < header->count; i++) {
      take_cell(header->first + i);
      if (!is_name(&csv.one, name)) continue;
      if (found++) return wrong(NULL, "the column '", name, "' is there twice");
      columns[f] = i;
    }
    if (!found) return wrong(NULL, "the column '", name, "' is missing");
  }
  return 1;
}

static int read_csv(uint8_t *slot, const type *t) {
  if (t->kind == T_PACKED) return read_grid(slot, t);
  const csv_row *rows = (csv_row *)csv.rows.bytes;
  size_t n = csv.rows.size / sizeof *rows, width = 0, first = 0;
  const type *r = &types[t->elem];
  size_t *columns = NULL;
  int good = 1;
  if (!is_list(r)) {
    columns = or_end(malloc((r->count + 1) * sizeof *columns));
    good = read_columns(columns, r, n ? rows : NULL);
    width = n ? rows[0].count : 0;
    first = n ? 1 : 0;
  }
  bytes b = {0};
  for (size_t i = first; good && i < n; i++) {
    uint8_t item[16];
    if (columns == NULL) {
      good = read_cells(item, r, &rows[i]);
    } else if (rows[i].count != width) {
      char why[80];
      snprintf(why, sizeof why, ": expected %zu cells, got %zu", width, rows[i].count);
      good = wrong_line(rows[i].line, why, "", "");
    } else {
      ptr made = new_archetype(r);
      for (uint32_t f = 0; good && f < r->count; f++) {
        const field *is = &fields[r->first + f];
        take_cell(rows[i].first + columns[f]);
        good = read_cell(ritual_memory + made + is->at, &types[is->type], rows[i].line, is->name);
      }
      put_value(item, made);
    }
    if (good) memcpy(more_bytes(&b, t->each), item, t->each);
  }
  if (good) put_value(slot, new_list(t, n - first, b.bytes, b.size));
  free(b.bytes);
  free(columns);
  return good;
}

ptr ritual_env_parse_csv(ptr words, uint32_t id, ptr separator) {
  csv.s = clean(words);
  csv.cells.size = csv.rows.size = 0;
  ptr out = room_for(16);
  int good = split_csv(load32(separator) ? unit(separator, 0) : ',') && read_csv(ritual_memory + out, &types[texts[id]]);
  free(csv.s.units);
  free(csv.cells.bytes);
  free(csv.rows.bytes);
  csv.cells = csv.rows = (bytes){0};
  if (good) return out;
  falter(finish(&in.why));
  return 0;
}

// ---- From TOML ----
//
// Its rules about what may be added to which table need the whole text. So that becomes
// tables in C first, and then JSON, which values.c makes values of.

enum { L_TEXT, L_PLAIN, L_LIST, L_TABLE }; // L_PLAIN is a number or thuth, as JSON spells it
enum { BY_INNER = 1, BY_HEADER, BY_DOTS, BY_VALUE }; // how a table came to be; see host/toml.go

typedef struct { const uint16_t *units; size_t count; uint32_t hash; } name;

typedef struct node {
  int kind, origin;
  name text;
  struct entry *entries; // of a table or list; those of a list have no name
  size_t count, room;
} node;

typedef struct entry { name name; node *value; } entry;

typedef struct chunk { struct chunk *next; max_align_t data[]; } chunk;

static struct {
  const uint16_t *s;
  size_t n, i;
  chunk *chunks; // all that is made on the way goes at once
  size_t left;
  uint8_t *free;
  text out;
  jmp_buf stop;
} toml;

static void *keep(size_t size) {
  size = (size + 15) & ~(size_t)15;
  if (size > toml.left) {
    size_t room = size > 1 << 16 ? size : 1 << 16;
    chunk *c = or_end(malloc(sizeof *c + room));
    c->next = toml.chunks;
    toml.chunks = c;
    toml.free = (uint8_t *)c->data;
    toml.left = room;
  }
  void *out = toml.free;
  toml.free += size;
  toml.left -= size;
  return memset(out, 0, size);
}

static name keep_name(const uint16_t *units, size_t n) {
  name out = {.count = n, .hash = 2166136261u};
  out.units = memcpy(keep(2 * n + 2), units, 2 * n);
  for (size_t i = 0; i < n; i++) out.hash = (out.hash ^ units[i]) * 16777619u;
  return out;
}

static _Noreturn void toml_wrong(size_t at, const char *a, const name *b, const char *c) {
  uint32_t line = 1;
  for (size_t i = 0; i < at && i < toml.n; i++) line += toml.s[i] == '\n';
  wrong_line(line, ": ", a, "");
  if (b) add_units(&in.why, b->units, b->count);
  add(&in.why, c);
  longjmp(toml.stop, 1);
}

static uint32_t here(void) { return toml.i < toml.n ? toml.s[toml.i] : 0x10000; }

static int goes_on(const char *s) {
  for (size_t k = 0; s[k]; k++)
    if (toml.i + k >= toml.n || toml.s[toml.i + k] != (uint8_t)s[k]) return 0;
  return 1;
}

static void toml_space(void) {
  while (here() == ' ' || here() == '\t') toml.i++;
}

static void toml_comment(void) {
  if (here() == '#')
    while (toml.i < toml.n && here() != '\n') toml.i++;
}

static void toml_blank(void) {
  for (;;) {
    size_t from = toml.i;
    while (here() == ' ' || here() == '\t' || here() == '\n') toml.i++;
    toml_comment();
    if (toml.i == from) return;
  }
}

static node *new_node(int kind, int origin) {
  node *n = keep(sizeof *n);
  n->kind = kind;
  n->origin = origin;
  return n;
}

static void put_entry(node *in, name key, node *value) {
  if (in->count == in->room) {
    in->room = in->room ? 2 * in->room : 4;
    entry *e = keep(in->room * sizeof *e);
    if (in->count) memcpy(e, in->entries, in->count * sizeof *e);
    in->entries = e;
  }
  in->entries[in->count++] = (entry){key, value};
}

static node *find(const node *in, const name *key) {
  for (size_t i = 0; i < in->count; i++) {
    const name *k = &in->entries[i].name;
    if (k->hash == key->hash && k->count == key->count && memcmp(k->units, key->units, 2 * key->count) == 0) return in->entries[i].value;
  }
  return NULL;
}

// last_table gives the last one of a list that headers such as [[a]] have made, or NULL.
static node *last_table(const node *n) {
  if (n->kind != L_LIST || n->count == 0) return NULL;
  node *last = n->entries[n->count - 1].value;
  return last->kind == L_TABLE && last->origin == BY_HEADER ? last : NULL;
}

static name toml_text(void) {
  size_t from = toml.i;
  uint32_t q = here();
  int many = toml.i + 2 < toml.n && toml.s[toml.i + 1] == q && toml.s[toml.i + 2] == q;
  toml.i += many ? 3 : 1;
  if (many && here() == '\n') toml.i++;
  text *out = &toml.out;
  out->count = 0;
  for (;;) {
    while (toml.i < toml.n && here() != q && here() != '\n' && (here() != '\\' || q == '\'')) add_unit(out, toml.s[toml.i++]);
    size_t at = toml.i;
    if (toml.i >= toml.n || (here() == '\n' && !many)) toml_wrong(from, "this text is never closed", NULL, "");
    if (here() == '\n') {
      add_unit(out, '\n');
      toml.i++;
    } else if (here() == q) {
      int quotes = 0, most = many ? 5 : 1;
      while (quotes < most && here() == q) quotes++, toml.i++;
      int ends = !many || quotes >= 3;
      for (int k = ends ? (many ? 3 : 1) : 0; k < quotes; k++) add_unit(out, q);
      if (ends) return keep_name(out->units, out->count);
    } else { // a backslash
      toml.i++;
      if (many) {
        toml_space();
        if (here() == '\n') {
          while (here() == ' ' || here() == '\t' || here() == '\n') toml.i++;
          continue;
        }
        toml.i = at + 1;
      }
      uint32_t e = here();
      toml.i++;
      int size = e == 'x' ? 2 : e == 'u' ? 4 : e == 'U' ? 8 : 0;
      const char *known = e > 0 && e < 128 ? strchr("btnfre\"\\", e) : NULL;
      if (size) {
        uint32_t code = 0;
        for (int k = 0; k < size; k++, toml.i++) {
          int digit = here() == 0x10000 ? -1 : hex(here());
          if (digit < 0 || code > 0x10ffff) toml_wrong(at, "this escape is not a character", NULL, "");
          code = code << 4 | digit;
        }
        if (code > 0x10ffff || (code >= 0xd800 && code < 0xe000)) toml_wrong(at, "this escape is not a character", NULL, "");
        add_code(out, code);
      } else if (known) {
        add_unit(out, "\b\t\n\f\r\x1b\"\\"[known - "btnfre\"\\"]);
      } else {
        toml_wrong(at, "this escape is unknown", NULL, "");
      }
    }
  }
}

static int is_bare(uint32_t c) { return c < 128 && (isalnum(c) || c == '_' || c == '-'); }

// toml_names reads a name such as a.b."c d", and returns how many parts it has.
static size_t toml_names(name **out) {
  size_t count = 0, room = 4;
  name *all = keep(room * sizeof *all);
  for (;;) {
    toml_space();
    name one;
    if (here() == '"' || here() == '\'') {
      if (goes_on("\"\"\"") || goes_on("'''")) toml_wrong(toml.i, "expected a name", NULL, "");
      one = toml_text();
    } else {
      size_t from = toml.i;
      while (is_bare(here())) toml.i++;
      if (toml.i == from) toml_wrong(toml.i, "expected a name", NULL, "");
      one = keep_name(toml.s + from, toml.i - from);
    }
    if (count == room) {
      name *more = keep(2 * room * sizeof *more);
      memcpy(more, all, count * sizeof *all);
      all = more;
      room *= 2;
    }
    all[count++] = one;
    if (count > 1000) toml_wrong(toml.i, "this is nested too deeply", NULL, "");
    toml_space();
    if (here() != '.') break;
    toml.i++;
  }
  *out = all;
  return count;
}

// inside finds or makes the table that holds the last of the names.
static node *inside(node *t, const name *path, size_t count, int dotted, size_t at) {
  for (size_t i = 0; i + 1 < count; i++) {
    node *next = find(t, &path[i]), *last;
    if (next == NULL) {
      next = new_node(L_TABLE, dotted ? BY_DOTS : BY_INNER);
      put_entry(t, path[i], next);
    } else if (!dotted && (last = last_table(next)) != NULL) {
      next = last;
    } else if (next->kind != L_TABLE || next->origin == BY_VALUE || (dotted && next->origin != BY_DOTS)) {
      toml_wrong(at, "nothing can be added to '", &path[i], "' here");
    }
    t = next;
  }
  return t;
}

static node *toml_value(size_t depth);

static void toml_pair(node *t, size_t depth) {
  size_t at = toml.i;
  name *path;
  size_t count = toml_names(&path);
  if (here() != '=') toml_wrong(toml.i, "expected = after the name", NULL, "");
  toml.i++;
  toml_space();
  node *v = toml_value(depth + count);
  t = inside(t, path, count, 1, at);
  if (find(t, &path[count - 1])) toml_wrong(at, "'", &path[count - 1], "' is there twice");
  put_entry(t, path[count - 1], v);
}

// matches compares what follows with a pattern, in which 0 stands for any digit, and
// returns how long it is, or 0.
static size_t matches(size_t i, const char *pattern) {
  size_t k = 0;
  for (; pattern[k]; k++) {
    uint32_t c = i + k < toml.n ? toml.s[i + k] : 0x10000;
    if (pattern[k] == '0' ? c < '0' || c > '9' : c != (uint8_t)pattern[k]) return 0;
  }
  return k;
}

static int two(size_t i) { return (toml.s[i] - '0') * 10 + toml.s[i + 1] - '0'; }

// clock_at returns how long a time such as 07:32 or 07:32:00.5 is, or 0.
static size_t clock_at(size_t i) {
  if (!matches(i, "00:00") || two(i) > 23 || two(i + 3) > 59) return 0;
  size_t n = 5;
  if (matches(i + n, ":00") && two(i + n + 1) <= 60) {
    n += 3;
    if (matches(i + n, ".0"))
      for (n += 2; matches(i + n, "0");) n++;
  }
  return n;
}

static size_t date_at(size_t i) {
  if (!matches(i, "0000-00-00") || two(i + 5) < 1 || two(i + 5) > 12 || two(i + 8) < 1 || two(i + 8) > 31) return 0;
  uint32_t c = i + 10 < toml.n ? toml.s[i + 10] : 0;
  size_t n = c == 'T' || c == 't' || c == ' ' ? clock_at(i + 11) : 0;
  if (n == 0) return 10;
  n += 11;
  c = i + n < toml.n ? toml.s[i + n] : 0;
  if (c == 'Z' || c == 'z') return n + 1;
  if ((c == '+' || c == '-') && matches(i + n + 1, "00:00") && two(i + n + 1) <= 23 && two(i + n + 4) <= 59) return n + 6;
  return n;
}

// digits_of goes over digits of a base, with _ only between two of them.
static const char *digits_of(const char *s, int base) {
  for (const char *from = s;; s++) {
    if (*s == '_' && s > from) s++;
    int digit = *s && (uint8_t)*s < 128 ? hex((uint8_t)*s) : -1;
    if (digit < 0 || digit >= base) return s > from && s[-1] == '_' ? NULL : s > from ? s : NULL;
  }
}

static int is_toml_number(const char *s) {
  int base = s[0] != '0' ? 0 : s[1] == 'x' ? 16 : s[1] == 'o' ? 8 : s[1] == 'b' ? 2 : 0;
  if (base) return (s = digits_of(s + 2, base)) != NULL && *s == 0;
  if (*s == '+' || *s == '-') s++;
  if (*s == '0') s++;
  else if ((s = digits_of(s, 10)) == NULL) return 0;
  if (*s == '.' && (s = digits_of(s + 1, 10)) == NULL) return 0;
  if (*s == 'e' || *s == 'E') {
    s++;
    if (*s == '+' || *s == '-') s++;
    if ((s = digits_of(s, 10)) == NULL) return 0;
  }
  return *s == 0;
}

static node *plain(const char *json) {
  uint16_t units[64];
  size_t n = 0;
  for (; json[n]; n++) units[n] = json[n];
  node *out = new_node(L_PLAIN, 0);
  out->text = keep_name(units, n);
  return out;
}

static node *toml_word(void) {
  size_t at = toml.i;
  while (is_bare(here()) || here() == '+' || here() == '.') toml.i++;
  size_t n = toml.i - at, m = 0;
  char *word = keep(n + 1);
  for (size_t k = 0; k < n; k++) word[k] = toml.s[at + k];
  if (strcmp(word, "true") == 0 || strcmp(word, "false") == 0) return plain(word);
  if (strcmp(word, "inf") == 0 || strcmp(word, "+inf") == 0) return plain("1e999");
  if (strcmp(word, "-inf") == 0) return plain("-1e999");
  if (strcmp(word, "nan") == 0 || strcmp(word, "+nan") == 0 || strcmp(word, "-nan") == 0) return plain("-nan"); // JSON has none, but read_number knows it
  if (!is_toml_number(word)) toml_wrong(at, "this is not a value", NULL, "");
  for (size_t k = 0; k <= n; k++)
    if (word[k] != '_') word[m++] = word[k];
  double x = word[0] == '0' && (word[1] == 'x' || word[1] == 'o' || word[1] == 'b') ? whole(word + 2, word[1] == 'x' ? 4 : word[1] == 'o' ? 3 : 1) : read_decimal(word);
  char out[64];
  if (isinf(x)) return plain(x > 0 ? "1e999" : "-1e999");
  if (x == 0) return plain(signbit(x) ? "-0" : "0");
  write_number(out, x);
  return plain(out);
}

static node *toml_value(size_t depth) {
  if (depth > 1000) toml_wrong(toml.i, "this is nested too deeply", NULL, "");
  uint32_t c = here();
  if (c == '"' || c == '\'') {
    node *out = new_node(L_TEXT, 0);
    out->text = toml_text();
    return out;
  }
  if (c == '[' || c == '{') {
    node *out = new_node(c == '[' ? L_LIST : L_TABLE, BY_VALUE);
    uint32_t last = c == '[' ? ']' : '}';
    toml.i++;
    for (;;) {
      toml_blank();
      if (here() == last) break;
      if (c == '[') put_entry(out, (name){0}, toml_value(depth + 1));
      else toml_pair(out, depth);
      toml_blank();
      if (here() == last) break;
      if (here() != ',') toml_wrong(toml.i, c == '[' ? "expected , or ]" : "expected , or }", NULL, "");
      toml.i++;
    }
    toml.i++;
    return out;
  }
  size_t n = date_at(toml.i);
  if (n == 0) n = clock_at(toml.i);
  if (n == 0) return toml_word();
  node *out = new_node(L_TEXT, 0);
  out->text = keep_name(toml.s + toml.i, n);
  toml.i += n;
  return out;
}

static node *toml_document(void) {
  for (size_t i = 0; i < toml.n; i++)
    if ((toml.s[i] < ' ' && toml.s[i] != '\t' && toml.s[i] != '\n') || toml.s[i] == 127) toml_wrong(i, "a control character is not allowed here", NULL, "");
  node *root = new_node(L_TABLE, BY_HEADER), *now = root;
  for (;;) {
    toml_blank();
    if (toml.i >= toml.n) return root;
    if (here() == '[') {
      size_t at = toml.i;
      int many = goes_on("[[");
      toml.i += many ? 2 : 1;
      name *path;
      size_t count = toml_names(&path);
      if (!goes_on(many ? "]]" : "]")) toml_wrong(toml.i, many ? "expected ]] after the name" : "expected ] after the name", NULL, "");
      toml.i += many ? 2 : 1;
      node *t = inside(root, path, count, 0, at), *old = find(t, &path[count - 1]);
      if (old == NULL || (many && last_table(old))) {
        now = new_node(L_TABLE, BY_HEADER);
        if (old == NULL) {
          old = many ? new_node(L_LIST, 0) : now;
          put_entry(t, path[count - 1], old);
        }
        if (many) put_entry(old, (name){0}, now);
      } else if (!many && old->kind == L_TABLE && old->origin == BY_INNER) {
        now = old;
        now->origin = BY_HEADER;
      } else {
        toml_wrong(at, "'", &path[count - 1], "' is there twice");
      }
    } else {
      toml_pair(now, 0);
    }
    toml_space();
    toml_comment();
    if (toml.i < toml.n && here() != '\n') toml_wrong(toml.i, "expected the end of the line", NULL, "");
  }
}

static void as_json(text *to, const node *n) {
  if (n->kind == L_TEXT) {
    add_quoted(to, n->text.units, n->text.count, 0);
  } else if (n->kind == L_PLAIN) {
    add_units(to, n->text.units, n->text.count);
  } else {
    add_unit(to, n->kind == L_LIST ? '[' : '{');
    for (size_t i = 0; i < n->count; i++) {
      if (i > 0) add_unit(to, ',');
      if (n->kind == L_TABLE) {
        add_quoted(to, n->entries[i].name.units, n->entries[i].name.count, 0);
        add_unit(to, ':');
      }
      as_json(to, n->entries[i].value);
    }
    add_unit(to, n->kind == L_LIST ? ']' : '}');
  }
}

ptr ritual_env_parse_toml(ptr words, uint32_t id, uint32_t unused) {
  static text s, json; // not local, because of longjmp
  s = clean(words);
  size_t n = 0;
  for (size_t i = 0; i < s.count; i++)
    if (s.units[i] != '\r' || i + 1 == s.count || s.units[i + 1] != '\n') s.units[n++] = s.units[i];
  toml.s = s.units;
  toml.n = n;
  toml.i = 0;
  json.count = 0;
  ptr out = 0;
  if (setjmp(toml.stop) == 0) {
    as_json(&json, toml_document());
    out = value_from(json.units, json.count, &types[texts[id]], 1);
  }
  while (toml.chunks) {
    chunk *next = toml.chunks->next;
    free(toml.chunks);
    toml.chunks = next;
  }
  toml.left = 0;
  free(s.units);
  free(json.units);
  free(toml.out.units);
  s = json = toml.out = (text){0};
  if (out == 0) falter(finish(&in.why));
  return out;
}
