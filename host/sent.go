package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"unsafe"
)

// Chants that the program does not wait for
//
// Once a chant has worked on the graphics card, the program goes on while the card is still at
// it. Before the program sees a result, or changes a list that such a chant needs, or anything
// in the memory moves, and when a call ends, it catches up. If the card then says that a chant
// was too much for it, what this one and those after it did is taken back, and the program does
// them, with what it has saved for that; see compiler/redo.go.

type sentChant struct {
	id     int
	job    *Chant
	lists  []*cardList
	before []listState
	save   []byte
	totals []byte // if the program did it after all
}

// listState is how a list was before a chant.
type listState struct {
	fresh   bool // it was not on the card
	stale   uint32
	changed []bool
}

const (
	mostSent     = 64
	mostSentSize = 256 << 20 // bytes of copies, in case that something has to be taken back
)

func newSent(id int, job *Chant, lists []*cardList, save []byte) *sentChant {
	s := &sentChant{id: id, job: job, lists: lists, save: slices.Clone(save)}
	for _, l := range lists {
		s.before = append(s.before, listState{l.held == nil, l.stale, slices.Clone(l.changed)})
	}
	return s
}

func (p *Program) isSent(l *cardList) bool {
	return slices.ContainsFunc(p.cards.sent, func(s *sentChant) bool { return slices.Contains(s.lists, l) })
}

// isInTheWay reports whether a chant with these lists would need others to come back or to go.
func (p *Program) isInTheWay(info *chantInfo, lists []*cardList) bool {
	size, copies := 0, 0
	for i, l := range lists {
		for _, m := range p.cards.lists {
			if m != l && (l.held == nil && m.stale != 0 || info.Lists[i].Write) && l.overlaps(m) {
				return true
			}
		}
		if l.held == nil {
			size += l.size()
		}
	}
	for _, m := range p.cards.lists {
		size += m.size()
	}
	for _, s := range p.cards.sent {
		for i, l := range s.lists {
			if s.job.Lists[i].Write {
				copies += l.size()
			}
		}
	}
	return size > mostOnCard || copies > mostSentSize || len(p.cards.sent) >= mostSent
}

// catchUp waits for what was sent. An error is from the program, or the results are lost.
func (p *Program) catchUp() error {
	sent := p.cards.sent
	if len(sent) == 0 || p.unusable != nil {
		return nil
	}
	p.cards.sent = nil
	var jobs []*Chant
	for _, s := range sent {
		jobs = append(jobs, s.job)
	}
	good, err := p.team.card.(Chanter).Settle(jobs)
	if err != nil {
		err = fmt.Errorf("%s: %w", cardLost, err)
		p.fail(err)
		return err
	}

	if good == len(sent) {
		return nil
	}

	p.cards.undone++
	p.chants[sent[good].id].wary = true
	for _, s := range slices.Backward(sent[good:]) {
		for i, l := range s.lists {
			b := s.before[i]
			l.stale, l.changed = b.stale, b.changed
			if b.fresh {
				l.held = nil
				p.cards.lists = slices.DeleteFunc(p.cards.lists, func(m *cardList) bool { return m == l })
			}
		}
	}
	for _, l := range slices.Clone(p.cards.lists) {
		if err := p.copyBack(l); err != nil {
			p.fail(err)
			return err
		}
		p.dropCard(l)
	}
	p.markCards()
	return p.redo(p.running, sent[good:])
}

// owe notes that the program will ask for the totals of a chant; see compiler/owed.go.
func (p *Program) owe(s *sentChant) {
	if p.cards.owed == nil {
		p.cards.owed = map[uint32]*sentChant{}
	}
	p.cards.debts++
	p.cards.debt = p.cards.debts + 1
	p.cards.owed[p.cards.debt] = s
}

// payUp puts totals where the program expects them.
func (p *Program) payUp(debt uint32) error {
	s := p.cards.owed[debt]
	if s == nil {
		return errors.New("nobody owes these totals")
	}
	if slices.Contains(p.cards.sent, s) {
		p.needed()
		if err := p.catchUp(); err != nil {
			return err
		}
	}
	delete(p.cards.owed, debt)
	info := &p.types.Chants[s.id]
	if s.totals == nil {
		defer p.forgive(s)
		rounds := make([]uint32, len(s.job.Totals))
		data := unsafe.Slice((*byte)(unsafe.Pointer(&rounds[0])), 4*len(rounds))
		if err := p.team.card.(Chanter).Read(s.job.Held, data); err != nil {
			err = fmt.Errorf("%s: %w", cardLost, err)
			p.fail(err)
			return err
		}
		info.addUp(rounds, info.totalsIn(p.memory()))
		return nil
	}
	copy(info.totalsIn(p.memory()), s.totals)
	return nil
}

// forgive frees totals that nobody will ask for anymore.
func (p *Program) forgive(s *sentChant) {
	if s.job.Held != nil {
		p.team.card.(Chanter).Free(s.job.Held)
		s.job.Held = nil
	}
}

func (p *Program) forgiveAll() {
	for _, s := range p.cards.owed {
		p.forgive(s)
	}
	clear(p.cards.owed)
	for _, l := range p.cards.olds {
		p.freeOld(l)
	}
	clear(p.cards.olds)
}

func (p *Program) redo(ctx context.Context, sent []*sentChant) error {
	p.cards.redoing = true
	defer func() { p.cards.redoing = false }()
	for _, s := range sent {
		info := &p.types.Chants[s.id]
		block := func() []byte { return p.memory()[info.Save:][:info.Saved] }
		now := slices.Clone(block()) // the program may be about to start this chant again
		copy(block(), s.save)
		name := fmt.Sprintf("$redo%d", s.id)
		_, err := p.wasm(ctx, name, 0)
		if err == nil {
			_, err = p.wasm(ctx, name, 1)
			if s.job.Held != nil && p.unusable == nil {
				s.totals = slices.Clone(info.totalsIn(p.memory()))
				p.forgive(s)
			}
			if p.unusable == nil {
				p.wasm(quick, name, 2)
			}
		}
		if p.unusable != nil {
			return p.unusable
		}
		copy(block(), now)
		if err != nil {
			return err
		}
	}
	return nil
}
