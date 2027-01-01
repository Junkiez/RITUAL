// Visions: behold, and pictures in files. PNG, JPEG and GIF can be read, and the first two
// be written. See also host/pictures.go and realm/files.go.

typedef struct { uint32_t wide, high; uint8_t *rgba; } picture; // alpha is not multiplied in

static const char damaged[] = "this picture is damaged";

static uint32_t crc_of(const uint8_t *b, size_t n) {
  static uint32_t table[256];
  if (table[1] == 0)
    for (uint32_t i = 0; i < 256; i++) {
      uint32_t c = i;
      for (int k = 0; k < 8; k++) c = c & 1 ? 0xedb88320u ^ c >> 1 : c >> 1;
      table[i] = c;
    }
  uint32_t c = ~0u;
  for (size_t i = 0; i < n; i++) c = table[(c ^ b[i]) & 255] ^ c >> 8;
  return ~c;
}

static uint32_t adler_of(const uint8_t *b, size_t n) {
  uint32_t x = 1, y = 0;
  while (n > 0) {
    size_t part = n < 5552 ? n : 5552;
    n -= part;
    for (; part > 0; part--) x += *b++, y += x;
    x %= 65521, y %= 65521;
  }
  return y << 16 | x;
}

static uint32_t big32(const uint8_t *b) { return (uint32_t)b[0] << 24 | b[1] << 16 | b[2] << 8 | b[3]; }
static uint32_t big16(const uint8_t *b) { return b[0] << 8 | b[1]; }

static void add_big32(bytes *to, uint32_t v) {
  uint8_t *b = more_bytes(to, 4);
  for (int i = 0; i < 4; i++) b[i] = v >> (24 - 8 * i);
}

// ---- Deflate ----

// Bits come from the lowest of a byte on. What is missing at the end is 0, and counted.
typedef struct { const uint8_t *b; size_t n, i; uint64_t bits; int have, missing; } bit_reader;

static uint32_t peek_bits(bit_reader *r, int n) {
  while (r->have < n) {
    if (r->i < r->n) r->bits |= (uint64_t)r->b[r->i++] << r->have;
    else r->missing += 8;
    r->have += 8;
  }
  return r->bits & ((1u << n) - 1);
}

static void drop_bits(bit_reader *r, int n) {
  r->bits >>= n;
  r->have -= n;
}

static uint32_t take_bits(bit_reader *r, int n) {
  uint32_t v = peek_bits(r, n);
  drop_bits(r, n);
  return v;
}

static int is_past(const bit_reader *r) { return r->missing > r->have; } // it has used bits that are not there

typedef struct { uint16_t to[1 << 15]; } codes; // for the next 15 bits: the symbol, and the length in the lowest 4

static uint32_t turned(uint32_t code, int n) {
  uint32_t out = 0;
  for (int i = 0; i < n; i++) out = out << 1 | (code >> i & 1);
  return out;
}

static int make_codes(codes *c, const uint8_t *lengths, int n) {
  int count[16] = {0};
  uint32_t next[16] = {0}, code = 0;
  for (int i = 0; i < n; i++) count[lengths[i]]++;
  count[0] = 0;
  for (int k = 1; k < 16; k++) {
    next[k] = code = (code + count[k - 1]) << 1;
    if (code + count[k] > 1u << k) return 0;
  }
  memset(c, 0, sizeof *c);
  for (int i = 0; i < n; i++) {
    int k = lengths[i];
    if (k == 0) continue;
    for (uint32_t at = turned(next[k]++, k); at < 1 << 15; at += 1u << k) c->to[at] = i << 4 | k;
  }
  return 1;
}

static int symbol(bit_reader *r, const codes *c) {
  uint16_t e = c->to[peek_bits(r, 15)];
  drop_bits(r, e & 15);
  return e ? e >> 4 : -1;
}

static const uint16_t length_from[] = {3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258};
static const uint8_t length_more[] = {0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0};
static const uint16_t back_from[] = {1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577};

// inflate unpacks zlib data that has to be exactly size bytes, or more, which do not matter.
static int inflate(const uint8_t *b, size_t n, uint8_t *out, size_t size) {
  if (n < 6 || (b[0] & 15) != 8 || b[0] >> 4 > 7 || big16(b) % 31 != 0 || b[1] & 32) return 0;
  bit_reader r = {b, n, 2};
  size_t at = 0;
  codes *all = or_end(malloc(2 * sizeof *all)), *backs_at = all + 1;
  int good = 1, last = 0;
  while (good && !last && at < size) {
    last = take_bits(&r, 1);
    int kind = take_bits(&r, 2);
    if (kind == 0) {
      drop_bits(&r, r.have & 7);
      uint32_t count = take_bits(&r, 16);
      good = count == (take_bits(&r, 16) ^ 0xffff) && !is_past(&r);
      while (good && count > 0 && at < size) {
        out[at++] = take_bits(&r, 8);
        count--;
        good = !is_past(&r);
      }
      continue;
    }
    uint8_t lengths[320] = {0};
    if (kind == 1) {
      for (int i = 0; i < 288; i++) lengths[i] = i < 144 ? 8 : i < 256 ? 9 : i < 280 ? 7 : 8;
      memset(lengths + 288, 5, 30);
      make_codes(all, lengths, 288);
      make_codes(backs_at, lengths + 288, 30);
    } else if (kind == 2) {
      int literals = take_bits(&r, 5) + 257, backs = take_bits(&r, 5) + 1, count = take_bits(&r, 4) + 4;
      static const uint8_t order[] = {16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15};
      for (int i = 0; i < count; i++) lengths[order[i]] = take_bits(&r, 3);
      good = make_codes(all, lengths, 19) && literals <= 286;
      memset(lengths, 0, sizeof lengths);
      for (int i = 0; good && i < literals + backs;) {
        int s = symbol(&r, all);
        if (s < 16) {
          good = s >= 0;
          if (good) lengths[i++] = s;
          continue;
        }
        int value = s == 16 ? (i > 0 ? lengths[i - 1] : -1) : 0, times = s == 16 ? 3 + take_bits(&r, 2) : s == 17 ? 3 + take_bits(&r, 3) : 11 + take_bits(&r, 7);
        good = value >= 0 && i + times <= literals + backs && !is_past(&r);
        while (good && times-- > 0) lengths[i++] = value;
      }
      uint8_t backward[32];
      memcpy(backward, lengths + literals, 32);
      good = good && make_codes(all, lengths, literals) && make_codes(backs_at, backward, backs);
    } else {
      good = 0;
    }
    while (good) {
      int s = symbol(&r, all);
      if (s < 0 || s > 285 || is_past(&r)) {
        good = 0;
      } else if (s < 256) {
        if (at < size) out[at++] = s;
      } else if (s == 256) {
        break;
      } else {
        size_t length = length_from[s - 257] + take_bits(&r, length_more[s - 257]);
        int d = symbol(&r, backs_at);
        size_t back = d < 0 || d > 29 ? SIZE_MAX : back_from[d] + take_bits(&r, d < 2 ? 0 : d / 2 - 1);
        good = back <= at;
        for (; good && length > 0 && at < size; length--, at++) out[at] = out[at - back];
      }
    }
  }
  free(all);
  if (!good || at < size || is_past(&r)) return 0;
  if (!last) return 1;
  drop_bits(&r, r.have & 7);
  uint32_t sum = 0;
  for (int i = 0; i < 4; i++) sum = sum << 8 | take_bits(&r, 8);
  return !is_past(&r) && sum == adler_of(out, size);
}

