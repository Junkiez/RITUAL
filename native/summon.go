//go:build llvm22

package native

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Rituals that a program summons can be written in C. Each is a function called
// summoned_name, and ritual.h, which is made for the program, declares them with types of
// C. What is here converts between those and what is in the memory of the program.
//
// Lists of numbers and of small vectors are not copied: C sees them where they are, for as
// long as the function runs.

// plainC are the types that C has already.
var plainC = map[string]string{"number": "double", "float": "float", "half": "float", "int": "int32_t", "byte": "uint8_t", "tiny": "int8_t",
	"boolean": "int", "string": "const char *", "float2": "ritual_float2", "float3": "ritual_float3", "float4": "ritual_float4"}

// packedC are those of numbers in packed lists.
var packedC = map[string]string{"number": "double", "float": "float", "half": "uint16_t", "int": "int32_t", "byte": "uint8_t", "tiny": "int8_t"}

const headerStart = `// The rituals that a program summons, for C. Made by: ritual build -native
//
// Write a function for each, and give the file to ritual build with: -with file.c
//
// Words are UTF-8. Lists of numbers, and of float2, float3 and float4, are those of the
// program itself, so what a function changes in them stays; everything else is a copy. All
// that a function gets is gone when it has finished. What it gives is copied at once, so it
// may be something that it got, something static, or from ritual_room.

#pragma once
#include <stddef.h>
#include <stdint.h>

// Memory that is free again after the function has finished.
void *ritual_room(size_t size);

// Makes the ritual falter with these words, whatever the function gives then.
void ritual_falter(const char *why);

typedef struct { float x, y; } ritual_float2;
typedef struct { float x, y, z, unused; } ritual_float3;
typedef struct { float x, y, z, w; } ritual_float4;
`

// summons writes ritual.h and the code that goes with it.
type summons struct {
	t      *tables
	header strings.Builder
	code   strings.Builder
	known  map[string]string // types of C; "" while one is being made, so that none contains itself
}

var isName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// typeOf returns what a type is in C, or "" if there is nothing for it.
func (s *summons) typeOf(t string) string {
	if c, ok := s.known[t]; ok {
		return c
	}
	s.known[t] = ""
	c := s.make(t)
	s.known[t] = c
	return c
}

// shortName is a type as part of a name in C.
func shortName(t string) string {
	return strings.NewReplacer("string", "words", "boolean", "thuth", "[]", "_list", "ritual_", "").Replace(t)
}

// convert writes both functions for a type: give makes something for C of what is at an
// address, and take does the opposite.
func (s *summons) convert(t, c, give, take string) string {
	id := s.t.id(t)
	fmt.Fprintf(&s.code, "static void give_%d(%s *to, const uint8_t *at) {\n%s}\n", id, c, give)
	fmt.Fprintf(&s.code, "static void take_%d(uint8_t *at, %s const *from) {\n%s}\n", id, c, take)
	return c
}

