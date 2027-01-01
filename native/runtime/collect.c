// Freeing memory while a program waits: what it can still reach is copied to the start
// of its heap, and the rest is free. host/memory.go does the same, in Go.

#ifndef LEAST
#define LEAST (1u << 20) // it is not worth it for less; with 0 it happens every time, for tests
#endif

static ptr heap_start;
static uint64_t heap_limit;

// Where the living go first. Its addresses are reserved like those of the memory.
static uint8_t *space;
static uint64_t space_used, space_ready;

static uint8_t *seen; // a bit for every 8 bytes: then the first word is the new address

static struct todo { uint8_t *at; uint32_t type; } *todo; // what has been copied, but not its parts
static size_t todo_count, todo_room;

static void do_later(uint8_t *at, uint32_t id) {
  if (todo_count == todo_room) {
    todo_room = todo_room ? 2 * todo_room : 1024;
    todo = realloc(todo, todo_room * sizeof *todo);
    if (todo == NULL) end("RuntimeError: out of memory");
  }
  todo[todo_count++] = (struct todo){at, id};
}

static ptr get(const uint8_t *at) {
  ptr v;
  memcpy(&v, at, 4);
  return v;
}

static void put(uint8_t *at, uint32_t v) { memcpy(at, &v, 4); }

// place copies some bytes and leaves room for more, which is zero. All are off by heap_start.
static ptr place(ptr from, uint64_t count, uint64_t room) {
  uint64_t to = space_used, after = to + ((room + 7) & ~7ull);
  if (after > RESERVED - PAGE) end("RuntimeError: out of memory");
  if (after > space_ready) {
    uint64_t more = (after - space_ready + (1 << 20)) & ~(uint64_t)(PAGE - 1);
    if (!commit_at(space + space_ready, more)) end("RuntimeError: out of memory");
    space_ready += more;
  }
  memcpy(space + to, ritual_memory + from, count);
  memset(space + to + count, 0, after - to - count);
  space_used = after;
  return to;
}

static int was_moved(ptr at) { return seen[(at - heap_start) >> 6] >> ((at - heap_start) >> 3 & 7) & 1; }

static ptr move(ptr at, uint32_t id) {
  if (at < heap_start) return at; // void, or part of the program
  if (was_moved(at)) return load32(at);
  const type *t = &types[id];
  if (t->kind == T_SPIRIT) t = &types[id = kinds[load32(at - 8) - 1]];
  ptr to;
  int has_parts = 0;
  switch (t->kind) {
  case T_WORDS: {
    uint64_t size = 4 + 2 * (uint64_t)load32(at);
    to = place(at, size, size);
    break;
  }
  case T_PACKED:
  case T_LIST: {
    uint64_t length = load32(at), room = load32(at + 4);
    uint64_t enough = length * 2 > 4 ? length * 2 : 4;
    if (room > enough) room = enough;
    to = place(at, t->head, t->head);
    ptr data = place(load32(at + 8), length * t->each, room * t->each);
    put(space + to + 4, room);
    put(space + to + 8, heap_start + data);
    moved_on_card(load32(at + 8), heap_start + data);
    has_parts = t->kind == T_LIST && length > 0 && (types[t->elem].kind >= T_WORDS);
    break;
  }
  case T_ARCHETYPE:
    to = place(at - t->before, t->size + t->before, t->size + t->before) + t->before;
    has_parts = 1;
    break;
  default: { // T_FRAME: nobody needs the variables of a ritual that has ended
    int32_t f = load32(at);
    uint32_t size = VARS;
    if (load32(at + STATUS) == 0 && f >= 0 && f <= LAST_FRAME) size += frames[f].vars * 8;
    to = place(at, size, size);
    has_parts = 1;
  }
  }
  if (has_parts) do_later(space + to, id);
  seen[(at - heap_start) >> 6] |= 1 << ((at - heap_start) >> 3 & 7);
  store32(at, heap_start + to);
  return heap_start + to;
}

static void fix(uint8_t *at, uint32_t id) {
  if (types[id].kind >= T_WORDS) put(at, move(get(at), id));
}

static void fix_parts(uint8_t *at, uint32_t id) {
  const type *t = &types[id];
  if (t->kind == T_LIST) {
    uint8_t *data = space + (get(at + 8) - heap_start);
    uint32_t n = get(at);
    for (uint32_t i = 0; i < n; i++) fix(data + (uint64_t)i * t->each, t->elem);
    return;
  }
  if (t->kind == T_ARCHETYPE) {
    for (uint32_t i = 0; i < t->count; i++) fix(at + fields[t->first + i].at, fields[t->first + i].type);
    return;
  }
  int32_t id_of = get(at);
  static const frame leaf; // such as a slumber
  const frame *f = id_of >= 0 && id_of <= LAST_FRAME ? &frames[id_of] : &leaf;
  fix(at + PARENT, FRAME_TYPE);
  switch (get(at + STATUS)) {
  case 0:
    for (uint32_t i = 0; i < f->count; i++) fix(at + VARS + refs[f->first + i].index * 8, refs[f->first + i].type);
    break;
  case 1:
    fix(at + RESULT, f->result);
    break;
  case 2:
    fix(at + WHY, f->falters);
  }
}

static void prepare_collecting(void) {
  ptr roots[1 + ROOTS];
  ritual_save(roots);
  heap_start = roots[0];
  heap_limit = (uint64_t)heap_start + LEAST;
}