typedef struct { bytes out; uint64_t bits; int have; } bit_writer;

static void put_bits(bit_writer *w, uint32_t v, int n) {
  w->bits |= (uint64_t)v << w->have;
  for (w->have += n; w->have >= 8; w->have -= 8, w->bits >>= 8) *more_bytes(&w->out, 1) = w->bits;
}

static void put_literal(bit_writer *w, int s) {
  if (s < 144) put_bits(w, turned(0x30 + s, 8), 8);
  else if (s < 256) put_bits(w, turned(0x190 + s - 144, 9), 9);
  else if (s < 280) put_bits(w, turned(s - 256, 7), 7);
  else put_bits(w, turned(0xc0 + s - 280, 8), 8);
}

// deflate packs data for zlib, with the codes that everybody knows.
static bytes deflate(const uint8_t *b, size_t n) {
  enum { WINDOW = 32768, HASHES = 1 << 15, LONGEST = 258, TRIES = 24 };
  bit_writer w = {0};
  put_bits(&w, 0x0178, 16);
  put_bits(&w, 1 | 1 << 1, 3);
  int64_t *first = or_end(malloc((HASHES + WINDOW) * sizeof *first)), *before = first + HASHES;
  for (int i = 0; i < HASHES + WINDOW; i++) first[i] = -1;
#define HASH(i) (((uint32_t)b[i] << 16 | b[(i) + 1] << 8 | b[(i) + 2]) * 2654435761u >> 17)
#define NOTE(i) do { if ((i) + 2 < n) { uint32_t h = HASH(i); before[(i) % WINDOW] = first[h]; first[h] = (i); } } while (0)
  for (size_t i = 0; i < n;) {
    size_t best = 0, back = 0, most = n - i < LONGEST ? n - i : LONGEST;
    if (most > 2) {
      int64_t at = first[HASH(i)];
      for (int tries = TRIES; at >= 0 && i - at <= WINDOW - 1 && tries > 0 && best < most; tries--) {
        size_t k = 0;
        if (b[at + best] == b[i + best])
          while (k < most && b[at + k] == b[i + k]) k++;
        if (k > best) best = k, back = i - at;
        int64_t next = before[at % WINDOW];
        if (next >= at) break;
        at = next;
      }
    }
    if (best < 3) {
      put_literal(&w, b[i]);
      NOTE(i);
      i++;
      continue;
    }
    int s = 28, d = 29;
    while (length_from[s] > best) s--;
    while (back_from[d] > back) d--;
    put_literal(&w, 257 + s);
    put_bits(&w, best - length_from[s], length_more[s]);
    put_bits(&w, turned(d, 5), 5);
    put_bits(&w, back - back_from[d], d < 2 ? 0 : d / 2 - 1);
    for (size_t k = 0; k < best; k++, i++) NOTE(i);
  }
  free(first);
  put_literal(&w, 256);
  if (w.have) put_bits(&w, 0, 8 - w.have);
  add_big32(&w.out, adler_of(b, n));
  return w.out;
}

// ---- PNG ----

static void png_part(bytes *to, const char *name, const uint8_t *b, size_t n) {
  add_big32(to, n);
  size_t from = to->size;
  memcpy(more_bytes(to, 4), name, 4);
  if (n) memcpy(more_bytes(to, n), b, n);
  add_big32(to, crc_of(to->bytes + from, n + 4));
}

static int paeth(int a, int b, int c) {
  int p = abs(b - c), q = abs(a - c), r = abs(a + b - 2 * c);
  return p <= q && p <= r ? a : q <= r ? b : c;
}

static int guess(int how, int a, int b, int c) { return how == 1 ? a : how == 2 ? b : how == 3 ? (a + b) / 2 : how == 4 ? paeth(a, b, c) : 0; }

static bytes to_png(const picture *p) {
  int each = 3;
  for (size_t i = 0; i < (size_t)p->wide * p->high; i++)
    if (p->rgba[4 * i + 3] != 255) each = 4;
  size_t row = (size_t)p->wide * each;
  uint8_t *all = or_end(malloc((row + 1) * p->high + 3 * row + 1)), *now = all + (row + 1) * p->high, *last = now + row, *trial = last + row;
  memset(last, 0, row);
  for (uint32_t y = 0; y < p->high; y++) {
    const uint8_t *from = p->rgba + 4 * (size_t)p->wide * y;
    for (size_t x = 0; x < p->wide; x++) memcpy(now + x * each, from + 4 * x, each);
    uint8_t *to = all + (row + 1) * y;
    uint64_t best = UINT64_MAX;
    for (int how = 0; how < 5; how++) { // the one with the smallest differences packs best
      if (how == 3) continue;
      uint64_t sum = 0;
      for (size_t i = 0; i < row; i++) {
        trial[i] = now[i] - guess(how, i < (size_t)each ? 0 : now[i - each], last[i], i < (size_t)each ? 0 : last[i - each]);
        sum += trial[i] < 128 ? trial[i] : 256 - trial[i];
      }
      if (sum >= best) continue;
      best = sum;
      to[0] = how;
      memcpy(to + 1, trial, row);
    }
    uint8_t *other = now;
    now = last;
    last = other;
  }
  bytes packed = deflate(all, (row + 1) * p->high), out = {0};
  free(all);
  memcpy(more_bytes(&out, 8), "\x89PNG\r\n\x1a\n", 8);
  uint8_t head[13] = {p->wide >> 24, p->wide >> 16, p->wide >> 8, p->wide, p->high >> 24, p->high >> 16, p->high >> 8, p->high, 8, each == 4 ? 6 : 2};
  png_part(&out, "IHDR", head, 13);
  png_part(&out, "IDAT", packed.bytes, packed.size);
  png_part(&out, "IEND", NULL, 0);
  free(packed.bytes);
  return out;
}

