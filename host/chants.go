package host

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"
)

// Chants on the graphics card
//
// The compiler writes a shader for a chant with @gpu; see compiler/shaders.go. Before such
// a chant, the program puts what the shader needs into its memory and asks whether the host
// can do the chant. If not, or if something goes wrong, nothing has changed, and the program
// does it.

// Chanter is an Accelerator that can also do chants with @gpu.
type Chanter interface {
	// Chant runs all rounds. If it returns true, it has changed the lists on the card, and
	// each has a Held. Otherwise, those that were on the card before are as they were.
	Chant(ctx context.Context, job *Chant) bool

	// Read copies a list from the card.
	Read(held any, to []byte) error

	// Free says that nobody needs a list on the card anymore.
	Free(held any)
}

// Chant is a job for a Chanter.
type Chant struct {
	Code   string // in WGSL, without the library in gpu/shader/chant.wgsl
	Count  int    // of rounds
	Inputs []byte // for binding 0; the first word is the number of the first round
	Lists  []ChantList
	Totals []uint32 // what each round adds: some words for each

	// Fault is set if the rounds came upon something that only the program can deal with.
	Fault bool
}

// ChantList is for the bindings from 2 on.
type ChantList struct {
	Held  any    // what the card has of it, or nil
	Data  []byte // otherwise, this is what it gets
	Size  int
	Write bool
}

type (
	chantInfo struct {
		Code   string      `json:"code"`
		At     uint32      `json:"at"`
		Words  int         `json:"words"`
		Lists  []chantList `json:"lists"`
		Alone  []int       `json:"alone"`
		Totals []string    `json:"totals"`
	}
	chantList struct {
		Word   int      `json:"word"`
		Rank   int      `json:"rank"`
		Kind   string   `json:"kind"`
		Write  bool     `json:"write"`
		Fields [][3]any `json:"fields"`
		Uses   uint32   `json:"uses"` // see cards.go
		Writes uint32   `json:"writes"`
	}
	chantState struct {
		times  map[int]*[2][]time.Duration // of the processor and the card, for about as many rounds
		size   int
		start  time.Time
		copied time.Duration // p.cards.copied at the start
		faults int
		ready  bool // it ran once, so the card has compiled it
	}
)

const maxFaults = 3 // after these, the processor always does a chant

// chant does what "gpu" in compiler/shaders.go needs. With done, the program did it.
func (p *Program) chant(id int, done bool) bool {
	card, ok := p.team.card.(Chanter)
	if !ok || id >= len(p.types.Chants) {
		return false
	}
	if p.chants == nil {
		p.chants = make([]chantState, len(p.types.Chants))
	}
	st := &p.chants[id]
	if done {
		if t := st.times[st.size]; t != nil && !st.start.IsZero() && len(t[0]) < tries {
			// It made the card copy things back, which will have to go there again.
			t[0] = append(t[0], time.Since(st.start)+p.cards.copied-st.copied)
		}
		st.start = time.Time{}
		return false
	}
	if st.faults >= maxFaults || p.team.card.Open() != nil {
		return false
	}
	info := &p.types.Chants[id]
	count := int(int32(binary.LittleEndian.Uint32(p.memory()[info.At+4:])))
	if count <= 0 {
		return false
	}
	if p.team.always {
		return p.chantOnCard(card, info, st, count)
	}
	st.size = int(math.Round(2 * math.Log2(float64(count))))
	if st.times == nil {
		st.times = map[int]*[2][]time.Duration{}
	}
	t := st.times[st.size]
	if t == nil {
		t = &[2][]time.Duration{}
		st.times[st.size] = t
	}
	tried := len(t[0]) >= tries && len(t[1]) >= tries
	if tried && slices.Min(t[0]) <= slices.Min(t[1]) {
		return false
	}
	st.start, st.copied = time.Now(), p.cards.copied
	if !tried && len(t[1]) >= tries { // the card goes first, because it only gets the lists once
		return false
	}
	first := !st.ready
	if !p.chantOnCard(card, info, st, count) {
		t[1] = slices.Repeat([]time.Duration{math.MaxInt64}, tries)
		st.start, st.copied = time.Now(), p.cards.copied
		return false
	}
	if len(t[1]) < tries && !first {
		t[1] = append(t[1], time.Since(st.start))
	}
	return true
}

