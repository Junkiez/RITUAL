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

func (p *program) needsCard(opts Options) bool {
	return opts.usesCard() && slices.ContainsFunc([]string{"gpu", "work", "cores"}, p.imports)
}

// cards writes that for a program that uses the card, and how values of each type are called
// there. The bits are those of compiler/cards.go. The result is where the program has its own.
func (t *tables) cards(d *data) int {
	about, at, kinds := t.p.about, 0, []string(nil)
	if about.Cards != nil {
		at, kinds = int(about.Cards.At), about.Cards.Kinds
	}
	var chants, works, lists, fields, alone []row
	letter := func(kind string) uint8 {
		if kind == "" {
			return 0
		}
		return kind[0]
	}
	flag := func(b bool) uint8 { return uint8(toInt(b)) }
	for id, c := range about.Chants {
		first, firstAlone := len(lists), len(alone)
		for _, l := range c.Lists {
			lists = append(lists, row{l.Word, l.Rank, letter(l.Kind), flag(l.Write), l.Old, len(fields), len(l.Fields), l.Uses, l.Writes})
			for _, f := range l.Fields {
				fields = append(fields, row{f.at, letter(f.kind), flag(f.changes)})
			}
		}
		for _, w := range c.Alone {
			alone = append(alone, row{w})
		}
		redo := callable("")
		if c.Saved > 0 {
			redo = callable(fmt.Sprint("ritual_redo_", id))
		}
		chants = append(chants, row{c.Code, strings.Join(c.Totals, ""), c.At, c.Words, first, len(c.Lists), firstAlone, len(c.Alone),
			c.Save, c.Saved, c.Back, flag(c.Tape), flag(c.Along), redo})
	}
	for _, w := range about.Works {
		works = append(works, row{w.Code, w.At, w.Lists, w.Changes, toInt(w.Big), w.Uses})
	}
	d.array("card_fields", fields)
	d.array("card_infos", lists)
	d.array("card_alone", alone)
	d.array("chant_infos", chants)
	d.array("work_infos", works)
	d.text("multiply_code", shader.Multiply)
	d.text("chant_library", shader.Chant)
	d.text("work_library", shader.Work)

	masks := make([]row, len(t.types))
	for name, id := range t.ids {
		masks[id] = row{t.p.kindsIn(name, kinds, map[string]bool{})}
	}
	d.array("card_kinds", masks)
	return at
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
