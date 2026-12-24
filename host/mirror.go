package host

// mirror copies what a pointer refers to, with everything in it. What was the same
// before is the same in the copy, so an archetype may contain itself. Words are not
// copied, because nothing can change them. "mirror" in loader.js does the same.
func (p *Program) mirror(ptr uint32, t string) uint32 {
	type item struct {
		at     uint32
		layout *layout
	}
	low := p.newLowerer()
	copies := map[uint32]uint32{}
	var todo []item // copies whose parts are still those of the original

	block := func(from, size uint32) uint32 {
		to, err := low.alloc(int(size))
		if err != nil {
			stop(err)
		}
		mem := p.memory() // allocating may have moved it
		copyBytes(mem[to:to+size], mem[from:from+size])
		return to
	}
	twin := func(ptr uint32, l *layout) uint32 {
		if ptr == 0 || l == nil || l.kind == kindString {
			return ptr
		}
		if to, ok := copies[ptr]; ok {
			return to
		}
		if l.kind == kindSpirit {
			l = p.heap.kinds[p.u32(ptr-8)]
		}
		var to uint32
		if l.kind == kindArray {
			length := p.u32(ptr)
			to = block(ptr, l.size)
			data := block(p.u32(ptr+8), length*l.each)
			p.setU32(to+4, length)
			p.setU32(to+8, data)
		} else {
			to = block(ptr-l.before, l.size+l.before) + l.before
		}
		copies[ptr] = to
		if l.elem != nil || l.refs != nil {
			todo = append(todo, item{to, l})
		}
		return to
	}
	fix := func(at uint32, l *layout) { p.setU32(at, twin(p.u32(at), l)) }

	result := twin(ptr, p.heap.layout(p, t))
	for len(todo) > 0 {
		at, l := todo[len(todo)-1].at, todo[len(todo)-1].layout
		todo = todo[:len(todo)-1]
		if l.kind == kindArray {
			data := p.u32(at + 8)
			for i := range p.u32(at) {
				fix(data+i*8, l.elem)
			}
		}
		for _, r := range l.refs {
			fix(at+r.offset, r.layout)
		}
	}
	return result
}