// Only while nothing of the program runs, since only then is everything in sight that
// it still needs.
static void collect(void) {
  static ptr roots[1 + ROOTS];
  ritual_save(roots); // the end of the heap, and the global variables
  ptr top = roots[0];
  if (depth > 0 || (LEAST > 0 && top < heap_limit)) return;
  if (space == NULL && (space = reserve()) == NULL) end("RuntimeError: out of memory");
  moved_on_card(heap_start, 0); // lists are about to move
  store32(REGION, 0); // no loop is running
  store32(REGION + 4, 0);
  seen = calloc(((top - heap_start) >> 6) + 1, 1);
  if (seen == NULL) end("RuntimeError: out of memory");
  space_used = 0;

  for (int i = 0; i < ROOTS; i++) roots[1 + i] = move(roots[1 + i], root_types[i]);
  if (main_frame != 0) main_frame = move(main_frame, FRAME_TYPE);
  while (todo_count > 0) {
    struct todo t = todo[--todo_count];
    fix_parts(t.at, t.type);
  }
  uint32_t kept = 0;
  for (uint32_t i = 0; i < timer_count; i++) {
    timer t = timers[i];
    if (!was_moved(t.leaf)) { // its ritual is gone
      drop_job(t.job);
      continue;
    }
    t.leaf = load32(t.leaf);
    timers[kept++] = t;
  }
  timer_count = kept;
  free(seen);

  uint64_t live = space_used;
  if (live > MOST * (uint64_t)PAGE - heap_start) end("RuntimeError: out of memory");
  ptr after = heap_start + live;
  if (after > ritual_pages * (uint64_t)PAGE) { // what was shared before is not anymore
    uint32_t pages = (after - ritual_pages * (uint64_t)PAGE + PAGE - 1) / PAGE;
    if (ritual_grow(pages) == UINT32_MAX) end("RuntimeError: out of memory");
  }
  memcpy(ritual_memory + heap_start, space, live);
  if (after < top) memset(ritual_memory + after, 0, top - after);
  roots[0] = after;
  ritual_restore(roots);
  moved_on_card(0, 1);
  heap_limit = after + (live > LEAST ? live : LEAST);
  if (space_ready > 4 * live + (16 << 20)) { // it was far more once
    release_at(space, space_ready);
    space_ready = 0;
  }
}

// ---- mirror: a copy with everything in it; see host/mirror.go ----

static struct twin { ptr of, is; } *twins; // a hash table, so that what was the same before is the same in the copy
static size_t twin_count, twin_room;

static struct twin *twin_at(ptr of) {
  uint32_t h = (of >> 3) * 2654435761u; // its upper bits are the good ones
  size_t i = (h ^ h >> 15) & (twin_room - 1);
  while (twins[i].of != 0 && twins[i].of != of) i = (i + 1) & (twin_room - 1);
  return &twins[i];
}

static void put_twin(ptr of, ptr is) {
  if (2 * twin_count >= twin_room) {
    struct twin *old = twins;
    size_t n = twin_room;
    twin_room = n ? 2 * n : 64;
    twins = calloc(twin_room, sizeof *twins);
    if (twins == NULL) end("RuntimeError: out of memory");
    for (size_t i = 0; i < n; i++)
      if (old[i].of) *twin_at(old[i].of) = old[i];
    free(old);
  }
  *twin_at(of) = (struct twin){of, is};
  twin_count++;
}

static ptr block(ptr from, uint64_t size) {
  if (size > MOST * (uint64_t)PAGE) end("RuntimeError: out of memory");
  ptr to = ritual_alloc(size);
  memcpy(ritual_memory + to, ritual_memory + from, size);
  return to;
}

static ptr twin_of(ptr at, uint32_t id) {
  const type *t = &types[id];
  if (at == 0 || t->kind <= T_WORDS) return at; // nothing can change words
  if (twin_room) {
    struct twin *known = twin_at(at);
    if (known->of) return known->is;
  }
  if (t->kind == T_SPIRIT) t = &types[id = kinds[load32(at - 8) - 1]];
  ptr to;
  if (t->kind == T_ARCHETYPE) {
    to = block(at - t->before, (uint64_t)t->size + t->before) + t->before;
  } else {
    uint32_t length = load32(at);
    to = block(at, t->head);
    ptr data = block(load32(at + 8), (uint64_t)length * t->each);
    store32(to + 4, length);
    store32(to + 8, data);
  }
  put_twin(at, to);
  if (t->kind != T_PACKED) do_later(ritual_memory + to, id);
  return to;
}

static void fix_twin(uint8_t *at, uint32_t id) {
  if (types[id].kind > T_WORDS) put(at, twin_of(get(at), id));
}

ptr ritual_env_mirror(ptr at, uint32_t id) {
  look_up(at, texts[id]);
  ptr out = twin_of(at, texts[id]);
  while (todo_count > 0) {
    struct todo next = todo[--todo_count];
    const type *t = &types[next.type];
    if (t->kind == T_ARCHETYPE) {
      for (uint32_t i = 0; i < t->count; i++) fix_twin(next.at + fields[t->first + i].at, fields[t->first + i].type);
    } else if (types[t->elem].kind > T_WORDS) {
      uint8_t *data = ritual_memory + get(next.at + 8);
      uint32_t n = get(next.at);
      for (uint32_t i = 0; i < n; i++) fix_twin(data + (uint64_t)i * t->each, t->elem);
    }
  }
  free(twins);
  twins = NULL;
  twin_count = twin_room = 0;
  return out;
}
