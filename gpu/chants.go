//go:build windows || !cgo

package gpu

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"github.com/go-webgpu/webgpu/wgpu"
	"github.com/gogpu/gputypes"

	"ritual/gpu/shader"
	"ritual/host"
)

const (
	groupSize = 64                    // rounds, as in the shaders
	mostOnce  = 65535 * groupSize     // that a card can start at once
	carefully = 256 * groupSize       // how many the first time, when nobody knows how long they take
	pause     = 50 * time.Millisecond // how long the card may work before it looks around
	maxChants = 256                   // that stay compiled
	maxSpare  = 64
)

// chants is what the card keeps for chants with @gpu.
type chants struct {
	known map[string]*chant
	have  []kept // buffers, which stay for a while
	spare []kept // those that lists had
	batch batch  // see works.go
	sent  []*sentChant
	seen  int // of how many of those it is known how they went

}

type chant struct {
	pipeline *wgpu.ComputePipeline
	layout   *wgpu.BindGroupLayout
	rate     float64 // rounds for each second
	draw     *drawing
	room     int // which of tapes it needs
}

// tapes says how many rounds at once share how many bytes for their steps on the way back of a
// gradient. If that is not enough for some, the next one is.
var tapes = []struct {
	rounds int
	size   uint64
}{{16384, 64 << 20}, {4096, 64 << 20}, {1024, 64 << 20}, {1024, 256 << 20}, {256, 256 << 20}, {64, 256 << 20}, {64, 1 << 30}}

var errTape = errors.New("a round takes more steps than there is room for")

type kept struct {
	buffer *wgpu.Buffer
	size   uint64
	usage  gputypes.BufferUsage
}

// list is what a program has on the card; see host/cards.go.
type list struct {
	kept
	lost error // why there is nothing in it
}

// newList takes a buffer that nobody needs anymore, or makes one.
func (c *Card) newList(size uint64) (kept, error) {
	k, _, err := c.takeList(size)
	return k, err
}

// takeList also says whether something was in it before.
func (c *Card) takeList(size uint64) (kept, bool, error) {
	best := -1
	for i, k := range c.chants.spare {
		if k.size >= size && k.size <= 2*size+4096 && (best < 0 || k.size < c.chants.spare[best].size) {
			best = i
		}
	}
	if best >= 0 {
		k := c.chants.spare[best]
		c.chants.spare = append(c.chants.spare[:best], c.chants.spare[best+1:]...)
		return k, true, nil
	}
	k, err := c.makeBuffer(size, listUsage)
	return k, false, err
}

// put away a buffer for the next list.
func (c *Card) put(k kept) {
	s := &c.chants
	if k.buffer != nil {
		s.spare = append(s.spare, k)
	}
	if len(s.spare) > maxSpare {
		c.flush() // what waits may need it
		s.spare[0].destroy()
		s.spare = s.spare[1:]
	}
}

func (k kept) destroy() {
	if k.buffer != nil {
		k.buffer.Destroy()
		k.buffer.Release()
	}
}

// Free is for host.Chanter.
func (c *Card) Free(held any) {
	if l, ok := held.(*list); ok {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.put(l.kept)
		l.kept = kept{}
		if c.timer != nil {
			c.timer.Reset(idle)
		}
	}
}

// Copy is for host.Chanter.
func (c *Card) Copy(held any, size int) (copied any, err error) {
	l, ok := held.(*list)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !ok || l.buffer == nil {
		return nil, errors.New("the list is gone")
	}
	c.flush()
	if l.lost != nil {
		return nil, l.lost
	}
	defer c.timer.Reset(idle)
	defer func() {
		if r := recover(); r != nil {
			c.failures, copied, err = 3, nil, fmt.Errorf("%v", r)
		}
	}()
	var to kept
	err = c.try(func() (err error) {
		if to, err = c.newList(roundUp(size)); err != nil {
			return err
		}
		encoder := c.device.CreateCommandEncoder(nil)
		encoder.CopyBufferToBuffer(l.buffer, 0, to.buffer, 0, roundUp(size))
		commands := encoder.Finish(nil)
		encoder.Release()
		if commands == nil {
			return errors.New("the work was refused")
		}
		c.queue.Submit(commands)
		commands.Release()
		return nil
	})
	if err != nil {
		c.put(to)
		return nil, err
	}
	return &list{kept: to}, nil
}

