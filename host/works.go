package host

import (
	"context"
	"encoding/binary"
	"math"
	"slices"
	"time"
)

// Operations on whole matrices on the graphics card
//
// The program puts what the shader needs into its memory and asks; see compiler/works.go.
// Nobody waits for the card here: the result is a list that is newer there; see cards.go.

// Worker is an Accelerator that can also do operations on whole matrices.
type Worker interface {
	Chanter
	// Work sends an operation to the card and returns at once. The last list is the result.
	// If it returns false, nothing has happened.
	Work(ctx context.Context, job *Work) bool
}

// Work is a job for a Worker.
type Work struct {
	Code   string // in WGSL, without the library in gpu/shader/work.wgsl
	Count  int    // of rounds
	Cost   int    // how many steps each has
	Inputs []byte // for binding 0; the first word is the number of the first round
	Lists  []ChantList
}

type workInfo struct {
	Code    string `json:"code"`
	At      uint32 `json:"at"`
	Lists   int    `json:"lists"`
	Big     bool   `json:"big"`
	Changes int    `json:"changes"`
	Uses    uint32 `json:"uses"`
}

const (
	workWords = 32
	workLists = 3
	workLeast = 1 << 18 // steps from which on it may be worth the trouble
)

// works remembers what is faster. Since nobody waits for an operation, the time that the
// program does wait counts for all that the card was asked to do before.
type works struct {
	classes map[int]*workClass // by about how many steps
	open    []openWork         // since the program has waited for the last time
	spent   time.Duration      // for sending them
	class   *workClass         // of the one that the processor does now, if it is timed
	start   time.Time
	copied  time.Duration
	refused bool // the processor does one now
	liked   bool // the last large multiplication went to the card
}

type workClass struct {
	waits     int             // for the card
	card, cpu []time.Duration // what one took
}

type openWork struct {
	class *workClass // or nil
	steps float64
}

const workWaits = 4 // before the processor may try; the first one is for compiling shaders

// waited shares the time among all that was sent.
func (p *Program) waited(took time.Duration) {
	w := &p.works
	total := 0.0
	for _, o := range w.open {
		total += o.steps
	}
	seen := map[*workClass]bool{nil: true}
	for _, o := range w.open {
		if c := o.class; !seen[c] {
			seen[c] = true
			if c.waits++; c.waits > 1 && len(c.card) < workWaits {
				c.card = append(c.card, time.Duration(float64(took+w.spent)*o.steps/total))
			}
		}
	}
	w.open, w.spent = w.open[:0], 0
}

// work does what "work" in compiler/works.go needs: with 0, it says whether the card should
// do an operation. With 1, it sends it; the bits after that say which operands nobody needs
// anymore. With 2, the processor has done one.
func (p *Program) work(id int, step uint32) bool {
	w := &p.works
	if step == 2 {
		if w.class != nil {
			w.class.cpu = append(w.class.cpu, time.Since(w.start))
		}
		w.class, w.refused = nil, false
		return false
	}
	info := &p.types.Works[id]
	card, ok := p.team.card.(Worker)
	if !ok || p.unusable != nil || p.team.card.Open() != nil {
		return false
	}
	mem := p.memory()
	word := func(at uint32) uint32 { return binary.LittleEndian.Uint32(mem[at:]) }
	if step == 0 {
		newer := false
		for i := range info.Lists + info.Changes {
			at := word(info.At + 4*uint32(workLists+i))
			if at == 0 {
				continue
			}
			if word(at) == 0 {
				return false
			}
			l := p.cards.listAt(word(at + 8))
			newer = newer || l != nil && l.stale != 0

		}
		if !info.Big {
			return newer || w.liked && word(word(info.At+4*workLists)) >= workLeast
		}
		steps := float64(word(info.At+4)) * float64(word(info.At+8))
		if p.team.always {
			w.liked = true
			return true
		}
		if steps < workLeast {
			return newer
		}
		c := w.classOf(steps)
		w.liked = true
		if c.waits < workWaits {
			return true
		}
		if len(c.cpu) < tries {
			w.class, w.start = c, time.Now()
		} else if slices.Min(c.card) < slices.Min(c.cpu) {
			return true
		}
		w.refused, w.liked = true, false
		return false
	}

	if err := p.catchUp(); err != nil {
		stop(err)
	}
	mem = p.memory()
	start := time.Now()
	job := &Work{Code: info.Code, Count: int(word(info.At + 4)), Cost: int(word(info.At + 8)), Inputs: slices.Clone(mem[info.At:][:4*workWords])}
	binary.LittleEndian.PutUint32(job.Inputs, 0)
	kind := &chantList{Kind: "f", Uses: info.Uses, Writes: info.Uses}
	var lists []*cardList
	for i := range info.Lists + max(info.Changes, 1) {
		at := word(info.At + 4*uint32(workLists+i))
		n, data := int(word(at)), word(at+8)
		if n == 0 {
			return false
		}
		var l *cardList
		if i < info.Lists+info.Changes {
			l = p.cards.find(kind, data, n)
			for _, m := range lists {
				if l == nil && m.is(kind, data, n) {
					l = m
				}
			}
			if i >= info.Lists && l != nil && slices.Contains(lists, l) { // a shader cannot have it twice
				return false
			}
		}
		if l == nil {
			l = newCardList(mem, kind, data, n)
		}
		lists = append(lists, l)
	}
	results := lists[info.Lists:]
	defer p.markCards()
	if info.Changes == 0 {
		for _, m := range slices.Clone(p.cards.lists) { // nobody needs what was there
			if !slices.Contains(lists, m) && results[0].overlaps(m) {
				p.dropCard(m)
			}
		}
	}
	if err := p.makeRoom(lists); err != nil {
		p.lost(err)
	}
	for i, l := range lists {
		one := ChantList{Held: l.held, Size: l.size(), Write: i >= info.Lists}
		if one.Held == nil && (!one.Write || info.Changes > 0) {
			one.Data = l.read(mem)
		}
		job.Lists = append(job.Lists, one)
	}
	ok = card.Work(p.running, job)
	p.stopIfKilled()
	if !ok {
		return false
	}
	for i, l := range lists {
		p.keepCard(l, job.Lists[i].Held)
	}
	for _, l := range results {
		l.stale = info.Uses
	}
	for i := range info.Lists {
		if step>>(2+i)&1 != 0 && !slices.Contains(lists[i+1:], lists[i]) && !slices.Contains(lists[:i], lists[i]) {
			p.dropCard(lists[i])
		}
	}
	steps := float64(job.Count) * float64(job.Cost)
	open := openWork{steps: steps}
	if info.Big && steps >= workLeast {
		open.class = w.classOf(steps)
	}
	w.open = append(w.open, open)
	w.spent += time.Since(start)
	return true
}

