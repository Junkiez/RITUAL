// What a program has on the graphics card, and whether a chant, an operation on matrices or a
// multiplication goes there. This is host/cards.go, chants.go, works.go, sent.go, olds.go and
// cores.go in C; they explain it. One thing is easier here: an error always ends the program.

#if USES_CARD

#define MOST_ON_CARD (512ull << 20) // bytes
#define MOST_SENT_SIZE (256ull << 20) // bytes of copies, in case that something has to be taken back
enum { TRIES = 2, MOST_SENT = 64, MOST_FAULTS = 3 };

static const char card_lost[] = "the graphics card failed, and some results were only there";

// ---- Lists ----

typedef struct card_list {
  int refs;
  uint64_t serial;
  char kind; // 0 for archetypes
  uint32_t n, at; // at is of its data
  const card_field *fields; // of its archetypes
  uint32_t field_count;
  ptr *places; // of these
  int single;  // whether none of them is there twice, as far as is known
  uint64_t low, up; // where they are
  struct { uint64_t serial; int apart; } known[8];
  int known_next;

  held *held;
  uint8_t *data; // of a copy that is not on the card
  uint32_t uses, stale; // kinds; stale ones are newer on the card
  uint8_t *changed;     // which fields
  ptr moves_to;
} card_list;

static card_list **card_lists;
static int card_count, card_room;
static uint32_t card_stale; // kinds of which the card has something newer

typedef struct { int fresh; uint32_t stale; uint8_t *changed; } list_state; // how a list was before a chant

typedef struct {
  int refs, id;
  chant_job *job;
  card_list **lists;
  list_state *before;
  int count;
  uint8_t *save, *totals; // totals if the program did it after all
} sent_chant;

static sent_chant *sent[MOST_SENT];
static int sent_now;

static uint32_t lanes_of(char kind) { return kind >= '2' && kind <= '4' ? kind - '0' : kind == 'm' ? 16 : 1; }

static uint32_t width_in_memory(char kind) { return kind == 'f' || kind == 'i' ? 4 : kind == '3' || kind == '4' ? 16 : kind == 'h' ? 2 : kind == 'b' || kind == 't' ? 1 : 8; }

// Those that take as many bytes on the card as in memory go there as they are.
static int is_direct(char kind) { return kind == 'f' || kind == 'i' || (kind >= '2' && kind <= '4'); }

static uint64_t size_on_card(const card_list *l) {
  if (l->kind) return l->kind == '3' ? 16ull * l->n : 4ull * lanes_of(l->kind) * l->n;
  uint64_t size = 0;
  for (uint32_t i = 0; i < l->field_count; i++) size += 4 * lanes_of(l->fields[i].kind);
  return size * l->n;
}

static card_list *new_card_list(const card_info *info, ptr at, uint32_t n, int with_places) {
  static uint64_t serial;
  card_list *l = or_end(calloc(1, sizeof *l));
  *l = (card_list){.refs = 1, .serial = ++serial, .kind = info->kind, .n = n, .at = at, .fields = card_fields + info->first, .field_count = info->count, .uses = info->uses, .single = 1};
  l->changed = or_end(calloc(l->field_count + 1, 1));
  if (l->kind) {
    l->low = at;
    l->up = at + (uint64_t)n * width_in_memory(l->kind);
  } else if (with_places) {
    l->places = or_end(malloc(4 * (size_t)n + 4));
    l->low = UINT64_MAX;
    for (uint32_t i = 0; i < n; i++) {
      ptr p = l->places[i] = load32(at + 8 * i);
      l->single = l->single && (i == 0 || p > l->places[i - 1]);
      if (p < l->low) l->low = p;
      if (p >= l->up) l->up = (uint64_t)p + 1;
    }
  }
  return l;
}

static void let_go_list(card_list *l) {
  if (l == NULL || --l->refs > 0) return;
  let_go_held(l->held);
  free(l->places);
  free(l->data);
  free(l->changed);
  free(l);
}

static int is_list_of(const card_list *l, const card_info *info, ptr at, uint32_t n) { return l->at == at && l->n == n && l->kind == info->kind; }

static card_list *find_list(const card_info *info, ptr at, uint32_t n) {
  for (int i = 0; i < card_count; i++)
    if (is_list_of(card_lists[i], info, at, n)) return card_lists[i];
  return NULL;
}

static card_list *list_at(ptr data) {
  for (int i = 0; i < card_count; i++)
    if (card_lists[i]->kind && card_lists[i]->at == data) return card_lists[i];
  return NULL;
}

// share reports whether two lists have an archetype in common, or one list the same twice.
static int share(const card_list *a, const card_list *b) {
  uint64_t low = a->low, size = (a->up - a->low) / 64 + 1; // archetypes start at every 8 bytes
  uint8_t *bits = or_end(calloc(size, 1));
  int found = 0;
  for (uint32_t i = 0; i < a->n && !found; i++) {
    uint64_t at = (a->places[i] - low) / 8;
    found = b == NULL && bits[at / 8] >> (at & 7) & 1;
    bits[at / 8] |= 1 << (at & 7);
  }
  for (uint32_t i = 0; b && i < b->n && !found; i++) {
    if (b->places[i] < low || b->places[i] >= a->up) continue;
    uint64_t at = (b->places[i] - low) / 8;
    found = bits[at / 8] >> (at & 7) & 1;
  }
  free(bits);
  return found;
}

static int overlaps(card_list *l, card_list *m) {
  if (!l->kind != !m->kind || l->n == 0 || m->n == 0 || l->low >= m->up || m->low >= l->up) return 0;
  if (l->kind) return 1;
  for (int i = 0; i < 8; i++)
    if (l->known[i].serial == m->serial) return !l->known[i].apart;
  int i = l->known_next++ & 7;
  l->known[i].serial = m->serial;
  l->known[i].apart = !share(l, m);
  return !l->known[i].apart;
}

