// read, write, erase and list, inside of one folder that whoever starts the program
// chooses: program -files folder [-readonly]. realm/files.go does the same, in Go.
//
// Nothing outside of that folder can be reached: names are cleaned first, and links in
// it are not followed.

#define MOST_BYTES (16u << 20) // of a single file

enum { READ, WRITE, ERASE, LISTING }; // as in native/tables.go

typedef struct job {
  int what;
  text given;   // the path, as it is in the program
  char *path;   // the same in UTF-8
  bytes data;   // to write, or what was read
  text why;     // not empty if it went wrong
  uint32_t result; // type
  int falters;
  picture seen; // what was read, if that is for a vision
  // For rituals in C; see summon.c.
  void (*finish)(struct job *, uint8_t *);
  void *result_in_c;
  struct room *room;
  int failed;
} job;

static void free_rooms(struct room *r);

static int read_only;

#ifdef _WIN32
typedef wchar_t letter;
#else
typedef char letter;
#endif
static letter *root_folder; // without a slash at its end

static void drop_job(job *j) {
  if (j == NULL) return;
  free(j->given.units);
  free(j->path);
  free(j->data.bytes);
  free(j->why.units);
  free(j->seen.rgba);
  free(j->result_in_c);
  free_rooms(j->room);
  free(j);
}

static void add_utf8(bytes *to, uint32_t c) {
  if (c < 0x80) {
    *more_bytes(to, 1) = c;
    return;
  }
  int n = c < 0x800 ? 2 : c < 0x10000 ? 3 : 4;
  uint8_t *b = more_bytes(to, n);
  for (int i = n - 1; i > 0; i--, c >>= 6) b[i] = 0x80 | (c & 63);
  b[0] = (0xf00 >> n & 0xff) | c;
}

static bytes utf8_of(const uint16_t *units, size_t n) {
  bytes b = {0};
  for (size_t i = 0; i < n;) add_utf8(&b, code_at(units, n, &i));
  return b;
}

// is_utf8 also says no to what is longer than it has to be, and to halves of pairs.
static int is_utf8(const uint8_t *b, size_t n) {
  for (size_t i = 0; i < n;) {
    uint8_t c = b[i];
    int more = c < 0x80 ? 0 : c >= 0xc2 && c < 0xe0 ? 1 : c >= 0xe0 && c < 0xf0 ? 2 : c >= 0xf0 && c < 0xf5 ? 3 : -1;
    if (more < 0 || i + more >= n) return 0;
    for (int k = 1; k <= more; k++)
      if ((b[i + k] & 0xc0) != 0x80) return 0;
    if ((c == 0xe0 && b[i + 1] < 0xa0) || (c == 0xed && b[i + 1] >= 0xa0) || (c == 0xf0 && b[i + 1] < 0x90) || (c == 0xf4 && b[i + 1] >= 0x90)) return 0;
    i += more + 1;
  }
  return 1;
}

static int bad(job *j, const char *why) {
  j->why.count = 0;
  add_units(&j->why, j->given.units, j->given.count);
  add(&j->why, ": ");
  add(&j->why, why);
  return 0;
}

// clean_name makes a relative path that never leads out of the folder. It is "" for the
// folder itself.
static int clean_name(job *j, char **out) {
  for (const uint8_t *c = (uint8_t *)j->path; *c; c++)
    if (*c < ' ' || strchr("\\:*?\"<>|", *c)) return bad(j, "this path has characters that are not allowed");
  size_t n = 0;
  char *name = or_end(malloc(strlen(j->path) + 2));
  for (const char *s = j->path; *s;) {
    size_t part = strcspn(s, "/");
    if (part == 2 && s[0] == '.' && s[1] == '.') {
      while (n > 0 && name[--n] != '/') {}
    } else if (part > 0 && !(part == 1 && s[0] == '.')) {
      if (n > 0) name[n++] = '/';
      memcpy(name + n, s, part);
      n += part;
    }
    s += part;
    if (*s) s++;
  }
  name[n] = 0;
  for (size_t i = 0; i < n; i++)
    if ((name[i] == '.' || name[i] == ' ') && (name[i + 1] == '/' || name[i + 1] == 0)) { // Windows would drop these
      free(name);
      return bad(j, "a name cannot end with a dot or space");
    }
  *out = name;
  return 1;
}

// ---- What differs between systems ----