func (w *works) classOf(steps float64) *workClass {
	if w.classes == nil {
		w.classes = map[int]*workClass{}
	}
	key := int(math.Round(2 * math.Log2(steps)))
	c := w.classes[key]
	if c == nil {
		c = &workClass{}
		w.classes[key] = c
	}
	return c
}

// listAt finds the list with its numbers there.
func (cs *cards) listAt(data uint32) *cardList {
	for _, l := range cs.lists {
		if l.kind != "" && l.at == data {
			return l
		}
	}
	return nil
}

// current makes sure that the program can read a list, or also change it.
func (p *Program) current(list uint32, change bool) error {
	if list == 0 || p.unusable != nil {
		return nil
	}
	l := p.cards.listAt(p.u32(list + 8))
	if l == nil || l.stale == 0 && !change {
		return nil
	}
	if p.isSent(l) {
		undone := p.cards.undone
		if err := p.catchUp(); err != nil || undone != p.cards.undone { // then everything is back
			return err
		}
	}
	defer p.markCards()
	if err := p.copyBack(l); err != nil {
		p.fail(err)
		return err
	}
	if change {
		p.dropCard(l)
	}
	return nil
}

// unneeded forgets what the card has of a list that nobody reads anymore.
func (p *Program) unneeded(list uint32) {
	if list == 0 || p.unusable != nil {
		return
	}
	l := p.cards.listAt(p.u32(list + 8))
	if l != nil && p.isSent(l) {
		if err := p.catchUp(); err != nil {
			stop(err)
		}
	}
	if l != nil {
		p.dropCard(l)
		p.markCards()
	}
}

// moved follows a sweep; see movedOnCard in compiler/regions.go.
func (p *Program) moved(from, to uint32) error {
	cs := &p.cards
	switch to {
	case 0: // everything from there on moves or goes
		if err := p.catchUp(); err != nil {
			return err
		}
		cs.floor, cs.moves = from, map[uint32]uint32{}
		defer p.markCards()
		for _, l := range slices.Clone(cs.lists) {
			if l.n > 0 && (l.kind == "" && (l.at >= from || l.up > from) || l.kind == "m" && l.at >= from) {
				if err := p.copyBack(l); err != nil {
					p.fail(err)
					return err
				}
				p.dropCard(l)
			}
		}
	case 1:
		p.moveLists(cs.floor)
	default:
		cs.moves[from] = to
	}
	return nil
}

// moveLists changes the addresses of the lists from the floor on, and forgets those that are
// gone.
func (p *Program) moveLists(floor uint32) {
	defer p.markCards()
	for _, l := range slices.Clone(p.cards.lists) {
		if l.kind == "" || l.at < floor {
			continue
		}
		to, ok := p.cards.moves[l.at]
		if !ok {
			p.dropCard(l)
			continue
		}
		l.low, l.up, l.at = to, l.up-l.low+to, to
	}
	p.cards.moves = nil
}