static ptr matrix_at(ptr slot) { return load32(load32(slot) + 8); }

// read_list gives what the card gets. If it is not what is in the memory, *made has to be freed.
static const uint8_t *read_list(const card_list *l, uint8_t **made) {
  *made = NULL;
  if (is_direct(l->kind)) return ritual_memory + l->at;
  uint8_t *out = *made = or_end(malloc(size_on_card(l) + 1));
  const uint8_t *from = ritual_memory + l->at;
  if (!l->kind) {
    for (uint32_t i = 0; i < l->n; i++) {
      for (uint32_t k = 0; k < l->field_count; k++) {
        const field_on_card f = l->fields[k];
        const uint8_t *at = ritual_memory + l->places[i] + f.at;
        uint32_t size = 4 * lanes_of(f.kind);
        if (f.kind == 'f') {
          float x = get_double(at);
          memcpy(out, &x, 4);
        } else if (f.kind == 'i') {
          int32_t x = get_double(at);
          memcpy(out, &x, 4);
        } else {
          memcpy(out, f.kind == 'm' ? ritual_memory + matrix_at(l->places[i] + f.at) : at, size);
        }
        out += size;
      }
    }
    return *made;
  }
  for (uint32_t i = 0; i < l->n; i++) {
    uint32_t w = 0;
    uint16_t h;
    float x;
    switch (l->kind) {
    case 'm':
      memcpy(out + 64 * (size_t)i, ritual_memory + matrix_at(l->at + 8 * i), 64);
      continue;
    case 'h':
      memcpy(&h, from + 2 * (size_t)i, 2);
      x = from_half(h);
      memcpy(&w, &x, 4);
      break;
    case 'b': w = from[i]; break;
    case 't': w = (int32_t)(int8_t)from[i]; break;
    default: memcpy(&w, from + 8 * (size_t)i, 4); // w
    }
    memcpy(out + 4 * (size_t)i, &w, 4);
  }
  return *made;
}

static void write_list(const card_list *l, const uint8_t *from) {
  uint8_t *to = ritual_memory + l->at;
  for (uint32_t i = 0; !l->kind && i < l->n; i++) {
    for (uint32_t k = 0; k < l->field_count; k++) {
      const field_on_card f = l->fields[k];
      uint32_t size = 4 * lanes_of(f.kind);
      if (l->changed[k]) {
        uint8_t *at = ritual_memory + l->places[i] + f.at;
        float x;
        int32_t whole_;
        double d;
        if (f.kind == 'f') {
          memcpy(&x, from, 4);
          d = x;
          memcpy(at, &d, 8);
        } else if (f.kind == 'i') {
          memcpy(&whole_, from, 4);
          d = whole_;
          memcpy(at, &d, 8);
        } else {
          memcpy(at, from, size);
        }
      }
      from += size;
    }
  }
  for (uint32_t i = 0; l->kind && i < l->n; i++) {
    const uint8_t *at = from + 4 * (size_t)i;
    if (l->kind == 'w') {
      memcpy(to + 8 * (size_t)i, at, 4);
    } else if (l->kind == 'h') {
      float x;
      memcpy(&x, at, 4);
      uint16_t h = to_half(x);
      memcpy(to + 2 * (size_t)i, &h, 2);
    } else {
      to[i] = *at;
    }
  }
}

// ---- Times ----

typedef struct {
  double cpu[TRIES], card[TRIES];
  int cpus, cards;
  int needed; // the program had to wait for it
} chant_times;

static struct {
  chant_times times[72]; // for about as many rounds
  chant_times *last;     // of those, for the last time
  double calls, start, copied;
  int *group, group_count; // chants that may have to do with the same lists, with this one
  int size, faults, good, ready, wary, started;
} *chant_states; // one for each, like the next two

static shader *chant_shaders, *work_shaders;

static void prepare_chants(void) {
  chant_states = or_end(calloc(CHANTS + 1, sizeof *chant_states));
  chant_shaders = or_end(calloc(CHANTS + 1, sizeof *chant_shaders));
  work_shaders = or_end(calloc(WORKS + 1, sizeof *work_shaders));
}

static double copied_time; // how long copying back has taken
static double trip;        // of the fastest chant, as long as the program waited for it
static chant_times *last_chant, *trial;
static int undone; // how often some chants were not right
static int redoing;

typedef struct { int waits, cards, cpus; double card[4], cpu[TRIES]; } work_class;

static struct {
  work_class classes[300]; // by about how many steps
  struct { work_class *class; double steps; } *open; // since the program has waited for the last time
  int open_count, open_room;
  double spent, start; // for sending them
  work_class *class;   // of the one that the processor does now, if it is timed
  int refused;         // the processor does one now
  int liked;           // the last large multiplication went to the card
} works;

static double least(const double *x, int n) {
  double out = INFINITY;
  for (int i = 0; i < n; i++)
    if (x[i] < out) out = x[i];
  return out;
}

static void needed(void) { // the program has to wait for the last chant
  if (last_chant) last_chant->needed = 1;
  last_chant = NULL;
}

static void waited(double took) { // shares the time among all that was sent
  double total = 0;
  for (int i = 0; i < works.open_count; i++) total += works.open[i].steps;
  for (int i = 0; i < works.open_count; i++) {
    work_class *c = works.open[i].class;
    int before = c == NULL;
    for (int k = 0; k < i && !before; k++) before = works.open[k].class == c;
    if (before) continue;
    if (++c->waits > 1 && c->cards < 4) c->card[c->cards++] = (took + works.spent) * works.open[i].steps / total;
  }
  works.open_count = 0;
  works.spent = 0;
}

