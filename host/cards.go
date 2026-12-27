package host

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

// Lists on the graphics card
//
// What a chant has used stays there for the next one, so the memory of the program may be
// behind. The program asks before it reads or changes such a list; see compiler/cards.go,
// where the kinds are explained. Package host does so itself when it reads values, moves
// them, or when rituals run in the middle of others.

type cards struct {
	lists  []*cardList
	stale  uint32            // kinds of which the card has something newer
	masks  map[string]uint32 // the kinds in a value of each type
	copied time.Duration     // how long copying back has taken
	trip   time.Duration     // of the fastest chant, as long as the program waited for it
	last   *chantTimes       // of the last chant, if that was timed on the card
	trial  *chantTimes       // the same, for the chants that draw what it noted

	olds map[uint32]*cardList // copies for gradients; see olds.go
	old  uint32               // the number of the last one

	owed    map[uint32]*sentChant // chants whose totals the program will ask for
	debt    uint32                // the number of the last one, or 1
	debts   uint32                // how many there were
	sent    []*sentChant          // nobody knows yet whether they are right; see sent.go
	undone  int                   // how often some were not
	redoing bool                  // the program does some again, so nothing else may run

	floor uint32            // of a sweep
	moves map[uint32]uint32 // where lists were and are
}

// cardList is a list that the card has or gets.
type cardList struct {
	kind    string
	n       int
	at      uint32   // of its data
	fields  [][3]any // of its archetypes
	places  []uint32 // of these
	single  bool     // whether none of them is there twice, as far as is known
	low, up uint32   // where they are
	apart   map[*cardList]bool

	held    any
	data    []byte // of a copy that is not on the card
	uses    uint32
	stale   uint32 // kinds that are newer on the card
	changed []bool // which fields
}

const (
	mostOnCard = 512 << 20 // bytes for one program
	cardLost   = "the graphics card failed, and some results were only there"
)

func newCardList(mem []byte, info *chantList, at uint32, n int) *cardList {
	l := &cardList{kind: info.Kind, n: n, at: at, fields: info.Fields, uses: info.Uses, changed: make([]bool, len(info.Fields))}
	if l.kind != "" {
		l.low, l.up = at, at+uint32(n*widths[l.kind])
		return l
	}
	l.readPlaces(mem)
	if n > 0 {
		l.low, l.up = slices.Min(l.places), slices.Max(l.places)+1
	}
	return l
}

func (l *cardList) is(info *chantList, at uint32, n int) bool {
	return l.at == at && l.n == n && l.kind == info.Kind
}

func (cs *cards) find(info *chantList, at uint32, n int) *cardList {
	for _, l := range cs.lists {
		if l.is(info, at, n) {
			return l
		}
	}
	return nil
}

// size is what it takes on the card.
func (l *cardList) size() int {
	if l.kind != "" {
		if l.kind == "3" {
			return 16 * l.n
		}
		return 4 * lanesOf(l.kind) * l.n
	}
	size := 0
	for _, f := range l.fields {
		size += 4 * lanesOf(f[1].(string))
	}
	return size * l.n
}

// overlaps reports whether two lists have something in common.
func (l *cardList) overlaps(m *cardList) bool {
	if (l.kind == "") != (m.kind == "") || l.n == 0 || m.n == 0 || l.low >= m.up || m.low >= l.up {
		return false
	}
	if l.kind != "" {
		return true
	}
	if known, ok := l.apart[m]; ok {
		return !known
	}
	if l.apart == nil {
		l.apart = map[*cardList]bool{}
	}
	l.apart[m] = !share(l.places, m.places)
	return !l.apart[m]
}

// makeRoom prepares for a chant with these lists.
func (p *Program) makeRoom(lists []*cardList) error {
	size := 0
	for _, l := range lists {
		if l.held != nil {
			continue
		}
		size += l.size()
		for _, m := range p.cards.lists {
			if m.stale != 0 && l.overlaps(m) {
				if err := p.copyBack(m); err != nil {
					return err
				}
			}
		}
	}
	if size == 0 {
		return nil
	}
	for _, m := range p.cards.lists {
		size += m.size()
	}
	if size <= mostOnCard {
		return nil
	}
	for _, m := range slices.Clone(p.cards.lists) {
		if !slices.Contains(lists, m) {
			if err := p.copyBack(m); err != nil {
				return err
			}
			p.dropCard(m)
		}
	}
	return nil
}

func (p *Program) keepCard(l *cardList, held any) {
	if l.held == nil {
		l.held = held
		p.cards.lists = append(p.cards.lists, l)
	} else if l.held != held { // the chant has the same list twice
		p.team.card.(Chanter).Free(held)
	}
}

