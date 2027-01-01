// For rituals that are written in C; native/summon.go writes the rest for each program.

typedef struct room { struct room *next; max_align_t data[]; } room;

static room *rooms; // what the function that runs has asked for
static text why_not; // what it falters with
static int faltered;

void *ritual_room(size_t size) {
  if (size > SIZE_MAX / 2) end("RuntimeError: out of memory");
  room *r = or_end(calloc(1, sizeof *r + size + 1));
  r->next = rooms;
  rooms = r;
  return r->data;
}

static void free_rooms(room *r) {
  while (r) {
    room *next = r->next;
    free(r);
    r = next;
  }
}

static void empty_room(void) {
  free_rooms(rooms);
  rooms = NULL;
}

static void add_from_c(text *to, const char *s) {
  if (s == NULL) return;
  if (!is_utf8((const uint8_t *)s, strlen(s))) end("RuntimeError: a summoned ritual gave words that are not UTF-8");
  add(to, s);
}

void ritual_falter(const char *why) {
  faltered = 1;
  why_not.count = 0;
  add_from_c(&why_not, why);
}

static const char *give_words(ptr words) {
  bytes b = utf8_of(units_of(words), load32(words));
  char *out = ritual_room(b.size);
  if (b.size) memcpy(out, b.bytes, b.size);
  free(b.bytes);
  return out;
}

static ptr take_words(const char *s) {
  text t = {0};
  add_from_c(&t, s);
  return finish(&t);
}

// has_faltered tells the program so. If it does not expect that, this is the end.
static int has_faltered(int expected) {
  if (!faltered) return 0;
  faltered = 0;
  ptr why = finish(&why_not);
  if (!expected) {
    fflush(stdout);
    print(stderr, why);
    end("");
  }
  falter(why);
  return 1;
}

// The function of a distant ritual has run already. The program gets to know when it waits.
static void summoned_later(const void *result, size_t size, void (*finisher)(job *, uint8_t *), int falters, ptr leaf) {
  job *j = or_end(calloc(1, sizeof *j));
  j->finish = finisher;
  j->falters = falters;
  j->failed = faltered;
  j->why = why_not;
  why_not = (text){0};
  faltered = 0;
  if (size) j->result_in_c = memcpy(or_end(malloc(size)), result, size);
  j->room = rooms;
  rooms = NULL;
  add_timer(0, leaf, j);
}