// ---- Between the memory and the card ----

static void mark_cards(void) { // tells the program what the card has
  uint32_t uses = 0;
  card_stale = 0;
  for (int i = 0; i < card_count; i++) {
    uses |= card_lists[i]->uses;
    card_stale |= card_lists[i]->stale;
  }
  if (CARDS_AT == 0) return;
  store32(CARDS_AT, card_stale);
  store32(CARDS_AT + 4, uses);
}

static void drop_list(card_list *l) {
  int i = 0;
  while (i < card_count && card_lists[i] != l) i++;
  if (i == card_count) return;
  memmove(&card_lists[i], &card_lists[i + 1], (--card_count - i) * sizeof *card_lists);
  let_go_held(l->held);
  l->held = NULL;
  let_go_list(l);
}

static void copy_back(card_list *l) { // makes the memory as new as the card
  if (l->stale == 0) return;
  needed();
  double start = ritual_env_now();
  uint64_t size = size_on_card(l);
  uint8_t *data = is_direct(l->kind) ? ritual_memory + l->at : or_end(malloc(size + 1));
  if (!read_held(l->held, data, size)) end(card_lost);
  if (!is_direct(l->kind)) {
    write_list(l, data);
    free(data);
  }
  l->stale = 0;
  memset(l->changed, 0, l->field_count);
  double took = ritual_env_now() - start;
  copied_time += took;
  waited(took);
}

static int is_sent(const card_list *l) {
  for (int i = 0; i < sent_now; i++)
    for (int k = 0; k < sent[i]->count; k++)
      if (sent[i]->lists[k] == l) return 1;
  return 0;
}

// fetch makes sure that the program can read some kinds, and change others.
static void fetch(uint32_t reads, uint32_t writes) {
  for (int i = 0; i < card_count; i++) {
    card_list *l = card_lists[i];
    if ((l->stale & reads) || ((l->uses & writes) && is_sent(l))) {
      catch_up();
      break;
    }
  }
  for (int i = 0; i < card_count; i++) {
    card_list *l = card_lists[i];
    if ((l->stale & reads) || (l->uses & writes)) copy_back(l);
    if (l->uses & writes) {
      drop_list(l);
      i--;
    }
  }
  mark_cards();
}

static void current(ptr list, int change) { // the same for one list of numbers
  if (list == 0 || card_count == 0) return;
  card_list *l = list_at(load32(list + 8));
  if (l == NULL || (l->stale == 0 && !change)) return;
  if (is_sent(l)) {
    int before = undone;
    catch_up();
    if (before != undone) return; // then everything is back
  }
  copy_back(l);
  if (change) drop_list(l);
  mark_cards();
}

static void look_up(ptr v, uint32_t id) { // for a value that the runtime is going to read
  if (card_stale == 0 || v == 0) return;
  const type *t = &types[id];
  int of = t->kind == T_LIST ? types[t->elem].kind : 0;
  if ((t->kind == T_PACKED && strcmp(t->name, "float4x4") != 0) || of == T_NUMBER || of == T_VEC) current(v, 0);
  else if (card_kinds[id] & card_stale) fetch(card_kinds[id], 0);
}

static void make_room(card_list **lists, int count) {
  uint64_t size = 0;
  for (int i = 0; i < count; i++) {
    if (lists[i]->held) continue;
    size += size_on_card(lists[i]);
    for (int k = 0; k < card_count; k++)
      if (card_lists[k]->stale && overlaps(lists[i], card_lists[k])) copy_back(card_lists[k]);
  }
  if (size == 0) return;
  for (int i = 0; i < card_count; i++) size += size_on_card(card_lists[i]);
  if (size <= MOST_ON_CARD) return;
  for (int i = 0; i < card_count; i++) {
    card_list *m = card_lists[i];
    int wanted = 0;
    for (int k = 0; k < count; k++) wanted |= lists[k] == m;
    if (wanted) continue;
    copy_back(m);
    drop_list(m);
    i--;
  }
}

static void keep_list(card_list *l, held *h) { // takes h
  if (l->held == NULL) {
    l->held = h;
    l->refs++;
    if (card_count == card_room) {
      card_room = 2 * card_room + 16;
      card_lists = or_end(realloc(card_lists, card_room * sizeof *card_lists));
    }
    card_lists[card_count++] = l;
  } else if (l->held != h) { // the chant has the same list twice
    let_go_held(h);
  }
}

static void changed_on_card(card_list *l, const card_info *info) {
  l->stale |= info->writes;
  for (uint32_t i = 0; i < info->count; i++) l->changed[i] |= card_fields[info->first + i].changes;
  for (int i = 0; i < card_count; i++) {
    if (card_lists[i] == l || !overlaps(l, card_lists[i])) continue;
    drop_list(card_lists[i]);
    i--;
  }
}

// ---- Chants that the program does not wait for ----

static void let_go_sent(sent_chant *s) {
  if (--s->refs > 0) return;
  for (int i = 0; i < s->count; i++) {
    let_go_list(s->lists[i]);
    free(s->before[i].changed);
  }
  free_job(s->job);
  free(s->lists);
  free(s->before);
  free(s->save);
  free(s->totals);
  free(s);
}

static uint8_t *block_copy(const uint8_t *from, size_t n) { return memcpy(or_end(malloc(n + 1)), from, n); }

static uint8_t *totals_in(const chant_info *info, size_t *size) { // where the program expects the totals
  *size = 16 * strlen(info->totals);
  return ritual_memory + info->at - *size;
}