// too_large says so before a small file can ask for a lot of memory.
static const char *too_large(uint32_t wide, uint32_t high) {
  static char why[80];
  if (wide > 0 && high > 0 && wide <= (1u << 25) / high) return NULL;
  snprintf(why, sizeof why, "a picture of %u \xc3\x97 %u pixels is too large", wide, high);
  return why;
}

static const char not_one[] = "is not a PNG, JPEG or GIF";

static const char *from_png(const uint8_t *b, size_t n, picture *p) {
  if (n < 33 || big32(b + 8) != 13 || memcmp(b + 12, "IHDR", 4) != 0 || crc_of(b + 12, 17) != big32(b + 29)) return not_one;
  uint32_t wide = big32(b + 16), high = big32(b + 20);
  int depth = b[24], color = b[25], interlaced = b[28];
  static const uint8_t lanes_of[] = {1, 0, 3, 1, 2, 0, 4};
  int lanes = color < 7 ? lanes_of[color] : 0;
  int fine = depth == 8 || (depth == 16 && color != 3) || ((depth == 1 || depth == 2 || depth == 4) && (color == 0 || color == 3));
  if (!lanes || !fine || b[26] || b[27] || interlaced > 1) return not_one;
  const char *why = too_large(wide, high);
  if (why) return why;
  uint8_t colors[256][4] = {{0}}; // one that is not there is black
  for (int i = 0; i < 256; i++) colors[i][3] = 255;
  int known = 0, has_clear = 0, ended = 0;
  uint16_t clear[3] = {0};
  bytes packed = {0};
  for (size_t i = 33; !ended && !why;) {
    if (n - i < 12 || big32(b + i) > n - i - 12) {
      why = damaged;
      break;
    }
    uint32_t size = big32(b + i);
    const uint8_t *name = b + i + 4, *d = b + i + 8;
    if (crc_of(name, size + 4) != big32(d + size)) why = damaged;
    else if (memcmp(name, "PLTE", 4) == 0) {
      if (size % 3 || size > 768 || size == 0) why = damaged;
      for (known = 0; !why && known < (int)size / 3; known++) memcpy(colors[known], d + 3 * known, 3), colors[known][3] = 255;
    } else if (memcmp(name, "tRNS", 4) == 0) {
      if (color == 3) {
        if (size > 256) why = damaged;
        for (uint32_t k = 0; !why && k < size; k++) colors[k][3] = d[k];
      } else if (size == (color == 0 ? 2u : 6u) && (color == 0 || color == 2)) {
        has_clear = 1;
        for (uint32_t k = 0; k < size / 2; k++) clear[k] = big16(d + 2 * k);
      } else {
        why = damaged;
      }
    } else if (memcmp(name, "IDAT", 4) == 0) {
      if (size) memcpy(more_bytes(&packed, size), d, size);
    } else if (memcmp(name, "IEND", 4) == 0) {
      ended = 1;
    } else if (!(name[0] & 32)) { // something important that nobody knows
      why = damaged;
    }
    i += size + 12;
  }
  if (!why && color == 3 && !known) why = damaged;
  static const uint8_t passes[8][4] = {{0, 0, 8, 8}, {4, 0, 8, 8}, {0, 4, 4, 8}, {2, 0, 4, 4}, {0, 2, 2, 4}, {1, 0, 2, 2}, {0, 1, 1, 2}, {0, 0, 1, 1}};
  int first = interlaced ? 0 : 7, last = interlaced ? 7 : 8, bits = lanes * depth, each = (bits + 7) / 8;
  size_t size = 0;
#define PASS(k) \
  uint32_t dx = passes[k][2], dy = passes[k][3], x0 = passes[k][0], y0 = passes[k][1]; \
  size_t w = (wide + dx - 1 - x0) / dx, h = (high + dy - 1 - y0) / dy, row = (w * bits + 7) / 8; \
  if (w == 0 || h == 0) continue;
  for (int k = first; k < last; k++) {
    PASS(k)
    size += (row + 1) * h;
  }
  uint8_t *raw = why ? NULL : or_end(malloc(size));
  if (!why && !inflate(packed.bytes, packed.size, raw, size)) why = damaged;
  free(packed.bytes);
  *p = (picture){wide, high, why ? NULL : or_end(malloc(4 * (size_t)wide * high))};
  uint8_t *at = raw;
  for (int k = first; !why && k < last; k++) {
    PASS(k)
    const uint8_t *above = NULL;
    for (size_t y = 0; !why && y < h; y++, at += row + 1) {
      uint8_t *now = at + 1;
      int how = at[0];
      if (how > 4) why = damaged;
      for (size_t i = 0; how && i < row; i++)
        now[i] += guess(how, i < (size_t)each ? 0 : now[i - each], above ? above[i] : 0, above && i >= (size_t)each ? above[i - each] : 0);
      above = now;
      for (size_t x = 0; !why && x < w; x++) {
        uint8_t *to = p->rgba + 4 * ((y0 + y * dy) * (size_t)wide + x0 + x * dx);
        uint32_t v[4];
        for (int c = 0; c < lanes; c++) {
          if (depth == 16) v[c] = big16(now + 2 * (x * lanes + c));
          else if (depth == 8) v[c] = now[x * lanes + c];
          else v[c] = now[x * depth / 8] >> (8 - depth - x * depth % 8) & ((1 << depth) - 1);
        }
        if (color == 3) {
          memcpy(to, colors[v[0]], 4);
          continue;
        }
        uint32_t most = (1u << depth) - 1, alpha = color == 4 ? v[1] : color == 6 ? v[3] : most;
        int is_clear = has_clear && v[0] == clear[0] && (color == 0 || (v[1] == clear[1] && v[2] == clear[2]));
        if (is_clear) alpha = 0;
        for (int c = 0; c < 3; c++) {
          uint32_t u = color == 2 || color == 6 ? v[c] : v[0];
          if (depth == 16 && alpha != most) u = alpha ? (u * alpha / 65535) * 65535 / alpha : 0; // as Go does
          to[c] = depth == 16 ? u >> 8 : u * (255 / most);
        }
        to[3] = depth == 16 ? alpha >> 8 : alpha * (255 / most);
      }
    }
  }
  free(raw);
  if (why) free(p->rgba);
  return why;
}

// ---- GIF, the first picture of it ----

