// What testdata/newest.rit summons.

#include "ritual.h"

void summoned_twice(ritual_float_list all) {
  for (uint32_t i = 0; i < all.count; i++) all.data[i] *= 2;
}

double summoned_grow(ritual_Dot_list all) {
  double sum = 0;
  for (uint32_t i = 0; i < all.count; i++) sum += all.data[i].size + all.data[i].hits;
  return sum;
}