static void redo(sent_chant **all, int count) {
  redoing = 1;
  for (int i = 0; i < count; i++) {
    sent_chant *s = all[i];
    const chant_info *info = &chant_infos[s->id];
    uint8_t *now = block_copy(ritual_memory + info->save, info->saved); // the program may be about to start this chant again
    memcpy(ritual_memory + info->save, s->save, info->saved);
    info->redo(0);
    info->redo(1);
    if (s->job->sums) {
      size_t size;
      const uint8_t *totals = totals_in(info, &size);
      s->totals = block_copy(totals, size);
      let_go_held(s->job->sums);
      s->job->sums = NULL;
    }
    info->redo(2);
    memcpy(ritual_memory + info->save, now, info->saved);
    free(now);
  }
  redoing = 0;
}

static void catch_up(void) { // waits for what was sent
  int n = sent_now;
  if (n == 0) return;
  sent_chant *all[MOST_SENT];
  memcpy(all, sent, sizeof all);
  sent_now = 0;
  int good = settle_jobs();
  if (good < 0) end(card_lost);
  if (good < n) {
    undone++;
    chant_states[all[good]->id].wary = 1;
    for (int i = n - 1; i >= good; i--) {
      for (int k = 0; k < all[i]->count; k++) {
        card_list *l = all[i]->lists[k];
        list_state *b = &all[i]->before[k];
        l->stale = b->stale;
        memcpy(l->changed, b->changed, l->field_count);
        if (b->fresh) drop_list(l);
      }
    }
    while (card_count > 0) {
      copy_back(card_lists[0]);
      drop_list(card_lists[0]);
    }
    mark_cards();
    redo(all + good, n - good);
  }
  for (int i = 0; i < n; i++) let_go_sent(all[i]);
}

// What the program will ask for.
static struct { uint32_t number; sent_chant *s; } *owed;
static int owed_count, owed_room;
static uint32_t debt, debts;

static void owe(sent_chant *s) {
  if (owed_count == owed_room) {
    owed_room = 2 * owed_room + 16;
    owed = or_end(realloc(owed, owed_room * sizeof *owed));
  }
  debt = ++debts + 1;
  owed[owed_count].number = debt;
  owed[owed_count++].s = s;
  s->refs++;
}

static void add_up(const chant_info *info, const uint32_t *rounds, uint64_t count) {
  size_t size;
  uint8_t *out = totals_in(info, &size);
  uint32_t first = 0, width = 0;
  for (const char *k = info->totals; *k; k++) width += lanes_of(*k);
  for (const char *k = info->totals; *k; k++, out += 16) {
    for (uint32_t lane = 0; lane < lanes_of(*k); lane++) {
      double sum = 0;
      for (uint64_t at = first + lane; at < count; at += width) {
        float x;
        memcpy(&x, &rounds[at], 4);
        sum += *k == 'i' ? (double)(int32_t)rounds[at] : x;
      }
      float small = sum;
      if (*k == 'i' || *k == 'f') memcpy(out, &sum, 8);
      else memcpy(out + 4 * lane, &small, 4);
    }
    first += lanes_of(*k);
  }
}

static void pay_up(uint32_t number) {
  int at = 0;
  while (at < owed_count && owed[at].number != number) at++;
  if (at == owed_count) end("nobody owes these totals");
  sent_chant *s = owed[at].s;
  for (int i = 0; i < sent_now; i++) {
    if (sent[i] != s) continue;
    needed();
    catch_up();
  }
  for (at = 0; owed[at].number != number;) at++;
  owed[at] = owed[--owed_count];
  const chant_info *info = &chant_infos[s->id];
  if (s->totals == NULL) {
    uint32_t *rounds = or_end(malloc(4 * s->job->total_count));
    if (!read_held(s->job->sums, (uint8_t *)rounds, 4 * s->job->total_count)) end(card_lost);
    add_up(info, rounds, s->job->total_count);
    free(rounds);
  } else {
    size_t size;
    uint8_t *to = totals_in(info, &size);
    memcpy(to, s->totals, size);
  }
  let_go_sent(s);
}

// ---- Lists as they were before a chant ----

static struct { uint32_t number; card_list *l; } *olds;
static int old_count, old_room;
static uint32_t old_number;

static card_list *old_list(uint32_t number) {
  for (int i = 0; i < old_count; i++)
    if (olds[i].number == number) return olds[i].l;
  return NULL;
}

static void drop_old(uint32_t number) {
  for (int i = 0; i < old_count; i++) {
    if (olds[i].number != number) continue;
    let_go_list(olds[i].l);
    olds[i] = olds[--old_count];
    return;
  }
}

static ptr old_word(const chant_info *info, uint32_t list) { return info->at + 4 * card_infos[info->first + list].old; }

static void drop_olds(const chant_info *info) { // those that a chant back takes, or would have taken
  for (uint32_t i = 0; i < info->count; i++)
    if (card_infos[info->first + i].old) drop_old(load32(old_word(info, i)));
}