static const char *from_gif(const uint8_t *b, size_t n, picture *p) {
  if (n < 13) return not_one;
  uint32_t canvas[2] = {b[6] | b[7] << 8, b[8] | b[9] << 8};
  size_t i = 13, colors = 0;
  int known = 0, clear = -1;
  if (b[10] & 128) {
    colors = i;
    known = 2 << (b[10] & 7);
    i += 3 * known;
    if (i > n) return not_one;
  }
  const char *why = too_large(canvas[0], canvas[1]);
  if (why) return why;
  for (;;) {
    if (i >= n) return damaged;
    uint8_t kind = b[i++];
    if (kind == '!') {
      if (i + 1 >= n) return damaged;
      if (b[i] == 0xf9 && i + 6 < n && b[i + 1] == 4) clear = b[i + 2] & 1 ? b[i + 5] : -1;
      for (i++; i < n && b[i]; i += b[i] + 1) {}
      if (i++ >= n) return damaged;
    } else if (kind == ',') {
      break;
    } else {
      return damaged;
    }
  }
  if (i + 10 > n) return damaged;
  uint32_t left = b[i] | b[i + 1] << 8, top = b[i + 2] | b[i + 3] << 8, wide = b[i + 4] | b[i + 5] << 8, high = b[i + 6] | b[i + 7] << 8;
  int how = b[i + 8];
  i += 9;
  if (left + wide > canvas[0] || top + high > canvas[1]) return damaged;
  if (how & 128) {
    colors = i;
    known = 2 << (how & 7);
    i += 3 * known;
  }
  if (known == 0 || i >= n) return damaged;
  int start = b[i++];
  if (start < 2 || start > 8) return damaged;
  bytes packed = {0};
  for (; i < n && b[i]; i += b[i] + 1) {
    if (i + b[i] >= n) break;
    memcpy(more_bytes(&packed, b[i]), b + i + 1, b[i]);
  }
  size_t count = (size_t)wide * high, at = 0;
  uint8_t *out = or_end(malloc(count + 1)), last[4096], stack[4097];
  uint16_t before[4096];
  int reset = 1 << start, next = reset + 2, width = start + 1, old = -1, first = 0;
  bit_reader r = {packed.bytes, packed.size};
  for (int k = 0; k < reset; k++) last[k] = k;
  while (at < count) {
    int code = take_bits(&r, width), now = code, deep = 0;
    if (is_past(&r) || code == reset + 1) break;
    if (code == reset) {
      next = reset + 2, width = start + 1, old = -1;
      continue;
    }
    if (code > next || (code == next && old < 0) || (old < 0 && code >= reset)) break;
    if (code == next) stack[deep++] = first, now = old;
    for (; now > reset; now = before[now]) stack[deep++] = last[now];
    stack[deep++] = first = now;
    while (deep > 0 && at < count) out[at++] = stack[--deep];
    if (old >= 0 && next < 4096) {
      last[next] = first;
      before[next++] = old;
      if (next == 1 << width && width < 12) width++;
    }
    old = code;
  }
  free(packed.bytes);
  *p = (picture){wide, high, or_end(malloc(4 * count + 1))};
  if (at < count) why = damaged;
  size_t from = 0;
  for (int pass = how & 64 ? 0 : 4; pass < 5 && !why; pass++) {
    static const uint8_t starts[] = {0, 4, 2, 1, 0}, steps[] = {8, 8, 4, 2, 1};
    if (pass == 4 && how & 64) break;
    for (uint32_t y = starts[pass]; y < high; y += steps[pass]) {
      for (uint32_t x = 0; x < wide; x++) {
        int c = out[from++];
        uint8_t *to = p->rgba + 4 * ((size_t)y * wide + x);
        if (c == clear) {
          memset(to, 0, 4);
        } else if (c >= known) {
          why = damaged;
        } else {
          memcpy(to, b + colors + 3 * c, 3);
          to[3] = 255;
        }
      }
    }
  }
  free(out);
  if (why) free(p->rgba);
  return why;
}

// ---- JPEG ----

static const uint8_t zigzag[64] = {
  0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5, 12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
  35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51, 58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63};

static const float *waves(void) { // waves[8 * u + x] of the transform
  static float w[64];
  if (w[0] == 0)
    for (int u = 0; u < 8; u++)
      for (int x = 0; x < 8; x++) w[8 * u + x] = (u ? 0.5 : 0.5 * sqrt(0.5)) * cos((2 * x + 1) * u * 3.14159265358979323846 / 16);
  return w;
}

typedef struct {
  int id, h, v, table, dc, ac;
  uint32_t wide, high; // in blocks, with those that only fill up the last units
  int16_t *blocks;
  int last;
  uint8_t *pixels;
} component;

typedef struct {
  const uint8_t *b;
  size_t n, i;
  uint32_t bits;
  int have, missing, ends; // ends: of bands that are still to come
  uint16_t *codes[2][4]; // for the next 16 bits: the length and the value
  uint16_t tables[4][64];
  component c[4];
  int count, h, v, progressive, every;
  uint32_t wide, high, across, down; // units
} jpeg;

static uint32_t peek_16(jpeg *j) {
  while (j->have < 16) {
    uint32_t c = 0;
    if (j->i >= j->n || (j->b[j->i] == 0xff && (j->i + 1 >= j->n || j->b[j->i + 1] != 0))) {
      j->missing += 8; // a marker follows
    } else {
      c = j->b[j->i++];
      if (c == 0xff) j->i++;
    }
    j->bits = j->bits << 8 | c;
    j->have += 8;
  }
  return j->bits >> (j->have - 16) & 0xffff;
}

static int jpeg_bits(jpeg *j, int n) {
  if (n == 0) return 0;
  uint32_t v = peek_16(j) >> (16 - n);
  j->have -= n;
  return v;
}

static int jpeg_value(jpeg *j, int n) { // with its sign
  int v = jpeg_bits(j, n);
  return n && v < 1 << (n - 1) ? v - (1 << n) + 1 : v;
}

static int jpeg_symbol(jpeg *j, const uint16_t *codes) {
  uint16_t e = codes ? codes[peek_16(j)] : 0;
  j->have -= e >> 8;
  return e ? e & 255 : -1;
}