// Read is for host.Chanter.
func (c *Card) Read(held any, to []byte) (err error) {
	l, ok := held.(*list)
	c.mu.Lock()
	defer c.mu.Unlock()
	if !ok || l.buffer == nil {
		return errors.New("the list is gone")
	}
	c.flush()
	if l.lost != nil {
		return l.lost
	}
	c.chants.batch.ahead = 0
	if len(to) == 0 {
		return nil
	}
	defer c.timer.Reset(idle)
	defer func() {
		if r := recover(); r != nil {
			c.failures, err = 3, fmt.Errorf("%v", r)
		}
	}()
	size := roundUp(len(to))
	var result *wgpu.Buffer
	var commands *wgpu.CommandBuffer
	err = c.try(func() (err error) {
		result, err = c.chantBuffer(2, size, backUsage)
		if err != nil {
			return err
		}
		encoder := c.device.CreateCommandEncoder(nil)
		encoder.CopyBufferToBuffer(l.buffer, 0, result, 0, size)
		commands = encoder.Finish(nil)
		encoder.Release()
		if commands == nil {
			return errors.New("the work was refused")
		}
		return nil
	})
	if commands != nil {
		defer commands.Release()
	}
	if err != nil {
		return err
	}
	err = c.try(func() error {
		c.queue.Submit(commands)
		return c.mapBack(result, size)
	})
	if err != nil {
		return err
	}
	defer result.Unmap()
	from := mapped(result, size)
	if from == nil {
		return errors.New("the result cannot be read")
	}
	copy(to, unsafe.Slice((*byte)(from), size))
	return nil
}

// mapBack lets this program read a buffer that work which was sent has written.
//
// Without waiting for the card first, the library now and then says that the buffer is there
// while its last numbers are still those of the read before. See TestReadBack.
func (c *Card) mapBack(b *wgpu.Buffer, size uint64) error {
	c.device.Poll(true)
	return b.MapAsync(c.device, wgpu.MapModeRead, 0, size)
}

// mapped returns the memory of a buffer after mapBack. The processor may still have cached some
// of what was there the last time, and with some drivers it does not notice that the card has
// written there since; then a few numbers would be old ones.
func mapped(b *wgpu.Buffer, size uint64) unsafe.Pointer {
	from := b.GetMappedRange(0, size)
	if from != nil {
		dropLines(from, uintptr(size))
	}
	return from
}

func (c *chants) free() {
	c.batch.inputs = nil
	for _, k := range c.spare {
		k.destroy()
	}
	c.spare = nil
	for _, k := range c.have {
		k.destroy()
	}
	c.have = nil
	for _, p := range c.known {
		if p.draw != nil {
			p.draw.free()
		}
	}
}

const (
	inputUsage = gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst
	listUsage  = gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst | gputypes.BufferUsageCopySrc
	backUsage  = gputypes.BufferUsageMapRead | gputypes.BufferUsageCopyDst
)

// buffer returns number i, with at least that size.
func (c *Card) chantBuffer(i int, size uint64, usage gputypes.BufferUsage) (*wgpu.Buffer, error) {
	for len(c.chants.have) <= i {
		c.chants.have = append(c.chants.have, kept{})
	}
	k := &c.chants.have[i]
	if k.buffer != nil && k.size >= size && k.usage == usage {
		return k.buffer, nil
	}
	k.destroy()
	*k = kept{}
	made, err := c.makeBuffer(size, usage)
	*k = made
	return made.buffer, err
}

func (c *Card) makeBuffer(size uint64, usage gputypes.BufferUsage) (kept, error) {
	if size > c.limit&^15 {
		return kept{}, errors.New("too much for a buffer")
	}
	size = min((size+4095)&^4095, c.limit&^15)
	b := c.device.CreateBuffer(&wgpu.BufferDescriptor{Usage: usage, Size: size})
	if b == nil {
		return kept{}, errors.New("no memory")
	}
	return kept{b, size, usage}, nil
}

// compiled returns the program for a chant; one that does not compile has no pipeline.
func (c *Card) compiled(library, code string) *chant {
	if known := c.chants.known[code]; known != nil {
		return known
	}
	if c.chants.known == nil || len(c.chants.known) >= maxChants {
		c.flush()
		for _, old := range c.chants.known {
			if old.pipeline != nil {
				old.layout.Release()
				old.pipeline.Release()
			}
			if old.draw != nil {
				old.draw.free()
				old.draw.pipeline.Release()
			}
		}
		c.chants.known = map[string]*chant{}
	}
	out := &chant{}
	c.chants.known[code] = out
	err := c.try(func() (err error) {
		module := c.device.CreateShaderModuleWGSL(library + code)
		if module == nil {
			return errors.New("the shader does not compile")
		}
		defer module.Release()
		out.pipeline = c.device.CreateComputePipelineSimple(nil, module, "main")
		if out.pipeline == nil {
			return errors.New("the shader does not work")
		}
		out.layout = out.pipeline.GetBindGroupLayout(0)
		out.draw, err = c.newDrawing(module, code)
		return err
	})
	if err != nil {
		out.pipeline = nil
		lastError = err
	}
	return out
}

