// What testdata/summoned.rit summons.

#include "ritual.h"
#include <stdio.h>
#include <string.h>

static int calls;

double summoned_numbers(double a, float b, float c, int32_t d, uint8_t e, int8_t f) { return a + b + c + d + e + f; }
int32_t summoned_half(int32_t x) { return x / 2; }
int summoned_not(int x) { return !x; }
int summoned_next(int c) { return c == Color_Red ? Color_Green : c == Color_Green ? Color_Blue : 7; }
int32_t summoned_calls(void) { return ++calls; }

const char *summoned_join(const char *a, const char *b) {
  char *out = ritual_room(strlen(a) + strlen(b) + 2);
  sprintf(out, "%s+%s", a, b);
  return out;
}

ritual_float3 summoned_cross(ritual_float3 a, ritual_float3 b) {
  return (ritual_float3){a.y * b.z - a.z * b.y, a.z * b.x - a.x * b.z, a.x * b.y - a.y * b.x};
}

ritual_float2 summoned_middle(ritual_float2_list all) {
  ritual_float2 sum = {0, 0};
  for (uint32_t i = 0; i < all.count; i++) sum.x += all.data[i].x / all.count, sum.y += all.data[i].y / all.count;
  return sum;
}

void summoned_twice(ritual_float_list all) {
  for (uint32_t i = 0; i < all.count; i++) all.data[i] *= 2;
}

ritual_number_list summoned_squares(double n) {
  ritual_number_list out = {n, ritual_room(n * sizeof(double))};
  for (uint32_t i = 0; i < out.count; i++) out.data[i] = (double)i * i;
  return out;
}

ritual_float_grid summoned_turned(ritual_float_grid m) {
  ritual_float_grid out = {m.count, ritual_room(m.count * sizeof(float)), {m.sizes[1], m.sizes[0]}};
  for (uint32_t y = 0; y < m.sizes[0]; y++)
    for (uint32_t x = 0; x < m.sizes[1]; x++) out.data[x * m.sizes[0] + y] = m.data[y * m.sizes[1] + x];
  return out;
}

ritual_words_list summoned_backwards(ritual_words_list all) {
  for (uint32_t i = 0; i < all.count / 2; i++) {
    const char *first = all.data[i];
    all.data[i] = all.data[all.count - 1 - i];
    all.data[all.count - 1 - i] = first;
  }
  return all;
}

ritual_Person summoned_older(ritual_Person p, double years) {
  p.age += years;
  for (uint32_t i = 0; i < p.pets.count; i++) p.pets.data[i].v_int += 1;
  return p;
}

double summoned_risky(double x) {
  if (x < 0) ritual_falter("less than nothing: é😈");
  return x;
}

void summoned_bad(void) { ritual_falter("this was too much"); }

const char *summoned_slowly(const char *name, ritual_thuth_list which) {
  char *out = ritual_room(strlen(name) + 40);
  sprintf(out, "%s %u %d", name, which.count, which.data[which.count - 1]);
  if (*name == '!') ritual_falter("no");
  return out;
}

ritual_float3 summoned_up(double by) { return (ritual_float3){1, 2, by}; }
void summoned_note(const char *what) { printf("noted: %s\n", what); }