static int read_block(jpeg *j, component *c, int16_t *k, int from, int to, int high, int low) {
  if (high == 0) {
    int i = from;
    if (i == 0) {
      int n = jpeg_symbol(j, j->codes[0][c->dc]);
      if (n < 0 || n > 15) return 0;
      c->last += jpeg_value(j, n);
      k[0] = c->last * (1 << low);
      i++;
    }
    if (j->ends > 0) {
      j->ends--;
      return 1;
    }
    for (; i <= to; i++) {
      int s = jpeg_symbol(j, j->codes[1][c->ac]);
      if (s < 0) return 0;
      int zeros = s >> 4, n = s & 15;
      if (n == 0 && zeros < 15) {
        if (j->progressive) j->ends = (1 << zeros) + jpeg_bits(j, zeros) - 1;
        else if (zeros) return 0;
        return 1;
      }
      i += zeros;
      if (i > to) return 0;
      if (n) k[zigzag[i]] = jpeg_value(j, n) * (1 << low);
    }
    return 1;
  }
  // One more bit of numbers that are known already.
  if (from == 0) {
    if (jpeg_bits(j, 1)) k[0] |= 1 << low;
    return 1;
  }
  int i = from, bit = 1 << low;
#define REFINE(x) do { if (jpeg_bits(j, 1) && !((x) & bit)) (x) += (x) > 0 ? bit : -bit; } while (0)
  if (j->ends == 0) {
    for (; i <= to; i++) {
      int s = jpeg_symbol(j, j->codes[1][c->ac]), value = 0;
      if (s < 0) return 0;
      int zeros = s >> 4;
      if ((s & 15) == 0) {
        if (zeros < 15) {
          j->ends = (1 << zeros) + jpeg_bits(j, zeros);
          break;
        }
      } else if ((s & 15) == 1) {
        value = jpeg_bits(j, 1) ? bit : -bit;
      } else {
        return 0;
      }
      for (; i <= to; i++) {
        int16_t *x = &k[zigzag[i]];
        if (*x) REFINE(*x);
        else if (zeros-- == 0) {
          *x = value;
          break;
        }
      }
    }
  }
  if (j->ends > 0) {
    for (; i <= to; i++)
      if (k[zigzag[i]]) REFINE(k[zigzag[i]]);
    j->ends--;
  }
  return 1;
}

static int read_scan(jpeg *j, const uint8_t *s, size_t size) {
  int count = size ? s[0] : 0;
  if (count < 1 || count > j->count || size != (size_t)(4 + 2 * count)) return 0;
  component *c[4];
  for (int i = 0; i < count; i++) {
    c[i] = NULL;
    for (int k = 0; k < j->count; k++)
      if (j->c[k].id == s[1 + 2 * i]) c[i] = &j->c[k];
    if (c[i] == NULL) return 0;
    c[i]->dc = s[2 + 2 * i] >> 4;
    c[i]->ac = s[2 + 2 * i] & 15;
    if (c[i]->dc > 3 || c[i]->ac > 3) return 0;
  }
  int from = s[size - 3], to = s[size - 2], high = s[size - 1] >> 4, low = s[size - 1] & 15;
  if (!j->progressive) from = 0, to = 63, high = low = 0;
  if (from > to || to > 63 || low > 13 || (j->progressive && ((from == 0 && to != 0) || (from > 0 && count > 1)))) return 0;
  uint32_t across = j->across, down = j->down;
  if (count == 1) {
    uint32_t w = (j->wide * c[0]->h + j->h - 1) / j->h, h = (j->high * c[0]->v + j->v - 1) / j->v;
    across = (w + 7) / 8, down = (h + 7) / 8;
  }
  j->bits = j->have = j->missing = j->ends = 0;
  for (int i = 0; i < count; i++) c[i]->last = 0;
  for (uint64_t unit = 0; unit < (uint64_t)across * down; unit++) {
    if (j->every && unit > 0 && unit % j->every == 0) {
      while (j->i < j->n && j->b[j->i] == 0xff && j->i + 1 < j->n && j->b[j->i + 1] == 0xff) j->i++;
      if (j->i + 1 >= j->n || j->b[j->i] != 0xff || (j->b[j->i + 1] & 0xf8) != 0xd0) return 0;
      j->i += 2;
      j->bits = j->have = j->missing = j->ends = 0;
      for (int i = 0; i < count; i++) c[i]->last = 0;
    }
    uint32_t x = unit % across, y = unit / across;
    for (int i = 0; i < count; i++) {
      int h = count == 1 ? 1 : c[i]->h, v = count == 1 ? 1 : c[i]->v;
      for (int k = 0; k < h * v; k++)
        if (!read_block(j, c[i], c[i]->blocks + 64 * ((size_t)(y * v + k / h) * c[i]->wide + x * h + k % h), from, to, high, low)) return 0;
    }
    if (j->missing > j->have) return 0;
  }
  return 1;
}

static void draw_component(component *c, const uint16_t *table) {
  const float *w = waves();
  c->pixels = or_end(malloc(64 * (size_t)c->wide * c->high));
  for (uint32_t by = 0; by < c->high; by++) {
    for (uint32_t bx = 0; bx < c->wide; bx++) {
      const int16_t *k = c->blocks + 64 * ((size_t)by * c->wide + bx);
      float half[64] = {0};
      for (int v = 0; v < 8; v++)
        for (int u = 0; u < 8; u++) {
          float a = k[8 * v + u] * (float)table[8 * v + u];
          for (int x = 0; a != 0 && x < 8; x++) half[8 * v + x] += a * w[8 * u + x];
        }
      for (int y = 0; y < 8; y++) {
        float line[8] = {0};
        for (int v = 0; v < 8; v++)
          for (int x = 0; x < 8; x++) line[x] += half[8 * v + x] * w[8 * v + y];
        uint8_t *to = c->pixels + (size_t)(8 * by + y) * 8 * c->wide + 8 * bx;
        for (int x = 0; x < 8; x++) {
          float a = line[x] + 128.5f;
          to[x] = a <= 0 ? 0 : a >= 255 ? 255 : (uint8_t)a;
        }
      }
    }
  }
}

static uint8_t clamped(int32_t x) { return x < 0 ? 0 : x >= 1 << 24 ? 255 : x >> 16; }