func (s *summons) make(t string) string {
	about := s.t.p.about
	switch {
	case smallKinds[t] != "":
		return s.convert(t, plainC[t], "  *to = get_double(at);\n", "  double x = *from;\n  memcpy(at, &x, 8);\n")
	case t == "boolean":
		return s.convert(t, "int", "  *to = get(at) != 0;\n", "  put_value(at, *from != 0);\n")
	case t == "string":
		return s.convert(t, "const char *", "  *to = give_words(get(at));\n", "  put_value(at, take_words(*from));\n")
	case isVec(t):
		size := sizeOf(t)
		return s.convert(t, plainC[t], fmt.Sprintf("  memcpy(to, at, %d);\n", size), fmt.Sprintf("  memcpy(at, from, %d);\n", size))
	case about.Glyphs[t] != nil:
		if isName.MatchString(t) && !slices.ContainsFunc(about.Glyphs[t], func(g string) bool { return !isName.MatchString(g) }) {
			fmt.Fprintf(&s.header, "\nenum { %s_%s };\n", t, strings.Join(about.Glyphs[t], ", "+t+"_"))
		}
		return s.convert(t, "int", "  *to = get(at);\n", fmt.Sprintf("  if (*from < 0 || *from >= %d) end(\"RuntimeError: a summoned ritual gave a glyph that %s does not have\");\n  put_value(at, *from);\n", len(about.Glyphs[t]), t))
	case t == mat4 || strings.HasSuffix(t, "]") && strings.Contains(t, ","):
		elem, rank := "float", 2
		if t != mat4 {
			elem, rank = t[:strings.IndexByte(t, '[')], 1+strings.Count(t, ",")
		}
		if packedC[elem] == "" || elem == "number" || strings.Count(t, "[") != 1 || rank > 4 {
			return ""
		}
		c := "ritual_" + elem + "_grid"
		if s.known[c] == "" {
			s.known[c] = c
			fmt.Fprintf(&s.header, "\ntypedef struct { uint32_t count; %s *data; uint32_t sizes[4]; } %s; // count is all sizes multiplied\n", packedC[elem], c)
		}
		only := ""
		if t == mat4 {
			only = "  if (from->sizes[0] != 4 || from->sizes[1] != 4) end(\"RuntimeError: a summoned ritual gave a float4x4 of another size\");\n"
		}
		return s.convert(t, c, fmt.Sprintf("  ptr list = get(at);\n  *to = (%s){load32(list), (void *)(ritual_memory + load32(list + 8))};\n  for (int i = 0; i < %d; i++) to->sizes[i] = load32(list + 12 + 4 * i);\n", c, rank),
			only+fmt.Sprintf("  uint64_t count = 1;\n  for (int i = 0; i < %d; i++) count *= from->sizes[i];\n  if (count > UINT32_MAX) end(\"RuntimeError: out of memory\");\n"+
				"  ptr list = new_list(&types[%d], count, from->data, count * sizeof *from->data);\n  for (int i = 0; i < %d; i++) store32(list + 12 + 4 * i, from->sizes[i]);\n  put_value(at, list);\n", rank, s.t.id(t), rank))
	case strings.HasSuffix(t, "[]"):
		elem := strings.TrimSuffix(t, "[]")
		of := s.typeOf(elem)
		if of == "" {
			return ""
		}
		direct := packedC[elem] != "" || isVec(elem)
		if packedC[elem] != "" {
			of = packedC[elem]
		}
		c := "ritual_" + shortName(t)
		fmt.Fprintf(&s.header, "\ntypedef struct { uint32_t count; %s *data; } %s;\n", of, c)
		id := s.t.id(t)
		if direct {
			return s.convert(t, c, "  ptr list = get(at);\n  to->count = load32(list);\n  to->data = (void *)(ritual_memory + load32(list + 8));\n",
				fmt.Sprintf("  put_value(at, new_list(&types[%d], from->count, from->data, (uint64_t)from->count * sizeof *from->data));\n", id))
		}
		each := sizeOf(elem)
		return s.convert(t, c, fmt.Sprintf("  ptr list = get(at);\n  to->count = load32(list);\n  to->data = ritual_room((size_t)to->count * sizeof *to->data);\n"+
			"  for (uint32_t i = 0; i < to->count; i++) give_%d(&to->data[i], ritual_memory + load32(list + 8) + %d * (uint64_t)i);\n", s.t.id(elem), each),
			fmt.Sprintf("  ptr list = new_list(&types[%d], 0, NULL, 0), data = room_for(%d * (uint64_t)from->count);\n"+
				"  for (uint32_t i = 0; i < from->count; i++) take_%d(ritual_memory + data + %d * (uint64_t)i, &from->data[i]);\n"+
				"  store32(list, from->count);\n  store32(list + 4, from->count);\n  store32(list + 8, data);\n  put_value(at, list);\n", id, each, s.t.id(elem), each))
	case about.Archetypes[t] != nil && isName.MatchString(t):
		c := "ritual_" + t
		parts, give, take, place := "", "", "", 0
		for _, f := range about.Archetypes[t] {
			of := s.typeOf(f[1])
			if of == "" || !isName.MatchString(f[0]) {
				return ""
			}
			if !strings.HasSuffix(of, "*") {
				of += " "
			}
			parts += fmt.Sprintf("  %sv_%s;\n", of, f[0])
			give += fmt.Sprintf("  give_%d(&to->v_%s, ritual_memory + v + %d);\n", s.t.id(f[1]), f[0], place)
			take += fmt.Sprintf("  take_%d(ritual_memory + v + %d, &from->v_%s);\n", s.t.id(f[1]), place, f[0])
			place += sizeOf(f[1])
		}
		if parts == "" {
			parts = "  char unused;\n"
		}
		// Most names are fine as they are, but some mean something in C.
		if !slices.ContainsFunc(about.Archetypes[t], func(f [2]string) bool { return slices.Contains(wordsOfC, f[0]) }) {
			parts, give, take = strings.ReplaceAll(parts, "v_", ""), strings.ReplaceAll(give, "->v_", "->"), strings.ReplaceAll(take, "->v_", "->")
		}
		fmt.Fprintf(&s.header, "\ntypedef struct {\n%s} %s;\n", parts, c)
		return s.convert(t, c, "  ptr v = get(at);\n"+give, fmt.Sprintf("  ptr v = new_archetype(&types[%d]);\n%s  put_value(at, v);\n", s.t.id(t), take))
	}
	return ""
}

var wordsOfC = strings.Fields(`auto bool break case char const continue default do double else enum extern false float for goto if inline int long nullptr
	register restrict return short signed sizeof static struct switch true typedef typeof union unsigned void volatile while
	and asm catch class delete explicit export friend mutable namespace new not operator or private protected public template this throw try using virtual xor`)

