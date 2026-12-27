//go:build windows || !cgo

package gpu

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-webgpu/webgpu/wgpu"

	"ritual/gpu/shader"
	"ritual/host"
)

// Every write and every submission takes a driver about 150 µs, however small it is. So
// operations on matrices wait here until there are some of them, or until somebody needs a
// result.
const (
	slot         = 256 // bytes of the buffer with what the shaders need; offsets have to be multiples of it
	mostTogether = 64
	mostSteps    = 1 << 30 // for one shader, before the card may do something else
	enough       = 1 << 27 // steps that are worth sending at once
	mostAhead    = 1 << 35 // steps that nobody has waited for
)

type batch struct {
	encoder *wgpu.CommandEncoder
	pass    *wgpu.ComputePassEncoder
	groups  []*wgpu.BindGroup
	inputs  []byte
	made    []*list // results
	steps   float64
	ahead   float64 // steps that were sent since somebody has waited
}

// Work is for host.Worker.
func (c *Card) Work(ctx context.Context, job *host.Work) (ok bool) {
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
	program := c.compiled(shader.Work, job.Code)
	if program.pipeline == nil {
		return false
	}
	var fresh []*list
	defer func() {
		if r := recover(); r != nil {
			c.failures, ok = 3, false
		}
		if !ok {
			for _, l := range fresh {
				l.destroy()
			}
		}
	}()
	b := &c.chants.batch
	most := max(groupSize, min(mostSteps/max(job.Cost, 1), mostOnce)/groupSize*groupSize)
	parts := (job.Count + most - 1) / most
	if parts > mostTogether {
		return false
	}
	if len(b.inputs)+parts*slot > mostTogether*slot {
		c.flush()
	}
	held := make([]*list, len(job.Lists))
	err := c.try(func() error {
		in, err := c.chantBuffer(3, mostTogether*slot, inputUsage)
		if err != nil {
			return err
		}
		entries := make([]wgpu.BindGroupEntry, 1, 1+len(job.Lists))
		for i, l := range job.Lists {
			size := roundUp(l.Size)
			if l.Held != nil {
				held[i] = l.Held.(*list)
				if held[i].lost != nil {
					return held[i].lost
				}
			} else {
				k, used, err := c.takeList(size)
				if err != nil {
					return err
				}
				held[i] = &list{kept: k}
				fresh = append(fresh, held[i])
				if len(l.Data) > 0 {
					if used { // what waits may still need what was there before
						c.flush()
					}
					c.queue.WriteBuffer(k.buffer, 0, l.Data)
				}
			}
			entries = append(entries, wgpu.BufferBindingEntry(uint32(2+i), held[i].buffer, 0, size))
		}
		var groups []*wgpu.BindGroup
		start := len(b.inputs)
		for part := range parts {
			entries[0] = wgpu.BufferBindingEntry(0, in, uint64(start+part*slot), uint64(len(job.Inputs)))
			group := c.device.CreateBindGroupSimple(program.layout, entries)
			if group == nil {
				return errors.New("the buffers do not fit the shader")
			}
			groups = append(groups, group)
		}
		if b.pass == nil {
			b.encoder = c.device.CreateCommandEncoder(nil)
			b.pass = b.encoder.BeginComputePass(nil)
		}
		b.pass.SetPipeline(program.pipeline)
		for part, group := range groups {
			first := part * most
			b.inputs = append(b.inputs, make([]byte, slot)...)
			to := b.inputs[start+part*slot:]
			copy(to, job.Inputs)
			to[0], to[1], to[2], to[3] = byte(first), byte(first>>8), byte(first>>16), byte(first>>24)
			b.pass.SetBindGroup(0, group, nil)
			b.pass.DispatchWorkgroups(uint32((min(most, job.Count-first)+groupSize-1)/groupSize), 1, 1)
		}
		b.groups = append(b.groups, groups...)
		return nil
	})
	if err != nil {
		lastError = err
		return false
	}
	for i, l := range held {
		if job.Lists[i].Write {
			b.made = append(b.made, l)
		}
	}
	b.steps += float64(job.Count) * float64(job.Cost)
	if b.steps > enough || len(b.inputs) >= mostTogether*slot {
		c.flush()
	}
	for i := range job.Lists {
		job.Lists[i].Held = held[i]
	}
	return true
}

// flush sends what waits. If that fails, the results are lost.
func (c *Card) flush() {
	b := &c.chants.batch
	if b.pass == nil {
		return
	}
	var commands *wgpu.CommandBuffer
	err := func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				c.failures, err = 3, fmt.Errorf("%v", r)
			}
		}()
		if err := c.try(func() error { // the library ends this process if it gets something invalid
			b.pass.End()
			b.pass.Release()
			commands = b.encoder.Finish(nil)
			b.encoder.Release()
			if commands == nil {
				return errors.New("the work was refused")
			}
			return nil
		}); err != nil {
			return err
		}
		return c.try(func() error {
			c.queue.WriteBuffer(c.chants.have[3].buffer, 0, b.inputs)
			c.queue.Submit(commands)
			return nil
		})
	}()
	if commands != nil {
		commands.Release()
	}
	if err != nil {
		lastError = err
		for _, l := range b.made {
			l.lost = err
		}
	}
	for _, g := range b.groups {
		g.Release()
	}
	b.ahead += b.steps
	if b.ahead > mostAhead {
		c.device.Poll(true)
		b.ahead = 0
	}
	*b = batch{inputs: b.inputs[:0], groups: b.groups[:0], ahead: b.ahead}
}
