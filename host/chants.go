package host

import (
	"context"
	"encoding/binary"
	"errors"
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

	// Settle waits for chants that were sent, and which nobody else has settled. It returns how
	// many of them are right, from the first one on. For the others, it has taken back what they
	// did, so their lists are as they were, and those that they brought to the card are gone.
	Settle(jobs []*Chant) (int, error)

	// Read copies a list from the card.
	Read(held any, to []byte) error

	// Copy makes another one on the card, with as many bytes.
	Copy(held any, size int) (any, error)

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
	Held   any      // what the card has of these, instead, after a job that was sent; for Read and Free

	// Fault is set if the rounds came upon something that only the program can deal with.
	Fault bool

	// Tape says that the rounds go back for a gradient and need a buffer for their steps, after
	// the lists; see compiler/backward.go. Back is the code of such a job that will follow, and
	// without which this one would be of no use.
	Tape bool
	Back string

	// Later says that nobody has to wait for the rounds. If the card does not do so, it sets Sent,
	// and the job needs a call of Settle.
	Later, Sent bool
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
		Save   uint32      `json:"save"`
		Saved  uint32      `json:"saved"`
		Back   int         `json:"back"`
		Tape   bool        `json:"tape"`
		Along  bool        `json:"along"`
	}
	chantList struct {
		Word   int      `json:"word"`
		Rank   int      `json:"rank"`
		Kind   string   `json:"kind"`
		Write  bool     `json:"write"`
		Old    int      `json:"old"` // the word that says which of cards.olds this is; see olds.go
		Fields [][3]any `json:"fields"`
		Uses   uint32   `json:"uses"` // see cards.go
		Writes uint32   `json:"writes"`
	}
	chantState struct {
		times  map[int]*chantTimes // for about as many rounds
		last   *chantTimes         // of those, for the last time
		calls  int
		group  []int // chants that may have to do with the same lists, with this one
		size   int
		start  time.Time
		copied time.Duration // p.cards.copied at the start
		faults int
		ready  bool // it ran once, so the card has compiled it
		good   int  // how often the program has waited for it since then
		wary   bool // the program had to do it once, so it always waits
	}
)

// chantTimes says how long a chant took on the processor and on the card, where the program
// waited for it. Later, it only has to wait if something needs the result before the next chant.
type chantTimes struct {
	cpu, card []time.Duration
	needed    bool
}

// onCard is how long the card really takes. Without waiting, there is no trip there and back.
func (t *chantTimes) onCard(trip time.Duration, later bool) time.Duration {
	if later && !t.needed {
		return max(slices.Min(t.card)-trip, 0)
	}
	return slices.Min(t.card)
}

// together reports whether the card is faster if it does all chants that may have to do with the
// same lists. If the processor does one in between, everything has to come back, and nobody sees
// that in the time of a single one.
func (p *Program) together(id int) bool {
	st := &p.chants[id]
	if st.group == nil {
		uses := func(i int) (all uint32) {
			for _, l := range p.types.Chants[i].Lists {
				all |= l.Uses
			}
			return all
		}
		st.group = []int{id}
		for all, more := uses(id), true; more; {
			more = false
			for i := range p.types.Chants {
				if u := uses(i); u&all != 0 && !slices.Contains(st.group, i) {
					st.group, all, more = append(st.group, i), all|u, true
				}
			}
		}
	}
	var cpu, card float64
	for _, i := range st.group {
		o := &p.chants[i]
		t := o.last
		if t == nil {
			continue
		}
		if len(t.cpu) < tries || len(t.card) < tries {
			return false
		}
		if slices.Min(t.card) == math.MaxInt64 {
			continue
		}
		cpu += float64(o.calls) * float64(slices.Min(t.cpu))
		card += float64(o.calls) * float64(t.onCard(p.cards.trip, p.types.Chants[i].Saved > 0 && !o.wary))
	}
	return card < cpu
}

// needed is for when the program has to wait for the last chant.
func (p *Program) needed() {
	if p.cards.last != nil {
		p.cards.last.needed = true
		p.cards.last = nil
	}
}

