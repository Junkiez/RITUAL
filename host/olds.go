package host

import "encoding/binary"

// Lists as they were before a chant
//
// The way back of a gradient needs what the rounds have read; see compiler/backward.go. If that
// may change, by the chant or later, the host keeps a copy from before the chant, if possible on
// the card. The program says that it wants one with a number other than 0 in the words of the
// shader for the way back, and finds there which one it is. The chant back takes the copy, or
// the program says that nobody needs it. The rest goes when the call ends.

// oldsOf returns which copies a chant back takes, or will take.
func (p *Program) oldsOf(info *chantInfo) (out []uint32) {
	for _, l := range info.Lists {
		if l.Old != 0 {
			out = append(out, p.u32(info.At+4*uint32(l.Old)))
		}
	}
	return out
}

// keepOlds makes the copies for the chant back, before the one there starts. That one has the
// lists.
func (p *Program) keepOlds(card Chanter, back *chantInfo, lists []*cardList) bool {
	var made []uint32
	size := 0
	for _, l := range p.cards.olds {
		size += l.size()
	}
	for i := range back.Lists {
		info := &back.Lists[i]
		word := back.At + 4*uint32(info.Old)
		if info.Old == 0 || p.u32(word) == 0 {
			continue
		}
		mem := p.memory()
		at := p.u32(back.At + 4*uint32(info.Word))
		n, data := int(binary.LittleEndian.Uint32(mem[at:])), binary.LittleEndian.Uint32(mem[at+8:])
		var from *cardList
		for _, l := range lists {
			if l.is(info, data, n) {
				from = l
			}
		}
		if from == nil {
			from = p.cards.find(info, data, n)
		}
		if from == nil {
			from = newCardList(mem, info, data, n)
		}
		old := &cardList{kind: from.kind, n: n, fields: from.fields, changed: make([]bool, len(from.fields))}
		size += old.size()
		var err error
		if from.held != nil {
			old.held, err = card.Copy(from.held, old.size())
		} else {
			old.data = append([]byte(nil), from.read(mem)...)
		}
		if err != nil || size > mostOnCard {
			p.freeOld(old)
			p.dropOlds(made)
			return false
		}
		if p.cards.olds == nil {
			p.cards.olds = map[uint32]*cardList{}
		}
		p.cards.old = max(p.cards.old+1, 1)
		p.cards.olds[p.cards.old] = old
		p.setU32(word, p.cards.old)
		made = append(made, p.cards.old)
	}
	return true
}

func (p *Program) dropOlds(numbers []uint32) {
	for _, number := range numbers {
		if l := p.cards.olds[number]; l != nil {
			p.freeOld(l)
			delete(p.cards.olds, number)
		}
	}
}

func (p *Program) freeOld(l *cardList) {
	if l.held != nil {
		p.team.card.(Chanter).Free(l.held)
		l.held = nil
	}
}