static int keep_olds(const chant_info *back, card_list **lists, int count) {
  uint64_t size = 0;
  int before = old_count;
  for (int i = 0; i < old_count; i++) size += size_on_card(olds[i].l);
  for (uint32_t i = 0; i < back->count; i++) {
    const card_info *info = &card_infos[back->first + i];
    if (info->old == 0 || load32(old_word(back, i)) == 0) continue;
    ptr at = load32(back->at + 4 * info->word), data = load32(at + 8);
    uint32_t n = load32(at);
    card_list *from = NULL, *made = NULL;
    for (int k = 0; k < count; k++)
      if (is_list_of(lists[k], info, data, n)) from = lists[k];
    if (from == NULL) from = find_list(info, data, n);
    if (from == NULL) from = made = new_card_list(info, data, n, 1);
    card_list *old = new_card_list(info, 0, n, 0);
    size += size_on_card(old);
    int good = 1;
    if (from->held) {
      good = (old->held = copy_held(from->held, size_on_card(old))) != NULL;
    } else {
      const uint8_t *is = read_list(from, &old->data);
      if (old->data == NULL) old->data = block_copy(is, size_on_card(old));
    }
    let_go_list(made);
    if (!good || size > MOST_ON_CARD) {
      let_go_list(old);
      while (old_count > before) drop_old(olds[old_count - 1].number);
      return 0;
    }
    if (old_count == old_room) {
      old_room = 2 * old_room + 16;
      olds = or_end(realloc(olds, old_room * sizeof *olds));
    }
    if (++old_number == 0) old_number = 1;
    olds[old_count].number = old_number;
    olds[old_count++].l = old;
    store32(old_word(back, i), old_number);
  }
  return 1;
}

static void forgive_all(void) { // nobody will ask for these anymore
  while (owed_count > 0) let_go_sent(owed[--owed_count].s);
  while (old_count > 0) drop_old(olds[0].number);
}

// after_call is for when a call into the program has ended.
static void after_call(void) {
  catch_up();
  if (depth == 1) {
    needed();
    forgive_all();
  } else {
    fetch(0, ~0u); // the ritual underneath may be in the middle of using a list
  }
}

// ---- Chants ----

// are_apart reports whether no two lists share something that the rounds change. Then their
// order matters.
static int are_apart(const chant_info *info, card_list **lists) {
  for (uint32_t i = 0; i < info->count; i++) {
    const card_info *a = &card_infos[info->first + i];
    card_list *l = lists[i];
    if (!l->kind && a->write && !l->single) {
      if (l->n > 0 && share(l, NULL)) return 0;
      l->single = 1;
    }
    for (uint32_t k = 0; k < i; k++) {
      const card_info *b = &card_infos[info->first + k];
      if (a->old == 0 && b->old == 0 && (a->write || b->write) && l->n > 0 && (l == lists[k] || overlaps(l, lists[k]))) return 0;
    }
  }
  return 1;
}

// is_in_the_way reports whether a chant with these lists would need others to come back or to go.
static int is_in_the_way(const chant_info *info, card_list **lists) {
  uint64_t size = 0, copies = 0;
  for (uint32_t i = 0; i < info->count; i++) {
    for (int k = 0; k < card_count; k++) {
      card_list *m = card_lists[k];
      if (m != lists[i] && ((lists[i]->held == NULL && m->stale) || card_infos[info->first + i].write) && overlaps(lists[i], m)) return 1;
    }
    if (lists[i]->held == NULL) size += size_on_card(lists[i]);
  }
  for (int i = 0; i < card_count; i++) size += size_on_card(card_lists[i]);
  for (int i = 0; i < sent_now; i++)
    for (int k = 0; k < sent[i]->count; k++)
      if (sent[i]->job->lists[k].write) copies += size_on_card(sent[i]->lists[k]);
  return size > MOST_ON_CARD || copies > MOST_SENT_SIZE || sent_now >= MOST_SENT;
}

