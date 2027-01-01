// A big multiplication of matrices on several cores; see also host/cores.go. The program
// has one memory for all of them here, so each thread calls the program's own "mm" for some
// rows at a time, until none are left.

#if USES_CORES

#ifndef _WIN32
#include <pthread.h>
#endif

extern void ritual_mm(ptr a, ptr panels, ptr c, uint32_t rows, uint32_t k, uint32_t cols, ptr room);

static int cores; // 0: as many as there are

#ifdef _WIN32
static SRWLOCK lock = SRWLOCK_INIT;
static CONDITION_VARIABLE begun = CONDITION_VARIABLE_INIT, ended = CONDITION_VARIABLE_INIT;
#define LOCK() AcquireSRWLockExclusive(&lock)
#define UNLOCK() ReleaseSRWLockExclusive(&lock)
#define WAIT(c) SleepConditionVariableSRW(&c, &lock, INFINITE, 0)
#define WAKE(c) WakeAllConditionVariable(&c)
#else
static pthread_mutex_t lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t begun = PTHREAD_COND_INITIALIZER, ended = PTHREAD_COND_INITIALIZER;
#define LOCK() pthread_mutex_lock(&lock)
#define UNLOCK() pthread_mutex_unlock(&lock)
#define WAIT(c) pthread_cond_wait(&c, &lock)
#define WAKE(c) pthread_cond_broadcast(&c)
#endif

static struct {
  ptr a, panels, c, room;
  uint32_t rows, k, cols, step;
  uint32_t next; // the first row that nobody has taken
  uint32_t round; // how many multiplications there were
  int busy;       // members that are still at it
} task;

static void take_rows(int member) {
  for (;;) {
    uint64_t from = __atomic_fetch_add(&task.next, task.step, __ATOMIC_RELAXED);
    if (from >= task.rows) return;
    uint32_t n = task.rows - from < task.step ? task.rows - from : task.step;
    ritual_mm(task.a + 4 * (uint32_t)from * task.k, task.panels, task.c + 4 * (uint32_t)from * task.cols, n, task.k, task.cols, task.room + 256 * member);
  }
}

#ifdef _WIN32
static DWORD WINAPI member(void *number) {
#else
static void *member(void *number) {
#endif
  for (uint32_t round = 0;;) {
    LOCK();
    while (task.round == round) WAIT(begun);
    round = task.round;
    UNLOCK();
    take_rows((int)(intptr_t)number);
    LOCK();
    if (--task.busy == 0) WAKE(ended);
    UNLOCK();
  }
  return 0;
}

static int start_member(int number) {
  void *name = (void *)(intptr_t)number;
#ifdef _WIN32
  HANDLE h = CreateThread(NULL, 1 << 20, member, name, STACK_SIZE_PARAM_IS_A_RESERVATION, NULL);
  if (h) CloseHandle(h);
  return h != NULL;
#else
  pthread_t t;
  return pthread_create(&t, NULL, member, name) == 0 && pthread_detach(t) == 0;
#endif
}

static int count_cores(void) {
#ifdef _WIN32
  SYSTEM_INFO info;
  GetSystemInfo(&info);
  int n = info.dwNumberOfProcessors;
#else
  int n = sysconf(_SC_NPROCESSORS_ONLN);
#endif
  return n < 1 ? 1 : n > 64 ? 64 : n;
}

// on_cores returns 0 if the program has to do it on its own. With one core it does, unless even_one.
static uint32_t on_cores(ptr a, ptr panels, ptr c, uint32_t rows, uint32_t k, uint32_t cols, int even_one) {
  static int others = -1; // threads besides this one
  if (others < 0) {
    if (cores == 0) cores = count_cores();
    for (others = 0; others + 1 < cores && start_member(others + 1);) others++;
  }
  if (others == 0 && !even_one) return 0;
  // Some rows more than once per core, because cores are not equally fast.
  uint32_t step = (rows / (others + 1) / 3 + 3) & ~3u;
  task.a = a, task.panels = panels, task.c = c, task.rows = rows, task.k = k, task.cols = cols;
  task.step = step < 4 ? 4 : step;
  task.next = 0;
  task.room = (ritual_alloc(256 * (others + 2)) + 255) & ~255u; // mm_into frees it
  LOCK();
  task.busy = others;
  task.round++;
  WAKE(begun);
  UNLOCK();
  take_rows(0);
  LOCK();
  while (task.busy > 0) WAIT(ended);
  UNLOCK();
  return 1;
}

#if !USES_CARD
uint32_t ritual_env_cores(ptr a, ptr panels, ptr c, uint32_t rows, uint32_t k, uint32_t cols) { return on_cores(a, panels, c, rows, k, cols, 0); }
#endif

#endif