enum { ABSENT, NORMAL, FOLDER, LINK, UNKNOWN };

#ifdef _WIN32

static const char *system_error(void) {
  static char out[1024];
  wchar_t wide[300];
  DWORD code = GetLastError(), how = FORMAT_MESSAGE_FROM_SYSTEM | FORMAT_MESSAGE_IGNORE_INSERTS;
  DWORD n = FormatMessageW(how, NULL, code, MAKELANGID(LANG_ENGLISH, SUBLANG_ENGLISH_US), wide, 300, NULL);
  if (n == 0) n = FormatMessageW(how, NULL, code, 0, wide, 300, NULL);
  while (n > 0 && (wide[n - 1] == '\n' || wide[n - 1] == '\r')) n--;
  int size = WideCharToMultiByte(CP_UTF8, 0, wide, n, out, sizeof out - 1, NULL, NULL);
  if (size == 0) size = snprintf(out, sizeof out, "error %lu", code);
  out[size] = 0;
  return out;
}

static int is_device_name(const char *part, size_t base) {
  static const char *const known[] = {"CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$"};
  for (int i = 0; i < 6; i++)
    if (strlen(known[i]) == base && _strnicmp(part, known[i], base) == 0) return 1;
  if (base < 4 || (_strnicmp(part, "COM", 3) != 0 && _strnicmp(part, "LPT", 3) != 0)) return 0;
  if (base == 4) return part[3] >= '1' && part[3] <= '9';
  return base == 5 && (memcmp(part + 3, "\xc2\xb9", 2) == 0 || memcmp(part + 3, "\xc2\xb2", 2) == 0 || memcmp(part + 3, "\xc2\xb3", 2) == 0);
}

// The name of a device, such as NUL, is none of a file. With something behind it, as in
// nul.txt, it depends on the version of Windows: since 11, that is a file.
static int is_device(const char *part, size_t n) {
  size_t base = 0;
  while (base < n && part[base] != '.') base++;
  while (base > 0 && part[base - 1] == ' ') base--;
  if (!is_device_name(part, base)) return 0;
  if (base == n) return 1;
  ULONG(NTAPI *ask)(PCWSTR) = (void *)GetProcAddress(GetModuleHandleW(L"ntdll.dll"), "RtlIsDosDeviceName_U");
  letter name[256];
  int length = MultiByteToWideChar(CP_UTF8, 0, part, n < 255 ? (int)n : 255, name, 255); // no file has a longer one
  name[length] = 0;
  return !ask || ask(name) != 0;
}

static int is_link(DWORD attributes, DWORD tag) { return (attributes & FILE_ATTRIBUTE_REPARSE_POINT) && IsReparseTagNameSurrogate(tag); }

static int look_at(const letter *path, uint64_t *size) {
  WIN32_FILE_ATTRIBUTE_DATA a;
  if (!GetFileAttributesExW(path, GetFileExInfoStandard, &a)) {
    DWORD e = GetLastError();
    return e == ERROR_FILE_NOT_FOUND || e == ERROR_PATH_NOT_FOUND ? ABSENT : UNKNOWN;
  }
  if (a.dwFileAttributes & FILE_ATTRIBUTE_REPARSE_POINT) {
    WIN32_FIND_DATAW f;
    HANDLE h = FindFirstFileW(path, &f);
    if (h == INVALID_HANDLE_VALUE) return UNKNOWN;
    FindClose(h);
    if (is_link(f.dwFileAttributes, f.dwReserved0)) return LINK;
  }
  *size = (uint64_t)a.nFileSizeHigh << 32 | a.nFileSizeLow;
  return a.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY ? FOLDER : NORMAL;
}

static letter *system_path(const char *name) {
  size_t root = wcslen(root_folder), n = strlen(name);
  letter *out = or_end(malloc((root + n + 2) * sizeof *out));
  wcscpy(out, root_folder);
  if (n == 0) return out;
  out[root] = '\\';
  int size = MultiByteToWideChar(CP_UTF8, 0, name, -1, out + root + 1, n + 1);
  if (size == 0) out[root + 1] = 0;
  for (letter *c = out + root; *c; c++)
    if (*c == '/') *c = '\\';
  return out;
}

static FILE *open_file(const letter *path) { return _wfopen(path, L"rb"); }