// declaration returns how a summoned ritual looks in C, or "" if it cannot be there.
func (s *summons) declaration(name string) string {
	sig, ok := s.t.p.about.Imports[name]
	if !ok || !isName.MatchString(name) || sig.Falters != "" && sig.Falters != "string" {
		return ""
	}
	result := "void"
	if sig.Result != "void" {
		if result = s.typeOf(sig.Result); result == "" {
			return ""
		}
	}
	params := []string{}
	for _, t := range sig.Params {
		c := s.typeOf(t)
		if c == "" {
			return ""
		}
		params = append(params, c)
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	if !strings.HasSuffix(result, "*") {
		result += " "
	}
	return fmt.Sprintf("%ssummoned_%s(%s);", result, name, strings.Join(params, ", "))
}

// glue connects a function in C with what the program calls.
func (s *summons) glue(name string) {
	sig := s.t.p.about.Imports[name]
	b := &s.code
	result := "void"
	if smallKinds[sig.Result] != "" {
		result = "double"
	} else if sig.Result != "void" {
		result = "ptr"
	}
	var params, args []string
	lines, looks := "", ""
	for i, t := range sig.Params {
		id := s.t.id(t)
		kind, at := "ptr", fmt.Sprintf("(const uint8_t *)&w%d", i)
		if smallKinds[t] != "" {
			kind, at = "double", fmt.Sprintf("(const uint8_t *)&p%d", i)
		} else if isVec(t) {
			at = fmt.Sprintf("ritual_memory + p%d", i)
		} else {
			lines += fmt.Sprintf("  uint64_t w%d = p%d;\n", i, i)
		}
		params, args = append(params, fmt.Sprintf("%s p%d", kind, i)), append(args, fmt.Sprint("a", i))
		if !isVec(t) && smallKinds[t] == "" {
			looks += fmt.Sprintf("  LOOK_AND_CHANGE(%d);\n", id)
		}
		lines += fmt.Sprintf("  %s a%d;\n  give_%d(&a%d, %s);\n", s.known[t], i, id, i, at)
	}
	lines = looks + lines
	call := fmt.Sprintf("summoned_%s(%s);\n", name, strings.Join(args, ", "))
	if sig.Waits {
		fmt.Fprintf(b, "static void finish_%s(job *j, uint8_t *at) { %s }\n", name, map[bool]string{true: "", false: fmt.Sprintf("take_%d(at, j->result_in_c);", s.t.id(sig.Result))}[sig.Result == "void"])
		fmt.Fprintf(b, "void ritual_host_%s(%s) {\n%s", name, strings.Join(append(params, "ptr leaf"), ", "), lines)
		if sig.Result == "void" {
			fmt.Fprintf(b, "  %s  summoned_later(NULL, 0, finish_%s, %d, leaf);\n}\n", call, name, toInt(sig.Falters != ""))
		} else {
			fmt.Fprintf(b, "  %s r = %s  summoned_later(&r, sizeof r, finish_%s, %d, leaf);\n}\n", s.known[sig.Result], call, name, toInt(sig.Falters != ""))
		}
		return
	}
	if len(params) == 0 {
		params = []string{"void"}
	}
	fmt.Fprintf(b, "%s ritual_host_%s(%s) {\n%s", result, name, strings.Join(params, ", "), lines)
	if result == "void" {
		fmt.Fprintf(b, "  %s  has_faltered(%d);\n  empty_room();\n}\n", call, toInt(sig.Falters != ""))
		return
	}
	id := s.t.id(sig.Result)
	fmt.Fprintf(b, "  %s r = %s  uint64_t slot[2] = {0};\n  if (!has_faltered(%d)) take_%d((uint8_t *)slot, &r);\n  empty_room();\n", s.known[sig.Result], call, toInt(sig.Falters != ""), id)
	switch {
	case result == "double":
		b.WriteString("  return get_double((uint8_t *)slot);\n}\n")
	case isVec(sig.Result): // these go by their address
		b.WriteString("  ptr out = ritual_alloc(16);\n  memcpy(ritual_memory + out, slot, 16);\n  return out;\n}\n")
	default:
		b.WriteString("  return slot[0];\n}\n")
	}
}

// inC writes ritual.h and the code for all summoned rituals that C can have.
func (t *tables) inC() (header, code string, declared map[string]string) {
	s := &summons{t: t, known: map[string]string{}}
	declared = map[string]string{}
	s.header.WriteString(headerStart)
	for _, name := range slices.Sorted(maps.Keys(t.p.about.Imports)) {
		if t.p.fits(name) {
			continue
		}
		if line := s.declaration(name); line != "" {
			declared[name] = line
			s.header.WriteString("\n" + line + "\n")
			s.glue(name)
		}
	}
	return s.header.String(), s.code.String(), declared
}