const maxFaults = 3 // after these, the processor always does a chant

// chant does what "gpu" in compiler/shaders.go needs. With done, the program did it. The result
// is 0 if the program has to do the chant. If it is more than 1, the host owes the totals.
func (p *Program) chant(id int, done bool) uint32 {
	p.cards.debt = 1
	if !p.tryChant(id, done) {
		return 0
	}
	return p.cards.debt
}

func (p *Program) tryChant(id int, done bool) bool {
	card, ok := p.team.card.(Chanter)
	if !ok || id >= len(p.types.Chants) {
		return false
	}
	if p.chants == nil {
		p.chants = make([]chantState, len(p.types.Chants))
	}
	st := &p.chants[id]
	if p.types.Chants[id].Tape && done { // nobody needs the way back
		p.dropOlds(p.oldsOf(&p.types.Chants[id]))
		return true
	}
	if p.types.Chants[id].Tape { // the card has already done the way there
		count := int(int32(binary.LittleEndian.Uint32(p.memory()[p.types.Chants[id].At+4:])))
		p.cards.last = nil
		if !p.chantOnCard(card, id, count, false) {
			p.lost(errors.New("the graphics card failed on the way back of a gradient, or a round takes too many steps for it"))
		}
		return true
	}
	if done {
		if t := st.times[st.size]; t != nil && !st.start.IsZero() && len(t.cpu) < tries {
			// It made the card copy things back, which will have to go there again.
			t.cpu = append(t.cpu, time.Since(st.start)+p.cards.copied-st.copied)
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
		return p.chantOnCard(card, id, count, true)
	}
	trial := p.cards.trial
	if info.Along { // the card did the chant before, so its time also has this one
		start := time.Now()
		p.cards.last = nil
		ok := p.chantOnCard(card, id, count, trial == nil)
		if trial != nil {
			trial.card[len(trial.card)-1] += time.Since(start)
		}
		return ok
	}
	p.cards.trial = nil
	st.size = int(math.Round(2 * math.Log2(float64(count))))
	if st.times == nil {
		st.times = map[int]*chantTimes{}
	}
	t := st.times[st.size]
	if t == nil {
		t = &chantTimes{}
		st.times[st.size] = t
	}
	st.last = t
	st.calls++
	tried := len(t.cpu) >= tries && len(t.card) >= tries
	if tried && slices.Min(t.cpu) <= t.onCard(p.cards.trip, info.Saved > 0 && !st.wary) && (slices.Min(t.card) == math.MaxInt64 || !p.together(id)) {
		p.cards.last = nil
		return false
	}
	st.start, st.copied = time.Now(), p.cards.copied
	if !tried && len(t.card) >= tries { // the card goes first, because it only gets the lists once
		p.cards.last = nil
		return false
	}
	first := !st.ready
	if !p.chantOnCard(card, id, count, tried) {
		t.card, t.needed = slices.Repeat([]time.Duration{math.MaxInt64}, tries), true
		st.start, st.copied = time.Now(), p.cards.copied
		p.cards.last = nil
		return false
	}
	p.cards.last = nil
	if len(t.card) < tries && !first {
		took := time.Since(st.start)
		if p.cards.trip == 0 || took < p.cards.trip {
			p.cards.trip = took
		}
		t.card, t.needed = append(t.card, took), false
		p.cards.last, p.cards.trial = t, t
	}
	return true
}

func (p *Program) chantOnCard(card Chanter, id, count int, sure bool) bool {
	info, st := &p.types.Chants[id], &p.chants[id]
	mem := p.memory()
	olds := p.oldsOf(info)
	if info.Tape {
		defer p.dropOlds(olds)
	}
	job := &Chant{Code: info.Code, Count: count, Inputs: slices.Clone(mem[info.At:][:4*info.Words]), Tape: info.Tape}
	if info.Back != 0 {
		job.Back = p.types.Chants[info.Back].Code
	}
	job.Later = sure && info.Saved > 0 && st.good >= 2 && !st.wary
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
		if l.Old != 0 {
			lists[i] = p.cards.olds[word(info.At+4*uint32(l.Old))]
			if lists[i] == nil {
				return false
			}
			n = lists[i].n
		}
		binary.LittleEndian.PutUint32(job.Inputs[4*l.Word:], uint32(n))
		if l.Rank > 1 {
			for d := range l.Rank {
				binary.LittleEndian.PutUint32(job.Inputs[4*(l.Word+1+d):], word(at+12+4*uint32(d)))
			}
		}
		if l.Old != 0 {
			continue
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
	job.Later = job.Later && !slices.ContainsFunc(lists, func(l *cardList) bool { return l.n == 0 })
	if len(p.cards.sent) > 0 && (!job.Later || p.isInTheWay(info, lists)) {
		undone := p.cards.undone
		if err := p.catchUp(); err != nil {
			stop(err)
		}
		if undone != p.cards.undone { // the lists are other ones now
			return p.chantOnCard(card, id, count, sure)
		}
	}
	defer p.markCards()
	if err := p.makeRoom(lists); err != nil {
		p.lost(err)
	}
	for i, l := range lists {
		one := ChantList{Held: l.held, Size: l.size(), Write: info.Lists[i].Write}
		if one.Held == nil && info.Lists[i].Old != 0 {
			one.Data = l.data
		} else if one.Held == nil {
			one.Data = l.read(mem)
		}
		job.Lists = append(job.Lists, one)
	}
	width := 0
	for _, kind := range info.Totals {
		width += lanesOf(kind)
	}
	job.Totals = make([]uint32, count*width)

	if info.Back != 0 && !p.keepOlds(card, &p.types.Chants[info.Back], lists) {
		return false
	}
	var one *sentChant
	if job.Later {
		one = newSent(id, job, lists, mem[info.Save:][:info.Saved])
	}
	ctx, cancel := context.WithCancel(p.running)
	defer cancel()
	defer context.AfterFunc(p.ctx, cancel)()
	ok := card.Chant(ctx, job)
	p.stopIfKilled()
	if !ok {
		if info.Back != 0 {
			p.dropOlds(p.oldsOf(&p.types.Chants[info.Back]))
		}
		st.faults++
		if st.faults == maxFaults && p.warn != nil && !info.Tape {
			why := "the graphics card could not do it"
			if job.Fault {
				why = "it does something that only the processor can deal with, such as an index beyond the end or a whole number over 2 billion"
			}
			p.warn(fmt.Sprintf("a chant with @gpu now always runs on the processor: %s", why))
		}
		return false
	}
	if st.ready {
		st.good++
	}
	st.ready = true
	if job.Sent {
		p.cards.sent = append(p.cards.sent, one)
		if width > 0 {
			p.owe(one)
		}
	}
	for i, l := range lists {
		if info.Lists[i].Old != 0 {
			l.held = job.Lists[i].Held // dropOlds is next
			continue
		}
		p.keepCard(l, job.Lists[i].Held)
	}
	for i, l := range lists {
		if info.Lists[i].Write && info.Lists[i].Old == 0 {
			p.changedOnCard(l, &info.Lists[i])
		}
	}
	for _, l := range lists {
		if l.n == 0 { // its address says nothing
			p.dropCard(l)
		}
	}
	if !job.Sent {
		info.addUp(job.Totals, info.totalsIn(mem))
	}
	return true
}

// totalsIn is where the program expects the totals of a chant.
func (info *chantInfo) totalsIn(mem []byte) []byte {
	n := 16 * len(info.Totals)
	return mem[int(info.At)-n:][:n]
}

func (info *chantInfo) addUp(rounds []uint32, out []byte) {
	first, width := 0, 0
	for _, kind := range info.Totals {
		width += lanesOf(kind)
	}
	for i, kind := range info.Totals {
		to := out[16*i:]
		for lane := range lanesOf(kind) {
			sum := 0.0
			for at := first + lane; at < len(rounds); at += width {
				if kind == "i" {
					sum += float64(int32(rounds[at]))
				} else {
					sum += float64(math.Float32frombits(rounds[at]))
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