// new_file makes a file, unless there is one.
static FILE *new_file(const letter *path, int *is_there) {
  HANDLE h = CreateFileW(path, GENERIC_WRITE, 0, NULL, CREATE_NEW, FILE_ATTRIBUTE_NORMAL, NULL);
  *is_there = h == INVALID_HANDLE_VALUE && GetLastError() == ERROR_FILE_EXISTS;
  return h == INVALID_HANDLE_VALUE ? NULL : _fdopen(_open_osfhandle((intptr_t)h, _O_BINARY), "wb");
}

static int make_folder(const letter *path) { return CreateDirectoryW(path, NULL) || GetLastError() == ERROR_ALREADY_EXISTS; }
static int put_in_place(const letter *from, const letter *to) { return MoveFileExW(from, to, MOVEFILE_REPLACE_EXISTING); }
static int remove_file(const letter *path) { return DeleteFileW(path); }

#else

static const char *system_error(void) {
  static char out[256];
  snprintf(out, sizeof out, "%s", strerror(errno));
  out[0] = tolower(out[0]);
  return out;
}

static int is_device(const char *part, size_t n) { return 0; }

static int look_at(const letter *path, uint64_t *size) {
  struct stat s;
  if (lstat(path, &s) != 0) return errno == ENOENT ? ABSENT : UNKNOWN;
  *size = s.st_size;
  return S_ISDIR(s.st_mode) ? FOLDER : S_ISREG(s.st_mode) ? NORMAL : LINK;
}

static letter *system_path(const char *name) {
  letter *out = or_end(malloc(strlen(root_folder) + strlen(name) + 2));
  sprintf(out, *name ? "%s/%s" : "%s%s", root_folder, name);
  return out;
}

static FILE *open_file(const letter *path) { return fopen(path, "rb"); }

static FILE *new_file(const letter *path, int *is_there) {
  int f = open(path, O_WRONLY | O_CREAT | O_EXCL, 0600);
  *is_there = f < 0 && errno == EEXIST;
  return f < 0 ? NULL : fdopen(f, "wb");
}

static int make_folder(const letter *path) { return mkdir(path, 0755) == 0 || errno == EEXIST; }
static int put_in_place(const letter *from, const letter *to) { return rename(from, to) == 0; }
static int remove_file(const letter *path) { return unlink(path) == 0; }

#endif

// ---- What programs can do ----

// locate finds out what a name is. Every folder on the way has to be a real one.
static int locate(job *j, char *name, int *is, uint64_t *size) {
  for (const char *s = name; *s;) {
    size_t part = strcspn(s, "/");
    if (is_device(s, part)) return bad(j, "this name is not allowed");
    s += part;
    if (*s) s++;
  }
  size_t at = 0;
  do {
    size_t part = strcspn(name + at, "/");
    at += part;
    char after = name[at];
    name[at] = 0;
    letter *path = system_path(name);
    *is = look_at(path, size);
    if (*is == UNKNOWN) bad(j, system_error());
    free(path);
    const char *wrong = *is == LINK ? " is a link" : after && *is == NORMAL ? " is not a folder" : NULL;
    if (wrong) {
      bad(j, name);
      add(&j->why, wrong);
    }
    name[at] = after;
    if (*is == UNKNOWN || wrong) return 0;
    if (*is == ABSENT || !after) return 1;
    at++;
  } while (1);
}

static int read_file(job *j, const letter *path, uint64_t size) {
  if (size > MOST_BYTES) return bad(j, "too large");
  FILE *f = open_file(path);
  if (f == NULL) return bad(j, system_error());
  char part[65536];
  for (size_t n; (n = fread(part, 1, sizeof part, f)) > 0 && j->data.size <= MOST_BYTES;) memcpy(more_bytes(&j->data, n), part, n);
  int failed = ferror(f);
  if (failed) bad(j, system_error());
  fclose(f);
  if (failed) return 0;
  if (j->data.size > MOST_BYTES) return bad(j, "too large"); // it has grown since
  if (types[j->result].kind == T_WORDS && !is_utf8(j->data.bytes, j->data.size)) return bad(j, "is not text");
  if (is_vision(&types[j->result])) {
    const char *why = read_picture(j->data.bytes, j->data.size, &j->seen);
    if (why) {
      j->seen.rgba = NULL;
      return bad(j, why);
    }
  }
  return 1;
}