static int chant_on_card(int id, uint32_t count, int sure) {
  const chant_info *info = &chant_infos[id];
  if (chant_states[id].faults >= MOST_FAULTS) return 0;
  card_list **lists = or_end(calloc(info->count + 1, sizeof *lists));
  chant_job *job = or_end(calloc(1, sizeof *job));
  sent_chant *one = NULL;
  int done = 0, count_lists = info->count;
  *job = (chant_job){.code = info->code, .shader = &chant_shaders[id], .count = count, .input_count = info->words, .tape = info->tape};
  job->inputs = (uint32_t *)block_copy(ritual_memory + info->at, 4 * info->words);
  job->inputs[0] = 0;
  for (uint32_t i = 0; i < info->count; i++) {
    const card_info *l = &card_infos[info->first + i];
    ptr at = load32(info->at + 4 * l->word);
    if (at == 0) goto out;
    uint32_t n = load32(at);
    ptr data = load32(at + 8);
    if (l->old) {
      lists[i] = old_list(load32(old_word(info, i)));
      if (lists[i] == NULL) goto out;
      lists[i]->refs++;
      n = lists[i]->n;
    }
    job->inputs[l->word] = n;
    for (uint32_t d = 0; l->rank > 1 && d < l->rank; d++) job->inputs[l->word + 1 + d] = load32(at + 12 + 4 * d);
    if (l->old) continue;
    lists[i] = find_list(l, data, n);
    for (uint32_t k = 0; lists[i] == NULL && k < i; k++)
      if (is_list_of(lists[k], l, data, n)) lists[i] = lists[k];
    if (lists[i]) lists[i]->refs++;
    else lists[i] = new_card_list(l, data, n, 1);
  }
  if (!are_apart(info, lists)) goto out;
  for (uint32_t i = 0; i < info->alone_count; i++) {
    ptr alone = load32(info->at + 4 * card_alone[info->alone + i]);
    for (uint32_t k = 0; k < info->count; k++)
      for (uint32_t m = 0; !lists[k]->kind && lists[k]->places && m < lists[k]->n; m++)
        if (lists[k]->places[m] == alone) goto out;
  }
  job->later = sure && info->saved > 0 && chant_states[id].good >= 2 && !chant_states[id].wary;
  for (uint32_t i = 0; i < info->count; i++)
    if (lists[i]->n == 0) job->later = 0;
  if (sent_now > 0 && (!job->later || is_in_the_way(info, lists))) {
    int before = undone;
    catch_up();
    if (before != undone) { // the lists are other ones now
      for (uint32_t i = 0; i < info->count; i++) let_go_list(lists[i]);
      free(lists);
      free_job(job);
      return chant_on_card(id, count, sure);
    }
  }
  make_room(lists, info->count);
  for (const char *k = info->totals; *k; k++) job->total_count += lanes_of(*k);
  job->total_count *= count;
  job->totals = or_end(calloc(job->total_count + 1, 4));
  if (info->back && !keep_olds(&chant_infos[info->back], lists, info->count)) goto out;
  if (job->later) {
    one = or_end(calloc(1, sizeof *one));
    *one = (sent_chant){.refs = 1, .id = id, .job = job, .lists = lists, .count = info->count, .before = or_end(calloc(info->count + 1, sizeof *one->before))};
    one->save = block_copy(ritual_memory + info->save, info->saved);
    for (uint32_t i = 0; i < info->count; i++) one->before[i] = (list_state){lists[i]->held == NULL, lists[i]->stale, block_copy(lists[i]->changed, lists[i]->field_count)};
  }

  uint8_t **made = or_end(calloc(info->count + 1, sizeof *made));
  job->lists = or_end(calloc(info->count + 1, sizeof *job->lists));
  job->list_count = info->count;
  for (uint32_t i = 0; i < info->count; i++) {
    job_list *l = &job->lists[i];
    *l = (job_list){.held = lists[i]->held, .size = size_on_card(lists[i]), .write = card_infos[info->first + i].write};
    if (l->held == NULL) l->data = lists[i]->data ? lists[i]->data : read_list(lists[i], &made[i]);
  }
  // A chant without its way back would be of no use.
  done = (!info->back || compile(&chant_shaders[info->back], chant_library, chant_infos[info->back].code)) && run_chant(job);
  for (uint32_t i = 0; i < info->count; i++) free(made[i]);
  free(made);
  if (!done) {
    if (info->back) drop_olds(&chant_infos[info->back]);
    if (++chant_states[id].faults == MOST_FAULTS && !info->tape) {
      fflush(stdout);
      fprintf(stderr, "warning: a chant with @gpu now always runs on the processor: %s\n", job->fault
        ? "it does something that only the processor can deal with, such as an index beyond the end or a whole number over 2 billion"
        : "the graphics card could not do it");
    }
    goto out;
  }
  if (chant_states[id].ready) chant_states[id].good++;
  chant_states[id].ready = 1;
  for (uint32_t i = 0; i < info->count; i++) {
    if (card_infos[info->first + i].old) lists[i]->held = job->lists[i].held; // drop_olds is next
    else keep_list(lists[i], job->lists[i].held);
  }
  for (uint32_t i = 0; i < info->count; i++) {
    const card_info *l = &card_infos[info->first + i];
    if (l->write && l->old == 0) changed_on_card(lists[i], l);
  }
  for (uint32_t i = 0; i < info->count; i++)
    if (lists[i]->n == 0) drop_list(lists[i]); // its address says nothing
  if (job->sent) {
    for (uint32_t i = 0; i < info->count; i++) job->lists[i].held = lists[i]->held;
    sent[sent_now++] = one;
    if (job->total_count) owe(one);
    mark_cards();
    return 1;
  }
  add_up(info, job->totals, job->total_count);
out:
  mark_cards();
  if (one) {
    let_go_sent(one); // with all that is in it
  } else {
    for (int i = 0; i < count_lists; i++) let_go_list(lists[i]);
    free(lists);
    free_job(job);
  }
  return done;
}

// on_card_time is how long the card really takes. Without waiting, there is no trip there and back.
static double on_card_time(const chant_times *t, int later) {
  double x = least(t->card, t->cards);
  if (!later || t->needed) return x;
  return x > trip ? x - trip : 0;
}

static uint32_t uses_of(int id) {
  uint32_t all = 0;
  for (uint32_t i = 0; i < chant_infos[id].count; i++) all |= card_infos[chant_infos[id].first + i].uses;
  return all;
}

// together reports whether the card is faster if it does all chants that may have to do with
// the same lists. If the processor does one in between, everything has to come back.
static int together(int id) {
  if (!chant_states[id].group) {
    int *group = or_end(malloc(CHANTS * sizeof *group)), n = 1;
    uint32_t all = uses_of(id);
    group[0] = id;
    for (int more = 1; more;) {
      more = 0;
      for (int i = 0; i < CHANTS; i++) {
        int is_in = (uses_of(i) & all) == 0;
        for (int k = 0; k < n && !is_in; k++) is_in = group[k] == i;
        if (is_in) continue;
        group[n++] = i;
        all |= uses_of(i);
        more = 1;
      }
    }
    chant_states[id].group = group;
    chant_states[id].group_count = n;
  }
  double cpu = 0, card = 0;
  for (int k = 0; k < chant_states[id].group_count; k++) {
    int i = chant_states[id].group[k];
    const chant_times *t = chant_states[i].last;
    if (!t) continue;
    if (t->cpus < TRIES || t->cards < TRIES) return 0;
    if (least(t->card, TRIES) == INFINITY) continue;
    cpu += chant_states[i].calls * least(t->cpu, TRIES);
    card += chant_states[i].calls * on_card_time(t, chant_infos[i].saved > 0 && !chant_states[i].wary);
  }
  return card < cpu;
}

