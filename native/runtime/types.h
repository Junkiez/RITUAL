// What the types of a program look like in its memory. native/tables.go writes the
// tables themselves, for each program.
//
//   words      [length] units of UTF-16
//   lists      [length] [room] [address of the elements], and for a grid its sizes
//   archetypes one field after the other, 8 bytes each, or 16 for a float3 or float4.
//              In front of one that belongs to a spirit are 8 more, with its tag.
//   float2...  have no address of their own: they are right inside of what has them

#include <stdint.h>

enum {
  T_NOTHING,
  T_NUMBER, T_FLOAT, T_HALF, T_INT, T_BYTE, T_TINY, // all are doubles, except in packed lists
  T_THUTH, T_GLYPH,
  T_VEC,
  // From here on, a value is an address:
  T_WORDS,
  T_PACKED, // a list or grid of small numbers
  T_LIST,   // of anything else
  T_ARCHETYPE,
  T_SPIRIT,
  T_FRAME,
};

enum { T_PLAIN, T_TOME, T_ARTIFACT }; // how an archetype looks as words

typedef struct {
  uint8_t kind, base; // base is for what is in a T_VEC or T_PACKED
  uint8_t rank;       // directions of a T_PACKED, numbers in a T_VEC
  uint8_t maybe;      // whether it can be void
  uint8_t look, before;
  uint32_t head, each, elem; // of a list: size of its header and of an element, and their type
  uint32_t first, count;     // in fields or names
  uint32_t size;             // of an archetype, without what is before it
  const char *name, *shown;  // without the ? of a maybe; and the way programs spell it
} type;

typedef struct { const char *name; uint32_t type, at; } field;

typedef struct { uint32_t index, type; } ref; // a variable of a ritual that waits

typedef struct { uint32_t vars, first, count, result, falters; } frame; // first and count are for refs