static int write_file(job *j, char *name) {
  if (j->data.size > MOST_BYTES) return bad(j, "too large");
  size_t folder = 0;
  for (size_t i = 0; name[i]; i++) {
    if (name[i] != '/') continue;
    folder = i + 1;
    name[i] = 0;
    letter *path = system_path(name);
    name[i] = '/';
    int made = make_folder(path);
    if (!made) bad(j, system_error());
    free(path);
    if (!made) return 0;
  }
  // A new file is written and then put in place, so that a crash leaves the old one intact.
  char *other = or_end(malloc(folder + 40));
  letter *path = system_path(name), *fresh = NULL;
  FILE *f = NULL;
  int is_there = 1;
  for (int tries = 0; is_there && tries < 100; tries++) {
    memcpy(other, name, folder);
    snprintf(other + folder, 40, ".ritual-%.0f", ritual_Math_random() * 1e15);
    free(fresh);
    fresh = system_path(other);
    f = new_file(fresh, &is_there);
  }
  int good = f != NULL;
  if (!good) bad(j, system_error());
  if (good && j->data.size && fwrite(j->data.bytes, 1, j->data.size, f) != j->data.size) good = bad(j, system_error());
  if (f && fclose(f) != 0 && good) good = bad(j, system_error());
  if (good && !put_in_place(fresh, path)) good = bad(j, system_error());
  if (f && !good) remove_file(fresh);
  free(other);
  free(path);
  free(fresh);
  return good;
}

static int by_bytes(const void *a, const void *b) { return strcmp(*(char *const *)a, *(char *const *)b); }

// The names end with a zero each, one after the other in j->data.
static void add_name(bytes *to, const char *name, int is_folder) {
  size_t n = strlen(name);
  uint8_t *b = more_bytes(to, n + is_folder + 1);
  memcpy(b, name, n);
  if (is_folder) b[n] = '/';
  b[n + is_folder] = 0;
}

static int is_ours(const char *name) { return strncmp(name, ".ritual-", 8) == 0; }

static int list_folder(job *j, const letter *path) {
  bytes all = {0};
#ifdef _WIN32
  letter *every = or_end(malloc((wcslen(path) + 3) * sizeof *every));
  wcscpy(every, path);
  wcscat(every, L"\\*");
  WIN32_FIND_DATAW f;
  HANDLE h = FindFirstFileW(every, &f);
  free(every);
  if (h == INVALID_HANDLE_VALUE) {
    if (GetLastError() != ERROR_FILE_NOT_FOUND) return bad(j, system_error());
  } else {
    do {
      bytes name = utf8_of((uint16_t *)f.cFileName, wcslen(f.cFileName));
      *more_bytes(&name, 1) = 0;
      char *s = (char *)name.bytes;
      int is_folder = (f.dwFileAttributes & FILE_ATTRIBUTE_DIRECTORY) != 0;
      if (strcmp(s, ".") != 0 && strcmp(s, "..") != 0 && !is_link(f.dwFileAttributes, f.dwReserved0) && (is_folder || !is_ours(s))) add_name(&all, s, is_folder);
      free(s);
    } while (FindNextFileW(h, &f));
    FindClose(h);
  }
#else
  DIR *d = opendir(path);
  if (d == NULL) return bad(j, system_error());
  for (struct dirent *e; (e = readdir(d)) != NULL;) {
    if (strcmp(e->d_name, ".") == 0 || strcmp(e->d_name, "..") == 0) continue;
    struct stat s;
    if (fstatat(dirfd(d), e->d_name, &s, AT_SYMLINK_NOFOLLOW) != 0) continue;
    int is_folder = S_ISDIR(s.st_mode);
    if (is_folder || (S_ISREG(s.st_mode) && !is_ours(e->d_name))) add_name(&all, e->d_name, is_folder);
  }
  closedir(d);
#endif
  size_t count = 0;
  for (size_t i = 0; i < all.size; i++) count += all.bytes[i] == 0;
  char **sorted = or_end(malloc((count + 1) * sizeof *sorted));
  for (size_t i = 0, k = 0; k < count; k++, i += strlen((char *)all.bytes + i) + 1) sorted[k] = (char *)all.bytes + i;
  qsort(sorted, count, sizeof *sorted, by_bytes);
  for (size_t k = 0; k < count; k++) add_name(&j->data, sorted[k], 0);
  free(sorted);
  free(all.bytes);
  return 1;
}

