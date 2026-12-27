package host

import (
	"context"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Several cores
//
// A program has one memory, and one ritual runs at a time. But the compiler adds a
// small module that only multiplies matrices, and a team has one instance of it for
// each core, with a memory of its own. For a big multiplication they get what
// they need, take some rows at a time until none are left, and the results go
// back to the program.
type team struct {
	wasm    []byte // the module
	size    int
	members []*member
	broken  bool // it could not start, so one core does everything

	card   Accelerator                 // if any
	always bool                        // whether to use it even if it is slower
	times  map[int]*[2][]time.Duration // of the team and of the card, for work of about the same size
}

const tries = 2 // of both, to find out what is faster

type member struct {
	mod api.Module
	mm  api.Function
}

const (
	maxPanel   = 64 << 20 // bytes that every member needs a copy of
	memberHeap = 256      // where the data starts; before it is room that the module uses
)

func (p *Program) startTeam() {
	t := &p.team
	compiled, err := p.runtime.CompileModule(quick, t.wasm)
	if err != nil {
		t.broken = true
		return
	}
	for range max(t.size, 1) {
		mod, err := p.runtime.InstantiateModule(quick, compiled, wazero.NewModuleConfig().WithName(""))
		if err != nil {
			t.broken = true
			return
		}
		t.members = append(t.members, &member{mod, mod.ExportedFunction("mm")})
	}
}

// cores does what "mm" in compiler/kernels.go does. It returns false if the
// program has to do it on its own.
func (p *Program) cores(a, panels, c, rows, k, cols uint32) bool {
	t := &p.team
	if t.card == nil || p.works.refused || t.card.Open() != nil {
		return t.size > 1 && p.onCores(a, panels, c, rows, k, cols)
	}
	if t.always {
		return p.onCard(a, panels, c, rows, k, cols) || t.size > 1 && p.onCores(a, panels, c, rows, k, cols)
	}
	size := int(math.Round(2 * math.Log2(float64(rows)*float64(k)*float64(cols))))
	if t.times == nil {
		t.times = map[int]*[2][]time.Duration{}
	}
	times := t.times[size]
	if times == nil {
		times = &[2][]time.Duration{}
		t.times[size] = times
	}
	way := 0
	if len(times[0]) < tries || len(times[1]) < tries {
		if len(times[1]) <= len(times[0]) {
			way = 1
		}
	} else if slices.Min(times[1]) < slices.Min(times[0]) {
		way = 1
	}
	start := time.Now()
	if way == 1 && p.onCard(a, panels, c, rows, k, cols) || way == 0 && p.onCores(a, panels, c, rows, k, cols) {
		if len(times[way]) < tries {
			times[way] = append(times[way], time.Since(start))
		}
		return true
	}
	if len(times[way]) < tries { // it cannot do this
		times[way] = slices.Repeat([]time.Duration{math.MaxInt64}, tries)
	}
	return way == 1 && t.size > 1 && p.onCores(a, panels, c, rows, k, cols)
}

// onCard multiplies on the graphics card.
func (p *Program) onCard(a, panels, c, rows, k, cols uint32) bool {
	mem := p.memory()
	ctx, cancel := context.WithCancel(p.running)
	defer cancel()
	defer context.AfterFunc(p.ctx, cancel)()
	out := mem[c:][:uint64(rows)*uint64(cols)*4]
	done := p.team.card.Multiply(ctx, mem[a:][:uint64(rows)*uint64(k)*4], mem[panels:][:uint64(k)*uint64((cols+7)/8)*32], out, int(rows), int(k), int(cols))
	p.stopIfKilled()
	if !done {
		clear(out)
	}
	return done
}

// onCores multiplies on several cores, or on one if the team has only one.
func (p *Program) onCores(a, panels, c, rows, k, cols uint32) bool {
	t := &p.team
	size := max(t.size, 1)
	panelSize := uint64(k) * uint64((cols+7)/8) * 32
	if t.broken || panelSize > maxPanel {
		return false
	}
	if t.members == nil {
		p.startTeam()
		if t.broken {
			return false
		}
	}
	mem := p.memory()
	panel := mem[panels:][:panelSize]

	// Some rows more than once per core, because cores are not equally fast. But
	// they must not take long, since only between them a stuck call can end.
	step := max((int(rows)/size/3+3)&^3, 4)
	step = min(step, max(int(1<<27/(uint64(k)*uint64(cols)))&^3, 4))
	atA := (memberHeap + uint32(panelSize) + 63) &^ 63
	atC := (atA + uint32(step)*k*4 + 63) &^ 63
	end := uint64(memberHeap) + panelSize + 128 + uint64(step)*4*(uint64(k)+uint64(cols))
	if end > 1<<30 {
		return false
	}
	for _, m := range t.members {
		if have := uint64(m.mod.Memory().Size()); end > have {
			if _, ok := m.mod.Memory().Grow(uint32((end - have + 65535) / 65536)); !ok {
				return false // over the limit for the memory of this program
			}
		}
	}

	var next atomic.Int64
	var failed atomic.Bool
	work := func(m *member) {
		mem2 := m.mod.Memory()
		own, _ := mem2.Read(0, mem2.Size())
		copy(own[memberHeap:], panel)
		for {
			from := int(next.Add(int64(step))) - step
			if from >= int(rows) || failed.Load() || p.running.Err() != nil || p.ctx.Err() != nil {
				return
			}
			n := min(step, int(rows)-from)
			copy(own[atA:], mem[int(a)+from*int(k)*4:][:n*int(k)*4])
			out := own[atC:][:n*int(cols)*4]
			clear(out)
			_, err := m.mm.Call(context.Background(), uint64(atA), memberHeap, uint64(atC), uint64(n), uint64(k), uint64(cols), 64)
			if err != nil {
				failed.Store(true)
				return
			}
			copy(mem[int(c)+from*int(cols)*4:], out)
		}
	}
	var wg sync.WaitGroup
	for _, m := range t.members[1:] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			work(m)
		}()
	}
	work(t.members[0])
	wg.Wait()
	p.stopIfKilled()
	if failed.Load() { // the program starts again with what it had
		t.broken = true
		clear(mem[c:][:uint64(rows)*uint64(cols)*4])
		return false
	}
	return true
}
