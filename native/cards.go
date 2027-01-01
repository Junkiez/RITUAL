//go:build llvm22

package native

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"ritual/gpu/shader"
)

// What the compiler tells about chants and operations for the graphics card; see
// compiler/shaders.go and compiler/works.go, and host/chants.go for what it means.
type (
	chantInfo struct {
		Code        string
		At, Words   uint32
		Lists       []chantList
		Alone       []int
		Totals      []string
		Save, Saved uint32
		Back        int
		Tape, Along bool
	}
	chantList struct {
		Word, Rank   int
		Kind         string
		Write        bool
		Old          int
		Fields       []cardField
		Uses, Writes uint32
	}
	workInfo struct {
		Code           string
		At             uint32
		Lists, Changes int
		Big            bool
		Uses           uint32
	}
	cardField struct {
		at      int
		kind    string
		changes bool
	}
)

func (f *cardField) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &[]any{&f.at, &f.kind, &f.changes})
}

// cards writes that in C, if the program uses the card, and how values of each type are called
// there. The bits are those of compiler/cards.go.
func (t *tables) cards(opts Options) string {
	about, b := t.p.about, &strings.Builder{}
	if !opts.usesCard() || !slices.ContainsFunc([]string{"gpu", "work", "cores"}, t.p.imports) {
		b.WriteString("#define USES_CARD 0\n")
		return b.String()
	}
	at, kinds := uint32(0), []string(nil)
	if about.Cards != nil {
		at, kinds = about.Cards.At, about.Cards.Kinds
	}
	fmt.Fprintf(b, "#define USES_CARD 1\n#define ALWAYS_CARD %d\n#define CARDS_AT %d\n#define CHANTS %d\n#define WORKS %d\n", toInt(opts.GPU == "on"), at, len(about.Chants), len(about.Works))
	b.WriteString("typedef struct { uint32_t at; char kind; uint8_t changes; } card_field, field_on_card;\n" +
		"typedef struct { uint32_t word, rank; char kind; uint8_t write; uint32_t old, first, count, uses, writes; } card_info; // first and count are for fields\n" +
		"typedef struct { const char *code, *totals; uint32_t at, words, first, count, alone, alone_count, save, saved, back; uint8_t tape, along; void (*redo)(uint32_t); } chant_info; // first and count are for lists\n" +
		"typedef struct { const char *code; uint32_t at, lists, changes, big, uses; } work_info;\n")

	var chants, works, lists, fields, alone []string
	letter := func(kind string) string {
		if kind == "" {
			return "0"
		}
		return "'" + kind + "'"
	}
	for id, c := range about.Chants {
		first, firstAlone := len(lists), len(alone)
		for _, l := range c.Lists {
			lists = append(lists, fmt.Sprintf("{%d, %d, %s, %d, %d, %d, %d, %du, %du}", l.Word, l.Rank, letter(l.Kind), toInt(l.Write), l.Old, len(fields), len(l.Fields), l.Uses, l.Writes))
			for _, f := range l.Fields {
				fields = append(fields, fmt.Sprintf("{%d, %s, %d}", f.at, letter(f.kind), toInt(f.changes)))
			}
		}
		for _, w := range c.Alone {
			alone = append(alone, fmt.Sprint(w))
		}
		redo := "0"
		if c.Saved > 0 {
			redo = fmt.Sprint("ritual_redo_", id)
			fmt.Fprintf(b, "extern void %s(uint32_t step);\n", redo)
		}
		chants = append(chants, fmt.Sprintf("{%s, %s, %d, %d, %d, %d, %d, %d, %d, %d, %d, %d, %d, %s}", quoted(c.Code), quoted(strings.Join(c.Totals, "")),
			c.At, c.Words, first, len(c.Lists), firstAlone, len(c.Alone), c.Save, c.Saved, c.Back, toInt(c.Tape), toInt(c.Along), redo))
	}
	for _, w := range about.Works {
		works = append(works, fmt.Sprintf("{%s, %d, %d, %d, %d, %du}", quoted(w.Code), w.At, w.Lists, w.Changes, toInt(w.Big), w.Uses))
	}
	table := func(kind, name string, rows []string) {
		if kind == "uint32_t" { // one more, since C has no empty tables
			rows = append(rows, "0")
		} else {
			rows = append(rows, "{0}")
		}
		fmt.Fprintf(b, "static const %s %s[] = {\n  %s\n};\n", kind, name, strings.Join(rows, ",\n  "))
	}
	table("card_field", "card_fields", fields)
	table("card_info", "card_infos", lists)
	table("uint32_t", "card_alone", alone)
	table("chant_info", "chant_infos", chants)
	table("work_info", "work_infos", works)
	fmt.Fprintf(b, "static const char multiply_code[] = %s;\nstatic const char chant_library[] = %s;\nstatic const char work_library[] = %s;\n", quoted(shader.Multiply), quoted(shader.Chant), quoted(shader.Work))

	masks := make([]string, len(t.types))
	for name, id := range t.ids {
		masks[id] = fmt.Sprintf("%#xu", t.p.kindsIn(name, kinds, map[string]bool{}))
	}
	table("uint32_t", "card_kinds", masks)
	return b.String()
}

// kindsIn says what a value of a type may have on the card, like the one in host/cards.go.
func (p *program) kindsIn(t string, kinds []string, seen map[string]bool) uint32 {
	t = strings.TrimSuffix(t, "?")
	if seen[t] {
		return 0
	}
	seen[t] = true
	bit := func(kind string) uint32 {
		if i := slices.Index(kinds, kind); i >= 0 {
			return 1 << min(i, 31)
		}
		return 0
	}
	switch {
	case slices.Contains(p.about.Spirits, t):
		return math.MaxUint32
	case t == mat4:
		return bit(mat4)
	case strings.HasSuffix(t, "]"):
		of := t[:strings.LastIndexByte(t, '[')]
		return bit("[]"+of) | p.kindsIn(of, kinds, seen)
	}
	out := uint32(0)
	for _, f := range p.about.Archetypes[t] {
		out |= bit(t+"."+f[0]) | p.kindsIn(f[1], kinds, seen)
	}
	return out
}