// work does a job, and returns 0 if it went wrong.
static int work(job *j) {
  char *name;
  if (j->failed) return 0;
  if (!clean_name(j, &name)) return 0;
  int is, good = 0;
  uint64_t size = 0;
  if (read_only && (j->what == WRITE || j->what == ERASE)) {
    bad(j, "these files are read-only");
  } else if (locate(j, name, &is, &size)) {
    letter *path = system_path(name);
    if (is == ABSENT && j->what != WRITE) bad(j, "not found");
    else if (j->what == LISTING) good = is == FOLDER ? list_folder(j, path) : bad(j, "is not a folder");
    else if (is == FOLDER) bad(j, "is a folder");
    else if (j->what == READ) good = read_file(j, path, size);
    else if (j->what == WRITE) good = write_file(j, name);
    else good = remove_file(path) ? 1 : bad(j, system_error());
    free(path);
  }
  free(name);
  return good;
}

// ---- Between programs and files ----

static ptr words_of_utf8(const uint8_t *b, size_t n) {
  text t = {0};
  more(&t, n);
  const char *s = (const char *)b;
  while (s < (const char *)b + n) add_code(&t, next_code(&s));
  return finish(&t);
}

// The same as in realm/artifacts.go.
static const char *media_type(const char *name) {
  static const char *const known[][2] = {
    {".txt", "text/plain; charset=utf-8"}, {".md", "text/markdown; charset=utf-8"}, {".rit", "text/plain; charset=utf-8"},
    {".html", "text/html; charset=utf-8"}, {".htm", "text/html; charset=utf-8"}, {".css", "text/css; charset=utf-8"},
    {".js", "text/javascript; charset=utf-8"}, {".mjs", "text/javascript; charset=utf-8"}, {".wasm", "application/wasm"},
    {".json", "application/json"}, {".toml", "application/toml"}, {".csv", "text/csv; charset=utf-8"}, {".xml", "application/xml"},
    {".png", "image/png"}, {".jpg", "image/jpeg"}, {".jpeg", "image/jpeg"}, {".gif", "image/gif"}, {".webp", "image/webp"},
    {".avif", "image/avif"}, {".svg", "image/svg+xml"}, {".ico", "image/x-icon"}, {".bmp", "image/bmp"},
    {".mp3", "audio/mpeg"}, {".wav", "audio/wav"}, {".ogg", "audio/ogg"}, {".mp4", "video/mp4"}, {".webm", "video/webm"},
    {".pdf", "application/pdf"}, {".zip", "application/zip"}, {".gz", "application/gzip"},
    {".woff", "font/woff"}, {".woff2", "font/woff2"}, {".ttf", "font/ttf"},
  };
  const char *dot = strrchr(name, '.');
  for (size_t i = 0; dot && i < sizeof known / sizeof *known; i++) {
    const char *a = dot, *b = known[i][0];
    while (*a && tolower((unsigned char)*a) == *b) a++, b++;
    if (*a == 0 && *b == 0) return known[i][1];
  }
  return "application/octet-stream";
}

static void put_field(ptr at, const type *t, const char *name, ptr v) {
  uint64_t wide = v;
  memcpy((uint8_t *)place_of(t, at, name), &wide, 8);
}

// outcome makes a value of what a job has found.
static ptr outcome(job *j) {
  const type *t = &types[j->result];
  switch (t->kind) {
  case T_WORDS:
    return words_of_utf8(j->data.bytes, j->data.size);
  case T_PACKED:
    return new_list(t, j->data.size, j->data.bytes, j->data.size);
  case T_ARCHETYPE: {
    if (is_vision(t)) return vision_of(&j->seen, t);
    char *name;
    clean_name(j, &name); // it was fine before
    char *last = strrchr(name, '/');
    last = last ? last + 1 : name;
    ptr made = room_for(t->size);
    put_field(made, t, "name", words_of_utf8((uint8_t *)last, strlen(last)));
    put_field(made, t, "type", words(media_type(last)));
    put_field(made, t, "bytes", new_list(type_of(t, "bytes"), j->data.size, j->data.bytes, j->data.size));
    free(name);
    return made;
  }
  case T_LIST: {
    uint32_t count = 0;
    for (size_t i = 0; i < j->data.size; i++) count += j->data.bytes[i] == 0;
    bytes all = {0};
    for (size_t i = 0; i < j->data.size;) {
      size_t n = strlen((char *)j->data.bytes + i);
      put_value(more_bytes(&all, 8), words_of_utf8(j->data.bytes + i, n));
      i += n + 1;
    }
    ptr list = new_list(t, count, all.bytes, all.size);
    free(all.bytes);
    return list;
  }
  }
  return 0;
}

