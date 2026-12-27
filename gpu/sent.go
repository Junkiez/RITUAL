//go:build windows || !cgo

package gpu

import (
	"errors"
	"slices"
	"unsafe"

	"github.com/go-webgpu/webgpu/wgpu"

	"ritual/host"
)

// Chants that nobody waits for; see host/sent.go. Each leaves a word that says whether it came
// upon something that only the program can deal with, and all these words come back at once.

const mostFlags = 256 // of which nobody knows yet what they say

type sentChant struct {
	job    *host.Chant
	lists  []*list
	saved  []kept // what those that it changed had before
	fresh  []bool // which lists were not on the card
	totals *list  // or nil
}

func fresh(job *host.Chant) []bool {
	var out []bool
	for _, l := range job.Lists {
		out = append(out, l.Held == nil)
	}
	return out
}

// unseen is how many flags nobody has looked at.
func (c *Card) unseen() int { return len(c.chants.sent) - c.chants.seen }

// look finds out how the chants went that were sent. If that fails, their lists are lost.
func (c *Card) look() {
	s := &c.chants
	n := c.unseen()
	if n == 0 {
		return
	}
	news := s.sent[s.seen:]
	s.seen = len(s.sent)
	size := uint64(4 * n)
	size = max(size, 16)
	var result *wgpu.Buffer
	var commands *wgpu.CommandBuffer
	err := c.try(func() (err error) {
		if result, err = c.chantBuffer(5, 4*mostFlags, backUsage); err != nil {
			return err
		}
		encoder := c.device.CreateCommandEncoder(nil)
		encoder.CopyBufferToBuffer(s.have[4].buffer, 0, result, 0, size)
		commands = encoder.Finish(nil)
		encoder.Release()
		if commands == nil {
			return errors.New("the work was refused")
		}
		return nil
	})
	if err == nil {
		err = c.try(func() error {
			c.queue.Submit(commands)
			return c.mapBack(result, size)
		})
	}
	if commands != nil {
		commands.Release()
	}
	if err == nil {
		if from := mapped(result, size); from != nil {
			for i, word := range unsafe.Slice((*uint32)(from), n) {
				news[i].job.Fault = word != 0
			}
		} else {
			err = errors.New("the result cannot be read")
		}
		result.Unmap()
	}
	if err != nil {
		lastError = err
		for _, one := range news {
			for _, l := range one.lists {
				l.lost = err
			}
			if one.totals != nil {
				one.totals.lost = err
			}
		}
	}
}

// Settle is for host.Chanter.
func (c *Card) Settle(jobs []*host.Chant) (good int, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.timer.Reset(idle)
	c.look()
	var mine []*sentChant
	s := &c.chants
	s.sent = slices.DeleteFunc(s.sent, func(one *sentChant) bool {
		if slices.Contains(jobs, one.job) {
			mine = append(mine, one)
			return true
		}
		return false
	})
	s.seen = len(s.sent)
	for good < len(mine) && !mine[good].job.Fault {
		good++
	}
	for _, one := range mine {
		for _, l := range one.lists {
			if l.lost != nil {
				err = l.lost
			}
		}
	}
	for i, one := range slices.Backward(mine) {
		for j, l := range one.lists {
			switch {
			case i < good || err != nil:
				c.put(one.saved[j])
			case one.fresh[j]:
				c.put(l.kept)
				l.kept = kept{}
			case one.saved[j].buffer != nil:
				c.put(l.kept)
				l.kept = one.saved[j]
			}
		}
	}
	return good, err
}