static const char *from_jpeg(const uint8_t *b, size_t n, picture *p) {
  jpeg j = {.b = b, .n = n, .i = 2};
  const char *why = NULL;
  int adobe = -1, jfif = 0, scans = 0;
  *p = (picture){0};
  while (!why) {
#define NEEDS(x) if (!(x)) { why = j.count ? damaged : not_one; break; }
    while (j.i < n && b[j.i] != 0xff) j.i++; // some writers leave something behind
    while (j.i < n && b[j.i] == 0xff) j.i++;
    NEEDS(j.i < n)
    int m = b[j.i++];
    if (m == 0xd9) break;
    if (m == 0 || m == 1 || (m >= 0xd0 && m < 0xd8)) continue;
    NEEDS(j.i + 2 <= n && big16(b + j.i) >= 2 && big16(b + j.i) <= n - j.i)
    size_t size = big16(b + j.i) - 2;
    const uint8_t *s = b + j.i + 2;
    j.i += size + 2;
    if (m == 0xdb) { // what numbers were divided by
      while (size > 0) {
        size_t wide = s[0] >> 4 ? 2 : 1;
        NEEDS((s[0] & 15) < 4 && size >= 1 + 64 * wide)
        for (int k = 0; k < 64; k++) j.tables[s[0] & 15][zigzag[k]] = wide == 2 ? big16(s + 1 + 2 * k) : s[1 + k];
        s += 1 + 64 * wide;
        size -= 1 + 64 * wide;
      }
    } else if (m == 0xc4) { // codes
      while (size > 0) {
        NEEDS(size >= 17 && s[0] >> 4 < 2 && (s[0] & 15) < 4)
        size_t count = 0, k = 0;
        uint32_t at = 0;
        for (int l = 1; l <= 16; l++) count += s[l];
        NEEDS(count <= 256 && size >= 17 + count)
        uint16_t **to = &j.codes[s[0] >> 4][s[0] & 15];
        free(*to);
        *to = or_end(calloc(65536, 2));
        for (int l = 1; l <= 16; l++)
          for (int i = 0; i < s[l]; i++, k++)
            for (uint32_t e = at + (65536u >> l); at < e; at++)
              if (at < 65536) (*to)[at] = l << 8 | s[17 + k];
        NEEDS(at <= 65536)
        s += 17 + count;
        size -= 17 + count;
      }
    } else if (m == 0xdd) {
      NEEDS(size == 2)
      j.every = big16(s);
    } else if (m == 0xe0) {
      jfif |= size >= 5 && memcmp(s, "JFIF", 5) == 0;
    } else if (m == 0xee) {
      if (size >= 12 && memcmp(s, "Adobe", 5) == 0) adobe = s[11];
    } else if (m >= 0xc0 && m <= 0xc2) {
      NEEDS(j.count == 0 && size >= 6 && s[0] == 8 && size == 6 + 3 * (size_t)s[5] && (s[5] == 1 || s[5] == 3 || s[5] == 4))
      j.progressive = m == 0xc2;
      j.high = big16(s + 1), j.wide = big16(s + 3);
      if (s[5] == 4) why = "pictures for printing (CMYK) cannot be read";
      else why = too_large(j.wide, j.high);
      j.h = j.v = 1;
      for (int i = 0; i < s[5]; i++) {
        component *c = &j.c[i];
        c->id = s[6 + 3 * i], c->h = s[7 + 3 * i] >> 4, c->v = s[7 + 3 * i] & 15, c->table = s[8 + 3 * i];
        if (s[5] == 1) c->h = c->v = 1;
        if (c->h < 1 || c->h > 4 || c->v < 1 || c->v > 4 || c->table > 3) why = not_one;
        if (c->h > j.h) j.h = c->h;
        if (c->v > j.v) j.v = c->v;
      }
      if (why) break;
      j.count = s[5];
      j.across = (j.wide + 8 * j.h - 1) / (8 * j.h), j.down = (j.high + 8 * j.v - 1) / (8 * j.v);
      for (int i = 0; i < j.count; i++) {
        component *c = &j.c[i];
        c->wide = j.across * c->h, c->high = j.down * c->v;
        c->blocks = or_end(calloc((size_t)c->wide * c->high, 128));
      }
    } else if (m == 0xda) {
      NEEDS(j.count && read_scan(&j, s, size))
      scans++;
    } else if ((m >= 0xc3 && m <= 0xcf) || m == 0xd8) {
      why = j.count ? damaged : not_one;
    }
  }
  if (!why && !scans) why = j.count ? damaged : not_one;
  for (int i = 0; i < j.count && !why; i++) draw_component(&j.c[i], j.tables[j.c[i].table]);
  if (!why) {
    *p = (picture){j.wide, j.high, or_end(malloc(4 * (size_t)j.wide * j.high))};
    int is_rgb = !jfif && (adobe == 0 || (adobe < 0 && j.count == 3 && j.c[0].id == 'R' && j.c[1].id == 'G' && j.c[2].id == 'B'));
    uint8_t *to = p->rgba;
    for (uint32_t y = 0; y < j.high; y++) {
      for (uint32_t x = 0; x < j.wide; x++, to += 4) {
        int v[3];
        for (int i = 0; i < j.count; i++) {
          const component *c = &j.c[i];
          v[i] = c->pixels[(size_t)(y * c->v / j.v) * 8 * c->wide + x * c->h / j.h];
        }
        to[3] = 255;
        if (j.count == 1) {
          to[0] = to[1] = to[2] = v[0];
        } else if (is_rgb) {
          for (int i = 0; i < 3; i++) to[i] = v[i];
        } else {
          int32_t l = v[0] * 0x10101, cb = v[1] - 128, cr = v[2] - 128;
          to[0] = clamped(l + 91881 * cr);
          to[1] = clamped(l - 22554 * cb - 46802 * cr);
          to[2] = clamped(l + 116130 * cb);
        }
      }
    }
  }
  for (int i = 0; i < 4; i++) {
    free(j.c[i].blocks);
    free(j.c[i].pixels);
    free(j.codes[0][i]);
    free(j.codes[1][i]);
  }
  return why;
}