static int try_chant(int id, int done) {
  const chant_info *info = &chant_infos[id];
  uint32_t count = load32(info->at + 4);
  if (info->tape) {
    if (!done) { // the card has already done the way there
      last_chant = NULL;
      int good = chant_on_card(id, count, 0);
      drop_olds(info);
      if (!good) end("the graphics card failed on the way back of a gradient, or a round takes too many steps for it");
    } else { // nobody needs the way back
      drop_olds(info);
    }
    return 1;
  }
  if (done) {
    chant_times *t = &chant_states[id].times[chant_states[id].size];
    if (chant_states[id].started && t->cpus < TRIES) {
      // It made the card copy things back, which will have to go there again.
      t->cpu[t->cpus++] = ritual_env_now() - chant_states[id].start + copied_time - chant_states[id].copied;
    }
    chant_states[id].started = 0;
    return 0;
  }
  if (chant_states[id].faults >= MOST_FAULTS || !has_card() || (int32_t)count <= 0) return 0;
  if (ALWAYS_CARD) return chant_on_card(id, count, 1);
  if (info->along) { // the card did the chant before, so its time also has this one
    double start = ritual_env_now();
    last_chant = NULL;
    int good = chant_on_card(id, count, trial == NULL);
    if (trial) trial->card[trial->cards - 1] += ritual_env_now() - start;
    return good;
  }
  trial = NULL;
  chant_states[id].size = lround(2 * log2(count));
  chant_times *t = chant_states[id].last = &chant_states[id].times[chant_states[id].size];
  chant_states[id].calls++;
  int timed = t->cpus >= TRIES && t->cards >= TRIES;
  if (timed && least(t->cpu, TRIES) <= on_card_time(t, info->saved > 0 && !chant_states[id].wary) && (least(t->card, TRIES) == INFINITY || !together(id))) {
    last_chant = NULL;
    return 0;
  }
  chant_states[id].start = ritual_env_now();
  chant_states[id].started = 1;
  chant_states[id].copied = copied_time;
  if (!timed && t->cards >= TRIES) { // the card goes first, because it only gets the lists once
    last_chant = NULL;
    return 0;
  }
  int first = !chant_states[id].ready;
  if (!chant_on_card(id, count, timed)) {
    for (t->cards = 0; t->cards < TRIES; t->cards++) t->card[t->cards] = INFINITY;
    t->needed = 1;
    chant_states[id].start = ritual_env_now();
    chant_states[id].copied = copied_time;
    last_chant = NULL;
    return 0;
  }
  last_chant = NULL;
  if (t->cards < TRIES && !first) {
    double took = ritual_env_now() - chant_states[id].start;
    if (trip == 0 || took < trip) trip = took;
    t->card[t->cards++] = took;
    t->needed = 0;
    last_chant = trial = t;
  }
  return 1;
}

uint32_t ritual_env_gpu(uint32_t id, uint32_t step) {
  if (step == 2) {
    pay_up(id);
    return 0;
  }
  debt = 1;
  return id < facts.chants && try_chant(id, step) ? debt : 0;
}

void ritual_env_settle(uint32_t reads, uint32_t writes) { fetch(reads, writes); }

void ritual_env_look(ptr list, uint32_t bits) {
  if (!(bits & 4)) {
    current(list, (bits & 2) != 0);
    return;
  }
  card_list *l = list && card_count ? list_at(load32(list + 8)) : NULL; // nobody reads it anymore
  if (l == NULL) return;
  if (is_sent(l)) {
    catch_up();
    l = list_at(load32(list + 8));
  }
  if (l) drop_list(l);
  mark_cards();
}

// Lists that move; see movedOnCard in compiler/regions.go.
static void moved_on_card(ptr from, ptr to) {
  static ptr floor_;
  if (to == 0) { // everything from there on moves or goes
    catch_up();
    floor_ = from;
    for (int i = 0; i < card_count; i++) {
      card_list *l = card_lists[i];
      l->moves_to = 0;
      if (l->n == 0 || !((!l->kind && (l->at >= from || l->up > from)) || (l->kind == 'm' && l->at >= from))) continue;
      copy_back(l);
      drop_list(l);
      i--;
    }
    mark_cards();
  } else if (to == 1) { // it is over
    for (int i = 0; i < card_count; i++) {
      card_list *l = card_lists[i];
      if (!l->kind || l->at < floor_) continue;
      if (l->moves_to == 0) {
        drop_list(l);
        i--;
        continue;
      }
      l->up = l->up - l->low + l->moves_to;
      l->low = l->at = l->moves_to;
      l->moves_to = 0;
    }
    mark_cards();
  } else {
    for (int i = 0; i < card_count; i++)
      if (card_lists[i]->kind && card_lists[i]->at == from) card_lists[i]->moves_to = to;
  }
}

void ritual_env_moved(ptr from, ptr to) { moved_on_card(from, to); }

// ---- Operations on whole matrices ----

static work_class *class_of(double steps) { return &works.classes[lround(2 * log2(steps))]; }

enum { WORK_WORDS = 32, WORK_LISTS = 3, WORK_LEAST = 1 << 18 }; // steps from which on it may be worth the trouble

