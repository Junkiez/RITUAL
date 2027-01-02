// What the types of a program look like in its memory. native/tables.go writes the
// tables themselves, for each program.
//
//   words      [length] units of UTF-16
//   lists      [length] [room] [address of the elements], and for a grid its sizes
//   archetypes one field after the other, 8 bytes each, or 16 for a float3 or float4.
//              In front of one that belongs to a spirit are 8 more, with its tag.
//   float2...  have no address of their own: they are right inside of what has them

#pragma once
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

// What a program knows about itself. native/tables.go writes all of this, as data for LLVM,
// so that the runtime can be compiled once for all programs.

#define TEXT_(x) #x
#define TEXT(x) TEXT_(x)
#define FROM(name) __asm__(TEXT(__USER_LABEL_PREFIX__) "ritual_" #name) // what it is called there

extern const struct {
  uint32_t frame_type, roots, last_frame, byte_list, kinds;
  uint32_t least; // bytes for which cleaning up is worth it; with 0 it happens every time, for tests
  uint32_t always_card, cards_at, chants, works;
  uint32_t count_card; // whether the program says at the end what the card has done, for tests
} facts FROM(facts);

extern const type types[] FROM(types);
extern const field fields[] FROM(fields);
extern const char *const names[] FROM(names); // of glyphs
extern const uint32_t kinds[] FROM(kinds);    // of archetypes, for spirits
extern const uint32_t texts[] FROM(texts);
extern const uint32_t root_types[] FROM(root_types);
extern const ref refs[] FROM(refs);
extern const frame frames[] FROM(frames);

#define FRAME_TYPE facts.frame_type
#define ROOTS facts.roots
#define LAST_FRAME ((int32_t)facts.last_frame)
#define BYTE_LIST facts.byte_list
#define LEAST facts.least

// For the graphics card; see native/cards.go.
typedef struct { uint32_t at; char kind; uint8_t changes; } card_field, field_on_card;
typedef struct { uint32_t word, rank; char kind; uint8_t write; uint32_t old, first, count, uses, writes; } card_info; // first and count are for fields
typedef struct {
  const char *code, *totals;
  uint32_t at, words, first, count, alone, alone_count, save, saved, back; // first and count are for lists
  uint8_t tape, along;
  void (*redo)(uint32_t);
} chant_info;
typedef struct { const char *code; uint32_t at, lists, changes, big, uses; } work_info;

extern const card_field card_fields[] FROM(card_fields);
extern const card_info card_infos[] FROM(card_infos);
extern const uint32_t card_alone[] FROM(card_alone);
extern const chant_info chant_infos[] FROM(chant_infos);
extern const work_info work_infos[] FROM(work_infos);
extern const uint32_t card_kinds[] FROM(card_kinds);
extern const char multiply_code[] FROM(multiply_code), chant_library[] FROM(chant_library), work_library[] FROM(work_library);

#define ALWAYS_CARD facts.always_card
#define CARDS_AT facts.cards_at
#define CHANTS ((int)facts.chants)
#define WORKS facts.works