var lastError error // for the tests

// LastError tells why the card could not do something, for tests.
func LastError() error { return lastError }

// Chant runs a chant with @gpu; see host.Chanter.
func (c *Card) Chant(ctx context.Context, job *host.Chant) (ok bool) {
	if c.Open() != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.failures > 2 || ctx.Err() != nil {
		return false
	}
	if c.timer == nil {
		c.timer = time.AfterFunc(idle, c.rest)
	}
	defer c.timer.Reset(idle)
	defer func() {
		if r := recover(); r != nil {
			c.failures, ok = 3, false
		}
	}()
	program := c.compiled(shader.Chant, job.Code)
	if program.pipeline == nil || job.Back != "" && c.compiled(shader.Chant, job.Back).pipeline == nil {
		return false
	}
	c.flush()
	err := c.chant(ctx, program, job)
	for err == errTape && program.room+1 < len(tapes) {
		program.room++
		err = c.chant(ctx, program, job)
	}
	if err != nil {
		lastError = err
		if ctx.Err() == nil && !job.Fault {
			c.look()
			c.chants.free()
		}
	}
	return err == nil
}

func roundUp(n int) uint64 { return uint64(max(n+3, 16)) &^ 3 }

// chant asks for errors before each Submit: the library ends this process if it gets
// something invalid.
func (c *Card) chant(ctx context.Context, program *chant, job *host.Chant) (err error) {
	var in, out, result *wgpu.Buffer
	var group *wgpu.BindGroup
	var totals uint64
	lists := make([]*list, len(job.Lists))
	saved := make([]kept, len(job.Lists)) // copies of what the chant changes, until it has worked
	var sums *list                        // the totals, if nobody waits
	defer func() {
		if r := recover(); r != nil {
			c.failures, err = 3, fmt.Errorf("%v", r)
		}
		worked := err == nil
		if worked && job.Sent {
			c.chants.sent = append(c.chants.sent, &sentChant{job, lists, saved, fresh(job), sums})
			if sums != nil {
				job.Held = sums
			}
			for i, l := range lists {
				job.Lists[i].Held = l
			}
			return
		}
		if sums != nil {
			c.put(sums.kept)
		}
		for i, l := range lists {
			switch {
			case l == nil:
			case worked:
				job.Lists[i].Held = l
				c.put(saved[i])
			case job.Lists[i].Held == nil:
				l.destroy()
			case saved[i].buffer != nil:
				l.destroy()
				l.kept = saved[i]
			}
		}
	}()
	err = c.try(func() (err error) {
		inputs := uint64(len(job.Inputs)+15) &^ 15
		totals = roundUp(4 + 4*len(job.Totals))
		in, err = c.chantBuffer(0, inputs, inputUsage)
		if err != nil {
			return err
		}
		out, err = c.chantBuffer(1, totals, listUsage)
		if err != nil {
			return err
		}
		entries := []wgpu.BindGroupEntry{wgpu.BufferBindingEntry(0, in, 0, inputs), wgpu.BufferBindingEntry(1, out, 0, totals)}
		c.queue.WriteBuffer(in, 0, append(job.Inputs[:len(job.Inputs):len(job.Inputs)], make([]byte, int(inputs)-len(job.Inputs))...))
		c.queue.WriteBuffer(out, 0, make([]byte, 4)) // no fault yet
		for i, l := range job.Lists {
			size := roundUp(l.Size)
			if l.Held != nil {
				lists[i] = l.Held.(*list)
				if lists[i].lost != nil {
					return lists[i].lost
				}
			} else {
				b, err := c.newList(size)
				if err != nil {
					return err
				}
				lists[i] = &list{kept: b}
				if len(l.Data) > 0 {
					c.queue.WriteBuffer(b.buffer, 0, l.Data)
				}
			}
			if l.Held != nil && l.Write {
				if saved[i], err = c.newList(size); err != nil {
					return err
				}
			}
			entries = append(entries, wgpu.BufferBindingEntry(uint32(2+i), lists[i].buffer, 0, size))
		}
		result, err = c.chantBuffer(2, totals, backUsage)
		if err != nil {
			return err
		}
		if job.Tape {
			size := min(tapes[program.room].size, c.limit&^15)
			tape, err := c.chantBuffer(6, size, listUsage)
			if err != nil {
				return err
			}
			entries = append(entries, wgpu.BufferBindingEntry(uint32(len(entries)), tape, 0, size))
		}
		if program.draw != nil {
			if err := c.fit(program.draw, job.Inputs); err != nil {
				return err
			}
			entries = append(entries, wgpu.TextureBindingEntry(uint32(len(entries)), program.draw.views[0]))
		}
		group = c.device.CreateBindGroupSimple(program.layout, entries)
		if group == nil {
			return errors.New("the buffers do not fit the shader")
		}
		return nil
	})
	if group != nil {
		defer group.Release()
	}
	if err != nil {
		return err
	}

	later := job.Later
	var flags *wgpu.Buffer
	if later {
		if c.unseen() >= mostFlags {
			c.look()
		}
		err := c.try(func() (err error) {
			if len(job.Totals) > 0 {
				k, err := c.newList(roundUp(4 * len(job.Totals)))
				if err != nil {
					return err
				}
				sums = &list{kept: k}
			}
			flags, err = c.chantBuffer(4, 4*mostFlags, listUsage)
			return err
		})
		if err != nil {
			return err
		}
	}
	for first := 0; first < job.Count; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := carefully
		if program.rate > 0 {
			n = max(groupSize, int(min(program.rate*pause.Seconds(), mostOnce))/groupSize*groupSize)
		}
		if job.Tape {
			n = min(n, tapes[program.room].rounds)
		}
		n = min(n, job.Count-first)
		last := first+n >= job.Count
		start := time.Now()
		var commands *wgpu.CommandBuffer
		err := c.try(func() error {
			if first > 0 {
				at := uint32(first)
				c.queue.WriteBuffer(in, 0, unsafe.Slice((*byte)(unsafe.Pointer(&at)), 4))
			}
			encoder := c.device.CreateCommandEncoder(nil)
			for i, s := range saved {
				if first == 0 && s.buffer != nil {
					encoder.CopyBufferToBuffer(lists[i].buffer, 0, s.buffer, 0, roundUp(job.Lists[i].Size))
				}
			}
			if program.draw != nil && first == 0 {
				i := program.draw.corners
				corners, err := program.draw.draw(c, encoder, lists[i].buffer, job.Lists[i].Size)
				if err != nil {
					encoder.Release()
					return err
				}
				defer corners.Release()
			}
			pass := encoder.BeginComputePass(nil)
			pass.SetPipeline(program.pipeline)
			pass.SetBindGroup(0, group, nil)
			pass.DispatchWorkgroups(uint32((n+groupSize-1)/groupSize), 1, 1)
			pass.End()
			pass.Release()
			if last && later {
				encoder.CopyBufferToBuffer(out, 0, flags, uint64(4*c.unseen()), 4)
				if sums != nil {
					encoder.CopyBufferToBuffer(out, 4, sums.buffer, 0, uint64(4*len(job.Totals)))
				}
			} else if last {
				encoder.CopyBufferToBuffer(out, 0, result, 0, totals)
			}
			commands = encoder.Finish(nil)
			encoder.Release()
			if commands == nil {
				return errors.New("the work was refused")
			}
			return nil
		})
		if err != nil {
			if commands != nil {
				commands.Release()
			}
			return err
		}
		err = c.try(func() error {
			c.queue.Submit(commands)
			commands.Release()
			if !later || !last { // the card has to look around in between
				c.device.Poll(true)
			}
			return nil
		})
		if err != nil {
			return err
		}
		if later && last {
			job.Sent = true
			return nil
		}
		first += n
		// A few rounds say little, because starting takes time as well.
		if rate := float64(n) / time.Since(start).Seconds(); n >= carefully || program.rate == 0 {
			program.rate = min(rate, max(4*program.rate, carefully/pause.Seconds()*4))
		}
	}

	if err := c.try(func() error { return c.mapBack(result, totals) }); err != nil {
		return err
	}
	defer result.Unmap()
	from := mapped(result, totals)
	if from == nil {
		return errors.New("the result cannot be read")
	}
	words := unsafe.Slice((*uint32)(from), totals/4)
	if job.Tape && words[0] == 2 {
		return errTape
	}
	if words[0] != 0 {
		job.Fault = true
		return errors.New("a round found something that only the processor can deal with")
	}
	copy(job.Totals, words[1:])
	return nil
}