static int send_work(int id, uint32_t unneeded) {
  const work_info *info = &work_infos[id];
  catch_up();
  double start = ritual_env_now();
  work_job job = {.code = info->code, .shader = &work_shaders[id], .count = load32(info->at + 4), .cost = load32(info->at + 8), .input_count = WORK_WORDS};
  uint32_t inputs[WORK_WORDS];
  memcpy(inputs, ritual_memory + info->at, sizeof inputs);
  inputs[0] = 0;
  job.inputs = inputs;
  const card_info kind = {.kind = 'f', .uses = info->uses, .writes = info->uses};
  card_list *lists[8] = {0};
  int n_lists = info->lists, count = 0, done = 0;
  for (int i = 0; i < n_lists + (info->changes ? (int)info->changes : 1); i++) {
    ptr at = load32(info->at + 4 * (WORK_LISTS + i)), data = load32(at + 8);
    uint32_t n = load32(at);
    if (n == 0) goto out;
    card_list *l = NULL;
    if (i < n_lists + (int)info->changes) {
      l = find_list(&kind, data, n);
      for (int k = 0; l == NULL && k < count; k++)
        if (is_list_of(lists[k], &kind, data, n)) l = lists[k];
      for (int k = 0; l && i >= n_lists && k < count; k++)
        if (lists[k] == l) goto out; // a shader cannot have it twice
    }
    if (l) l->refs++;
    else l = new_card_list(&kind, data, n, 1);
    lists[count++] = l;
  }
  for (int i = 0; info->changes == 0 && i < card_count; i++) { // nobody needs what was there
    card_list *m = card_lists[i];
    int used = 0;
    for (int k = 0; k < count; k++) used |= lists[k] == m;
    if (used || !overlaps(lists[n_lists], m)) continue;
    drop_list(m);
    i--;
  }
  make_room(lists, count);
  job.list_count = count;
  for (int i = 0; i < count; i++) {
    uint8_t *unused;
    job.lists[i] = (job_list){.held = lists[i]->held, .size = size_on_card(lists[i]), .write = i >= n_lists};
    if (!lists[i]->held && (i < n_lists || info->changes)) job.lists[i].data = read_list(lists[i], &unused);
  }
  done = run_work(&job);
  if (done) {
    for (int i = 0; i < count; i++) keep_list(lists[i], job.lists[i].held);
    for (int i = n_lists; i < count; i++) lists[i]->stale = info->uses;
    for (int i = 0; i < n_lists; i++) {
      int again = !(unneeded >> i & 1);
      for (int k = 0; k < count; k++) again |= k != i && lists[k] == lists[i];
      if (!again) drop_list(lists[i]);
    }
    double steps = (double)job.count * job.cost;
    if (works.open_count == works.open_room) {
      works.open_room = 2 * works.open_room + 64;
      works.open = or_end(realloc(works.open, works.open_room * sizeof *works.open));
    }
    works.open[works.open_count].class = info->big && steps >= WORK_LEAST ? class_of(steps) : NULL;
    works.open[works.open_count++].steps = steps;
    works.spent += ritual_env_now() - start;
  }
  mark_cards();
out:
  for (int i = 0; i < count; i++) let_go_list(lists[i]);
  return done;
}

// See work in host/works.go.
uint32_t ritual_env_work(uint32_t id, uint32_t step) {
  if (step == 2) {
    if (works.class && works.class->cpus < TRIES) works.class->cpu[works.class->cpus++] = ritual_env_now() - works.start;
    works.class = NULL;
    works.refused = 0;
    return 0;
  }
  if (id >= WORKS || !has_card()) return 0;
  if (step & 1) return send_work(id, step >> 2);
  const work_info *info = &work_infos[id];
  int newer = 0;
  for (uint32_t i = 0; i < info->lists + info->changes; i++) {
    ptr at = load32(info->at + 4 * (WORK_LISTS + i));
    if (at == 0) continue;
    if (load32(at) == 0) return 0;
    card_list *l = list_at(load32(at + 8));
    newer = newer || (l && l->stale);
  }
  if (!info->big) return newer || (works.liked && load32(load32(info->at + 4 * WORK_LISTS)) >= WORK_LEAST);
  double steps = (double)load32(info->at + 4) * load32(info->at + 8);
  if (ALWAYS_CARD) return works.liked = 1;
  if (steps < WORK_LEAST) return newer;
  work_class *c = class_of(steps);
  works.liked = 1;
  if (c->waits < 4) return 1;
  if (c->cpus < TRIES) {
    works.class = c;
    works.start = ritual_env_now();
  } else if (least(c->card, c->cards) < least(c->cpu, TRIES)) {
    return 1;
  }
  works.refused = 1;
  works.liked = 0;
  return 0;
}

// ---- Multiplying ----

#if USES_CORES

static uint32_t with_card(ptr a, ptr panels, ptr c, uint32_t rows, uint32_t k, uint32_t cols) {
  uint8_t *out = ritual_memory + c;
  if (multiply(ritual_memory + a, ritual_memory + panels, (uint64_t)k * ((cols + 7) / 8) * 32, out, rows, k, cols)) return 1;
  memset(out, 0, (uint64_t)rows * cols * 4);
  return 0;
}

uint32_t ritual_env_cores(ptr a, ptr panels, ptr c, uint32_t rows, uint32_t k, uint32_t cols) {
  static struct { double took[2][TRIES]; int count[2]; } times[400]; // of the processor and of the card, for about as much work
  if (works.refused || !has_card()) return on_cores(a, panels, c, rows, k, cols, 0);
  if (ALWAYS_CARD) return with_card(a, panels, c, rows, k, cols) || on_cores(a, panels, c, rows, k, cols, 0);
  int size = lround(2 * log2((double)rows * k * cols));
  int *count = times[size].count, way;
  if (count[0] < TRIES || count[1] < TRIES) way = count[1] <= count[0];
  else way = least(times[size].took[1], TRIES) < least(times[size].took[0], TRIES);
  double start = ritual_env_now();
  if (way ? with_card(a, panels, c, rows, k, cols) : on_cores(a, panels, c, rows, k, cols, 1)) {
    if (count[way] < TRIES) times[size].took[way][count[way]++] = ritual_env_now() - start;
    return 1;
  }
  while (count[way] < TRIES) times[size].took[way][count[way]++] = INFINITY; // it cannot do this
  return way && on_cores(a, panels, c, rows, k, cols, 0);
}

#endif
#endif