static job *new_job(int what, ptr path, ptr data, uint32_t data_type, uint32_t result, int falters) {
  job *j = or_end(calloc(1, sizeof *j));
  j->what = what;
  j->result = result;
  j->falters = falters;
  add_words(&j->given, path);
  bytes p = utf8_of(j->given.units, j->given.count);
  for (size_t i = 0; i < p.size; i++)
    if (p.bytes[i] == 0) p.bytes[i] = '\n'; // neither is allowed, but this is not the end
  *more_bytes(&p, 1) = 0;
  j->path = (char *)p.bytes;
  const type *t = &types[data_type];
  if (t->kind >= T_WORDS) look_up(data, data_type);
  if (is_vision(t)) {
    const char *why = write_picture(data, t, j->path, &j->data);
    if (why) {
      bad(j, why);
      j->failed = 1;
    }
    return j;
  }
  if (t->kind == T_ARCHETYPE) {
    data = get(place_of(t, data, "bytes"));
    t = type_of(t, "bytes");
  }
  if (t->kind == T_WORDS) {
    j->data = utf8_of(units_of(data), load32(data));
  } else if (t->kind == T_PACKED) {
    uint32_t n = load32(data);
    if (n) memcpy(more_bytes(&j->data, n), ritual_memory + load32(data + 8), n);
  }
  return j;
}

// Not every program looks for what went wrong; then it ends.
static ptr reason(job *j) {
  ptr why = finish(&j->why);
  if (j->falters) return why;
  fflush(stdout);
  print(stderr, why);
  end("");
}

ptr ritual_file_now(int what, ptr path, ptr data, uint32_t data_type, uint32_t result, int falters) {
  job *j = new_job(what, path, data, data_type, result, falters);
  ptr out = 0;
  if (work(j)) out = outcome(j);
  else falter(reason(j));
  drop_job(j);
  return out;
}

// What is summoned as distant gets its turn when the program waits.
void ritual_file_later(int what, ptr path, ptr data, uint32_t data_type, uint32_t result, int falters, ptr leaf) {
  add_timer(0, leaf, new_job(what, path, data, data_type, result, falters));
}

// finish_job fills in the frame of a distant one.
static void finish_job(job *j, ptr leaf) {
  if (j->finish && !j->failed) {
    uint64_t slot[2] = {0};
    j->finish(j, (uint8_t *)slot);
    memcpy(ritual_memory + leaf + RESULT, slot, 16);
    store32(leaf + STATUS, 1);
  } else if (work(j)) {
    ptr v = outcome(j);
    store32(leaf + RESULT, v);
    store32(leaf + STATUS, 1);
  } else {
    store32(leaf + WHY, reason(j));
    store32(leaf + STATUS, 2);
  }
  drop_job(j);
}

#ifdef _WIN32
static void use_folder(const letter *folder) {
  letter full[32768];
  DWORD n = GetFullPathNameW(folder, 32000, full, NULL);
  DWORD a = n ? GetFileAttributesW(full) : INVALID_FILE_ATTRIBUTES;
  if (a == INVALID_FILE_ATTRIBUTES || !(a & FILE_ATTRIBUTE_DIRECTORY)) end("-files needs a folder that exists");
  while (n > 0 && full[n - 1] == '\\') full[--n] = 0;
  // With this in front, Windows takes names as they are, and they may be long.
  const letter *front = wcsncmp(full, L"\\\\?\\", 4) == 0 ? L"" : wcsncmp(full, L"\\\\", 2) == 0 ? L"\\\\?\\UNC" : L"\\\\?\\";
  root_folder = or_end(malloc((n + 16) * sizeof *root_folder));
  wcscpy(root_folder, front);
  wcscat(root_folder, full + (wcscmp(front, L"\\\\?\\UNC") == 0 ? 1 : 0));
}
#else
static void use_folder(const letter *folder) {
  root_folder = realpath(folder, NULL);
  struct stat s;
  if (root_folder == NULL || stat(root_folder, &s) != 0 || !S_ISDIR(s.st_mode)) end("-files needs a folder that exists");
  if (strcmp(root_folder, "/") == 0) root_folder[0] = 0;
}
#endif
