// What a program takes when it starts, depending on what it does; and what it leaves.

#ifdef _WIN32
#define SAME(a, b) (wcscmp(a, L##b) == 0)
#else
#define SAME(a, b) (strcmp(a, b) == 0)
#endif

#define OPTIONS (USES_FILES || USES_PICTURES || USES_CORES)

static const char takes[] = ""
#if USES_FILES
  " -files folder [-readonly]"
#endif
#if USES_PICTURES
  " [-picture out.png]"
#endif
#if USES_CORES
  " [-cores n]"
#endif
;

static _Noreturn void explain(const char *why) {
  char out[300];
  snprintf(out, sizeof out, "%s:%s", why, takes);
  end(out);
}

static void read_options(int count, letter **given) {
  for (int i = 1; i < count; i++) {
    letter *next = i + 1 < count ? given[i + 1] : NULL;
    (void)next;
#if USES_FILES
    if (SAME(given[i], "-files") && next) {
      use_folder(next);
      i++;
      continue;
    }
    if (SAME(given[i], "-readonly")) {
      read_only = 1;
      continue;
    }
#endif
#if USES_PICTURES
    if (SAME(given[i], "-picture") && next) {
      size_t n = 0;
      while (next[n]) n++;
      if (n > 4 && next[n - 4] == '.' && (next[n - 3] | 32) == 'p' && (next[n - 2] | 32) == 'n' && (next[n - 1] | 32) == 'g') {
        picture_path = next;
        i++;
        continue;
      }
    }
#endif
#if USES_CORES
    if (SAME(given[i], "-cores") && next) {
      int n = 0;
      for (const letter *c = next; *c && n >= 0; c++) n = *c >= '0' && *c <= '9' && n < 1000 ? 10 * n + *c - '0' : -1;
      if (n > 0) {
        cores = n > 64 ? 64 : n;
        i++;
        continue;
      }
    }
#endif
    explain("this program takes");
  }
#if USES_FILES
  if (root_folder == NULL) explain("this program uses files, so it has to know where");
#endif
}

static void leave_picture(void) {
#if USES_PICTURES
  if (!has_beheld) return;
  if (picture_path == NULL) {
    fflush(stdout);
    fputs("warning: this shows a picture; to keep the last one, use -picture out.png\n", stderr);
    return;
  }
  bytes file = to_png(&beheld);
#ifdef _WIN32
  FILE *f = _wfopen(picture_path, L"wb");
#else
  FILE *f = fopen(picture_path, "wb");
#endif
  int good = f && fwrite(file.bytes, 1, file.size, f) == file.size;
  if (f && fclose(f) != 0) good = 0;
  if (!good) end("the picture could not be written");
#endif
}