// changedOnCard notes what a chant has changed.
func (p *Program) changedOnCard(l *cardList, info *chantList) {
	l.stale |= info.Writes
	for i, f := range info.Fields {
		l.changed[i] = l.changed[i] || f[2].(bool)
	}
	for _, m := range slices.Clone(p.cards.lists) {
		if m != l && l.overlaps(m) {
			p.dropCard(m)
		}
	}
}

func (p *Program) dropCard(l *cardList) {
	i := slices.Index(p.cards.lists, l)
	if i < 0 {
		return
	}
	p.cards.lists = slices.Delete(p.cards.lists, i, i+1)
	p.team.card.(Chanter).Free(l.held)
	l.held = nil
	for _, m := range p.cards.lists {
		delete(m.apart, l)
	}
}

// copyBack makes the memory as new as the card.
func (p *Program) copyBack(l *cardList) error {
	if l.stale == 0 {
		return nil
	}
	p.needed()
	start := time.Now()
	mem := p.memory()
	var data []byte
	direct := l.kind != "" && strings.Contains("f i 2 3 4", l.kind)
	if direct {
		data = mem[l.at:][:l.size()]
	} else {
		data = make([]byte, l.size())
	}
	if err := p.team.card.(Chanter).Read(l.held, data); err != nil {
		return fmt.Errorf("%s: %w", cardLost, err)
	}
	if !direct {
		l.write(mem, data)
	}
	l.stale = 0
	clear(l.changed)
	p.cards.copied += time.Since(start)
	p.waited(time.Since(start))
	return nil
}

// fetch makes sure that the program can read some kinds, and change others.
func (p *Program) fetch(reads, writes uint32) error {
	if len(p.cards.lists) == 0 || p.unusable != nil {
		return nil
	}
	if slices.ContainsFunc(p.cards.lists, func(l *cardList) bool { return l.stale&reads != 0 || l.uses&writes != 0 && p.isSent(l) }) {
		if err := p.catchUp(); err != nil {
			return err
		}
	}
	defer p.markCards()
	for _, l := range slices.Clone(p.cards.lists) {
		if l.stale&reads != 0 || l.uses&writes != 0 {
			if err := p.copyBack(l); err != nil {
				p.fail(err) // what is left is a mixture of old and new
				return err
			}
		}
		if l.uses&writes != 0 {
			p.dropCard(l)
		}
	}
	return nil
}

const everything = math.MaxUint32

// lost ends the call that is running, and the program.
func (p *Program) lost(err error) {
	p.fail(err)
	stop(err)
}

// markCards tells the program what the card has.
func (p *Program) markCards() {
	if p.types.Cards == nil || p.unusable != nil {
		return
	}
	uses := uint32(0)
	p.cards.stale = 0
	for _, l := range p.cards.lists {
		uses |= l.uses
		p.cards.stale |= l.stale
	}
	p.setU32(p.types.Cards.At, p.cards.stale)
	p.setU32(p.types.Cards.At+4, uses)
}

// look is for a value that package host is going to read.
func (p *Program) look(t string) error {
	if p.cards.stale == 0 {
		return nil
	}
	if p.unusable != nil {
		return errors.New(cardLost)
	}
	mask, ok := p.cards.masks[t]
	if !ok {
		if p.cards.masks == nil {
			p.cards.masks = map[string]uint32{}
		}
		mask = p.kindsIn(t, map[string]bool{})
		p.cards.masks[t] = mask
	}
	if mask&p.cards.stale == 0 {
		return nil
	}
	return p.fetch(mask, 0)
}

// lookAt is for a list that package host is going to read.
func (p *Program) lookAt(list uint32, t string) error {
	if p.cards.stale == 0 {
		return nil
	}
	if elem, ok := strings.CutSuffix(t, "]"); ok && p.unusable == nil {
		switch elem[:strings.LastIndexByte(elem, '[')] {
		case "number", "float", "half", "byte", "tiny", "int", "float2", "float3", "float4":
			return p.current(list, false)
		}
	}
	return p.look(t)
}

func (p *Program) kindsIn(t string, seen map[string]bool) uint32 {
	t = strings.TrimSuffix(t, "?")
	if seen[t] {
		return 0
	}
	seen[t] = true
	bit := func(kind string) uint32 {
		if i := slices.Index(p.types.Cards.Kinds, kind); i >= 0 {
			return 1 << min(i, 31)
		}
		return 0
	}
	switch {
	case slices.Contains(p.types.Spirits, t):
		return everything
	case t == "float4x4":
		return bit("float4x4")
	case strings.HasSuffix(t, "]"):
		of := t[:strings.LastIndexByte(t, '[')]
		return bit("[]"+of) | p.kindsIn(of, seen)
	}
	out := uint32(0)
	for _, f := range p.types.Archetypes[t] {
		out |= bit(t+"."+f[0]) | p.kindsIn(f[1], seen)
	}
	return out
}