func (p *Program) chantOnCard(card Chanter, info *chantInfo, st *chantState, count int) bool {
	mem := p.memory()
	job := &Chant{Code: info.Code, Count: count, Inputs: slices.Clone(mem[info.At:][:4*info.Words])}
	binary.LittleEndian.PutUint32(job.Inputs, 0)
	word := func(at uint32) uint32 { return binary.LittleEndian.Uint32(mem[at:]) }
	lists := make([]*cardList, len(info.Lists))
	for i := range info.Lists {
		l := &info.Lists[i]
		at := word(info.At + 4*uint32(l.Word))
		if at == 0 {
			return false
		}
		n, data := int(word(at)), word(at+8)
		binary.LittleEndian.PutUint32(job.Inputs[4*l.Word:], uint32(n))
		if l.Rank > 1 {
			for d := range l.Rank {
				binary.LittleEndian.PutUint32(job.Inputs[4*(l.Word+1+d):], word(at+12+4*uint32(d)))
			}
		}
		lists[i] = p.cards.find(l, data, n)
		for _, m := range lists[:i] {
			if lists[i] == nil && m.is(l, data, n) {
				lists[i] = m
			}
		}
		if lists[i] == nil {
			lists[i] = newCardList(mem, l, data, n)
		}
	}
	if !areApart(info.Lists, lists) {
		return false
	}
	for _, w := range info.Alone {
		one := word(info.At + 4*uint32(w))
		for _, l := range lists {
			if l.kind == "" && slices.Contains(l.places, one) {
				return false
			}
		}
	}
	defer p.markCards()
	if err := p.makeRoom(lists); err != nil {
		p.lost(err)
	}
	for i, l := range lists {
		one := ChantList{Held: l.held, Size: l.size(), Write: info.Lists[i].Write}
		if one.Held == nil {
			one.Data = l.read(mem)
		}
		job.Lists = append(job.Lists, one)
	}
	width := 0
	for _, kind := range info.Totals {
		width += lanesOf(kind)
	}
	job.Totals = make([]uint32, count*width)

	ctx, cancel := context.WithCancel(p.running)
	defer cancel()
	defer context.AfterFunc(p.ctx, cancel)()
	ok := card.Chant(ctx, job)
	p.stopIfKilled()
	if !ok {
		st.faults++
		if st.faults == maxFaults && p.warn != nil {
			why := "the graphics card could not do it"
			if job.Fault {
				why = "it does something that only the processor can deal with, such as an index beyond the end or a whole number over 2 billion"
			}
			p.warn(fmt.Sprintf("a chant with @gpu now always runs on the processor: %s", why))
		}
		return false
	}
	st.ready = true
	for i, l := range lists {
		p.keepCard(l, job.Lists[i].Held)
	}
	for i, l := range lists {
		if info.Lists[i].Write {
			p.changedOnCard(l, &info.Lists[i])
		}
	}
	for _, l := range lists {
		if l.n == 0 { // its address says nothing
			p.dropCard(l)
		}
	}
	first := 0
	for i, kind := range info.Totals {
		to := mem[int(info.At)-16*(len(info.Totals)-i):]
		for lane := range lanesOf(kind) {
			sum := 0.0
			for at := first + lane; at < len(job.Totals); at += width {
				if kind == "i" {
					sum += float64(int32(job.Totals[at]))
				} else {
					sum += float64(math.Float32frombits(job.Totals[at]))
				}
			}
			if kind == "i" || kind == "f" {
				binary.LittleEndian.PutUint64(to, math.Float64bits(sum))
			} else {
				binary.LittleEndian.PutUint32(to[4*lane:], math.Float32bits(float32(sum)))
			}
		}
		first += lanesOf(kind)
	}
	return true
}

// lanesOf returns how many words a value takes on the card.
func lanesOf(kind string) int {
	switch kind {
	case "2", "3", "4":
		return int(kind[0] - '0')
	case "m":
		return 16
	}
	return 1
}