// The usual codes, from the standard: how many there are of each length, and their values.
static const uint8_t dc_counts[2][16] = {{0, 1, 5, 1, 1, 1, 1, 1, 1}, {0, 3, 1, 1, 1, 1, 1, 1, 1, 1, 1}};
static const uint8_t dc_values[12] = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11};
static const uint8_t ac_counts[2][16] = {{0, 2, 1, 3, 3, 2, 4, 3, 5, 5, 4, 4, 0, 0, 1, 0x7d}, {0, 2, 1, 2, 4, 4, 3, 4, 7, 5, 4, 4, 0, 1, 2, 0x77}};
static const uint8_t ac_values[2][162] = {{
  0x01, 0x02, 0x03, 0x00, 0x04, 0x11, 0x05, 0x12, 0x21, 0x31, 0x41, 0x06, 0x13, 0x51, 0x61, 0x07, 0x22, 0x71, 0x14, 0x32, 0x81, 0x91, 0xa1, 0x08,
  0x23, 0x42, 0xb1, 0xc1, 0x15, 0x52, 0xd1, 0xf0, 0x24, 0x33, 0x62, 0x72, 0x82, 0x09, 0x0a, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x25, 0x26, 0x27, 0x28,
  0x29, 0x2a, 0x34, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58, 0x59,
  0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x83, 0x84, 0x85, 0x86, 0x87, 0x88, 0x89,
  0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4, 0xb5, 0xb6,
  0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda, 0xe1, 0xe2,
  0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf1, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8, 0xf9, 0xfa}, {
  0x00, 0x01, 0x02, 0x03, 0x11, 0x04, 0x05, 0x21, 0x31, 0x06, 0x12, 0x41, 0x51, 0x07, 0x61, 0x71, 0x13, 0x22, 0x32, 0x81, 0x08, 0x14, 0x42, 0x91,
  0xa1, 0xb1, 0xc1, 0x09, 0x23, 0x33, 0x52, 0xf0, 0x15, 0x62, 0x72, 0xd1, 0x0a, 0x16, 0x24, 0x34, 0xe1, 0x25, 0xf1, 0x17, 0x18, 0x19, 0x1a, 0x26,
  0x27, 0x28, 0x29, 0x2a, 0x35, 0x36, 0x37, 0x38, 0x39, 0x3a, 0x43, 0x44, 0x45, 0x46, 0x47, 0x48, 0x49, 0x4a, 0x53, 0x54, 0x55, 0x56, 0x57, 0x58,
  0x59, 0x5a, 0x63, 0x64, 0x65, 0x66, 0x67, 0x68, 0x69, 0x6a, 0x73, 0x74, 0x75, 0x76, 0x77, 0x78, 0x79, 0x7a, 0x82, 0x83, 0x84, 0x85, 0x86, 0x87,
  0x88, 0x89, 0x8a, 0x92, 0x93, 0x94, 0x95, 0x96, 0x97, 0x98, 0x99, 0x9a, 0xa2, 0xa3, 0xa4, 0xa5, 0xa6, 0xa7, 0xa8, 0xa9, 0xaa, 0xb2, 0xb3, 0xb4,
  0xb5, 0xb6, 0xb7, 0xb8, 0xb9, 0xba, 0xc2, 0xc3, 0xc4, 0xc5, 0xc6, 0xc7, 0xc8, 0xc9, 0xca, 0xd2, 0xd3, 0xd4, 0xd5, 0xd6, 0xd7, 0xd8, 0xd9, 0xda,
  0xe2, 0xe3, 0xe4, 0xe5, 0xe6, 0xe7, 0xe8, 0xe9, 0xea, 0xf2, 0xf3, 0xf4, 0xf5, 0xf6, 0xf7, 0xf8, 0xf9, 0xfa}};

typedef struct { bytes out; uint32_t bits; int have; uint32_t codes[4][256]; } jpeg_writer; // codes: length << 16 and the bits

static void jpeg_put(jpeg_writer *w, uint32_t v, int n) {
  w->bits = w->bits << n | v;
  for (w->have += n; w->have >= 8; w->have -= 8) {
    uint8_t c = w->bits >> (w->have - 8);
    *more_bytes(&w->out, 1) = c;
    if (c == 0xff) *more_bytes(&w->out, 1) = 0;
  }
  w->bits &= (1u << w->have) - 1;
}

static void jpeg_number(jpeg_writer *w, const uint32_t *codes, int zeros, int v) {
  int n = 0;
  for (int a = abs(v); a; a >>= 1) n++;
  uint32_t code = codes[zeros << 4 | n];
  jpeg_put(w, code & 0xffff, code >> 16);
  if (n) jpeg_put(w, v < 0 ? v + (1 << n) - 1 : v, n);
}

static void jpeg_marker(bytes *to, int m, size_t size) {
  uint8_t *b = more_bytes(to, 4);
  b[0] = 0xff, b[1] = m, b[2] = (size + 2) >> 8, b[3] = size + 2;
}

static bytes to_jpeg(const picture *p) {
  static const uint8_t usual[2][64] = {{ // for quality 50, in the order of zigzag
    16, 11, 12, 14, 12, 10, 16, 14, 13, 14, 18, 17, 16, 19, 24, 40, 26, 24, 22, 22, 24, 49, 35, 37, 29, 40, 58, 51, 61, 60, 57, 51,
    56, 55, 64, 72, 92, 78, 64, 68, 87, 69, 55, 56, 80, 109, 81, 87, 95, 98, 103, 104, 103, 62, 77, 113, 121, 112, 100, 120, 92, 101, 103, 99}, {
    17, 18, 18, 24, 21, 24, 47, 26, 26, 47, 99, 66, 56, 66, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99,
    99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99, 99}};
  enum { QUALITY = 92 };
  jpeg_writer w = {0};
  uint8_t tables[2][64];
  more_bytes(&w.out, 2);
  w.out.bytes[0] = 0xff, w.out.bytes[1] = 0xd8;
  for (int t = 0; t < 2; t++) {
    jpeg_marker(&w.out, 0xdb, 65);
    *more_bytes(&w.out, 1) = t;
    for (int k = 0; k < 64; k++) {
      int v = (usual[t][k] * (200 - 2 * QUALITY) + 50) / 100;
      tables[t][k] = v < 1 ? 1 : v;
    }
    memcpy(more_bytes(&w.out, 64), tables[t], 64);
  }
  jpeg_marker(&w.out, 0xc0, 15);
  uint8_t frame[15] = {8, p->high >> 8, p->high, p->wide >> 8, p->wide, 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1};
  memcpy(more_bytes(&w.out, 15), frame, 15);
  for (int t = 0; t < 4; t++) { // dc and ac of the light, then of the colors
    const uint8_t *counts = t & 1 ? ac_counts[t / 2] : dc_counts[t / 2], *values = t & 1 ? ac_values[t / 2] : dc_values;
    int n = t & 1 ? 162 : 12, k = 0;
    jpeg_marker(&w.out, 0xc4, 17 + n);
    *more_bytes(&w.out, 1) = (t & 1) << 4 | t / 2;
    memcpy(more_bytes(&w.out, 16), counts, 16);
    memcpy(more_bytes(&w.out, n), values, n);
    uint32_t code = 0;
    for (int l = 1; l <= 16; l++, code <<= 1)
      for (int i = 0; i < counts[l - 1]; i++) w.codes[t][values[k++]] = (uint32_t)l << 16 | code++;
  }
  jpeg_marker(&w.out, 0xda, 10);
  memcpy(more_bytes(&w.out, 10), "\x03\x01\x00\x02\x11\x03\x11\x00\x3f\x00", 10);
  const float *wave = waves();
  int last[3] = {0};
  for (uint32_t y = 0; y < p->high; y += 16) {
    for (uint32_t x = 0; x < p->wide; x += 16) {
      float parts[6][64] = {{0}}; // four of the light, and two of colors, each for 2 by 2 pixels
      for (uint32_t i = 0; i < 256; i++) {
        uint32_t px = i % 16, py = i / 16, sx = x + px < p->wide ? x + px : p->wide - 1, sy = y + py < p->high ? y + py : p->high - 1;
        const uint8_t *c = p->rgba + 4 * ((size_t)sy * p->wide + sx);
        float a = c[3] / 255.0f, r = c[0] * a, g = c[1] * a, b = c[2] * a;
        parts[py / 8 * 2 + px / 8][py % 8 * 8 + px % 8] = 0.299f * r + 0.587f * g + 0.114f * b - 128;
        parts[4][py / 2 * 8 + px / 2] += (-0.168736f * r - 0.331264f * g + 0.5f * b) / 4;
        parts[5][py / 2 * 8 + px / 2] += (0.5f * r - 0.418688f * g - 0.081312f * b) / 4;
      }
      for (int part = 0; part < 6; part++) {
        int which = part < 4 ? 0 : part - 3, colors = part >= 4, k[64];
        float half[64] = {0};
        for (int v = 0; v < 8; v++)
          for (int u = 0; u < 8; u++)
            for (int i = 0; i < 8; i++) half[8 * v + u] += parts[part][8 * v + i] * wave[8 * u + i];
        for (int i = 0; i < 64; i++) {
          int u = zigzag[i] % 8, v = zigzag[i] / 8;
          float sum = 0;
          for (int line = 0; line < 8; line++) sum += half[8 * line + u] * wave[8 * v + line];
          k[i] = lrintf(sum / tables[colors][i]);
        }
        jpeg_number(&w, w.codes[2 * colors], 0, k[0] - last[which]);
        last[which] = k[0];
        int zeros = 0;
        const uint32_t *codes = w.codes[2 * colors + 1];
        for (int i = 1; i < 64; i++) {
          if (k[i] == 0) {
            zeros++;
            continue;
          }
          for (; zeros > 15; zeros -= 16) jpeg_put(&w, codes[0xf0] & 0xffff, codes[0xf0] >> 16);
          jpeg_number(&w, codes, zeros, k[i]);
          zeros = 0;
        }
        if (zeros) jpeg_put(&w, codes[0] & 0xffff, codes[0] >> 16);
      }
    }
  }
  jpeg_put(&w, 127, 7);
  uint8_t *tail = more_bytes(&w.out, 2);
  tail[0] = 0xff, tail[1] = 0xd9;
  return w.out;
}