func (l *cardList) readPlaces(mem []byte) {
	l.places, l.single = make([]uint32, l.n), true
	for i := range l.places {
		l.places[i] = binary.LittleEndian.Uint32(mem[int(l.at)+8*i:])
		l.single = l.single && (i == 0 || l.places[i] > l.places[i-1])
	}
}

// areApart reports whether no two lists share something that the rounds change. Then
// their order matters.
func areApart(infos []chantList, lists []*cardList) bool {
	for i, l := range lists {
		write := infos[i].Write
		if l.kind == "" && write && !l.single {
			if hasTwice(l.places) {
				return false
			}
			l.single = true
		}
		for j, m := range lists[:i] {
			if infos[i].Old+infos[j].Old == 0 && (write || infos[j].Write) && l.n > 0 && (l == m || l.overlaps(m)) {
				return false
			}
		}
	}
	return true
}

func hasTwice(places []uint32) bool {
	s := slices.Sorted(slices.Values(places))
	return len(slices.Compact(s)) < len(places)
}

func share(a, b []uint32) bool {
	seen := make(map[uint32]bool, len(a))
	for _, x := range a {
		seen[x] = true
	}
	return slices.ContainsFunc(b, func(x uint32) bool { return seen[x] })
}

// widths are the bytes of an element in memory. Those that also take as many on the card
// go there as they are.
var widths = map[string]int{"f": 4, "i": 4, "2": 8, "3": 16, "4": 16, "w": 8, "m": 8, "h": 2, "b": 1, "t": 1}

func (l *cardList) read(mem []byte) []byte {
	le := binary.LittleEndian
	if l.kind == "" {
		size := 0
		for _, f := range l.fields {
			size += 4 * lanesOf(f[1].(string))
		}
		out := make([]byte, 0, size*l.n)
		for _, at := range l.places {
			for _, f := range l.fields {
				from := mem[int(at)+int(f[0].(float64)):]
				switch kind := f[1].(string); kind {
				case "f":
					out = le.AppendUint32(out, math.Float32bits(float32(math.Float64frombits(le.Uint64(from)))))
				case "i":
					out = le.AppendUint32(out, uint32(int32(math.Float64frombits(le.Uint64(from)))))
				case "m":
					out = append(out, mem[le.Uint32(mem[le.Uint32(from)+8:]):][:64]...)
				default:
					out = append(out, from[:4*lanesOf(kind)]...)
				}
			}

		}
		return out
	}
	data := mem[l.at:][:l.n*widths[l.kind]]
	switch l.kind {
	case "f", "i", "2", "3", "4":
		return data
	}
	out := make([]byte, 0, l.n*4*lanesOf(l.kind))
	for i := range l.n {
		switch l.kind {
		case "w":
			out = append(out, data[8*i:][:4]...)
		case "m":
			out = append(out, mem[le.Uint32(mem[le.Uint32(data[8*i:])+8:]):][:64]...)
		case "h":
			out = le.AppendUint32(out, math.Float32bits(fromHalf(le.Uint16(data[2*i:]))))
		case "b":
			out = le.AppendUint32(out, uint32(data[i]))
		case "t":
			out = le.AppendUint32(out, uint32(int32(int8(data[i]))))
		}
	}
	return out
}

func (l *cardList) write(mem, from []byte) {
	le := binary.LittleEndian
	if l.kind == "" {
		for _, at := range l.places {
			for i, f := range l.fields {
				kind := f[1].(string)
				n := 4 * lanesOf(kind)
				if l.changed[i] {
					to := mem[int(at)+int(f[0].(float64)):]
					switch kind {
					case "f":
						le.PutUint64(to, math.Float64bits(float64(math.Float32frombits(le.Uint32(from)))))
					case "i":
						le.PutUint64(to, math.Float64bits(float64(int32(le.Uint32(from)))))
					default:
						copy(to, from[:n])
					}
				}
				from = from[n:]
			}
		}
		return
	}
	to := mem[l.at:]
	switch l.kind {
	case "f", "i", "2", "3", "4": // see copyBack
		return
	}
	for i := range l.n {
		switch l.kind {
		case "w":
			copy(to[8*i:], from[4*i:][:4])
		case "h":
			le.PutUint16(to[2*i:], toHalf(math.Float32frombits(le.Uint32(from[4*i:]))))
		default:
			to[i] = from[4*i]
		}
	}
}