// ---- Between files and visions ----

static int is_vision(const type *t) { return t->kind == T_ARCHETYPE && strcmp(t->name, "vision") == 0; }

// read_picture returns what is wrong, or NULL.
static const char *read_picture(const uint8_t *b, size_t n, picture *p) {
  if (n >= 8 && memcmp(b, "\x89PNG\r\n\x1a\n", 8) == 0) return from_png(b, n, p);
  if (n >= 6 && (memcmp(b, "GIF87a", 6) == 0 || memcmp(b, "GIF89a", 6) == 0)) return from_gif(b, n, p);
  if (n >= 2 && b[0] == 0xff && b[1] == 0xd8) return from_jpeg(b, n, p);
  return not_one;
}

static ptr vision_of(const picture *p, const type *t) {
  uint64_t n = (uint64_t)p->wide * p->high;
  ptr list = new_list(type_of(t, "pixels"), 0, NULL, 0), data = room_for(16 * n), made = new_archetype(t);
  store32(list, n);
  store32(list + 4, n);
  store32(list + 8, data);
  float *to = (float *)(ritual_memory + data);
  for (uint64_t i = 0; i < 4 * n; i++) to[i] = p->rgba[i] / 255.0f;
  double wide = p->wide, high = p->high;
  memcpy((uint8_t *)place_of(t, made, "wide"), &wide, 8);
  memcpy((uint8_t *)place_of(t, made, "high"), &high, 8);
  put_value((uint8_t *)place_of(t, made, "pixels"), list);
  return made;
}

static uint8_t to_255(float x) { return !(x > 0) ? 0 : x >= 1 ? 255 : (uint8_t)nearbyint((double)x * 255); }

// picture_of returns what is wrong, or NULL.
static const char *picture_of(ptr v, const type *t, picture *p) {
  double wide = get_double(place_of(t, v, "wide")), high = get_double(place_of(t, v, "high"));
  ptr list = get(place_of(t, v, "pixels"));
  uint32_t n = load32(list);
  if (wide < 0 || high < 0 || wide != trunc(wide) || high != trunc(high) || n != wide * high) return "this vision has another number of pixels than its size says";
  *p = (picture){wide, high, or_end(malloc(4 * (size_t)n + 1))};
  const float *from = (const float *)(ritual_memory + load32(list + 8));
  for (size_t i = 0; i < 4 * (size_t)n; i++) p->rgba[i] = to_255(from[i]);
  return NULL;
}

static int ends_with(const char *path, const char *end) {
  size_t n = strlen(path), m = strlen(end);
  if (n < m) return 0;
  for (size_t i = 0; i < m; i++)
    if (tolower((unsigned char)path[n - m + i]) != end[i]) return 0;
  return 1;
}

// write_picture makes a file of a vision, of the kind that the path says.
static const char *write_picture(ptr v, const type *t, const char *path, bytes *out) {
  static char why[100];
  picture p = {0};
  const char *bad = picture_of(v, t, &p);
  if (bad) return bad;
  if (ends_with(path, ".png")) {
    snprintf(why, sizeof why, "png: invalid format: invalid image size: %ux%u", p.wide, p.high);
    if (p.wide == 0 || p.high == 0) bad = why;
    else *out = to_png(&p);
  } else if (ends_with(path, ".jpg") || ends_with(path, ".jpeg")) {
    if (p.wide > 65535 || p.high > 65535) bad = "jpeg: image is too large to encode";
    else if (p.wide == 0 || p.high == 0) bad = "a picture without pixels cannot be a JPEG";
    else *out = to_jpeg(&p);
  } else {
    bad = "a vision can be written to a .png or .jpg";
  }
  free(p.rgba);
  return bad;
}

// ---- behold ----

#if USES_PICTURES

static picture beheld; // the last one, if somebody wants it
static int has_beheld;
static const void *picture_path;

void ritual_env_behold(ptr list, int32_t wide) {
  if (wide <= 0) return;
  has_beheld = 1;
  if (picture_path == NULL) return;
  LOOK_AT_LIST(list);
  uint32_t high = load32(list) / wide;
  const float *from = (const float *)(ritual_memory + load32(list + 8));
  if (beheld.wide != (uint32_t)wide || beheld.high != high) beheld.rgba = or_end(realloc(beheld.rgba, 4 * (size_t)wide * high + 1));
  beheld.wide = wide, beheld.high = high;
  for (size_t i = 0; i < (size_t)wide * high; i++) {
    for (int k = 0; k < 3; k++) beheld.rgba[4 * i + k] = to_255(from[4 * i + k]);
    beheld.rgba[4 * i + 3] = 255;
  }
}

#endif
