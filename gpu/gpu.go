//go:build windows || !cgo

// Package gpu multiplies matrices on the graphics card, for host.Options. It goes
// through WebGPU, but there is no browser: a library called wgpu-native, loaded into
// this process, talks to Vulkan, Direct3D 12 or Metal.
//
// All programs share one device. It is started when it is first needed, and its
// buffers are given back when nobody has needed them for a while.
package gpu

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/go-webgpu/goffi/ffi"
	"github.com/go-webgpu/goffi/types"
	"github.com/go-webgpu/webgpu/wgpu"
	"github.com/gogpu/gputypes"

	"ritual/gpu/shader"
)

const (
	pathVariable = "WGPU_NATIVE_PATH" // where wgpu-native is, if it is not beside the program or in PATH
	patience     = 20 * time.Second   // for a driver to start
	idle         = 10 * time.Second   // until buffers are freed

	// How many pairs of numbers are multiplied at once. A stuck program can only be
	// killed in between, and a system may think that a card hangs if it takes seconds.
	most = 1 << 32
)

// Card is the graphics card. All programs may use the same one at the same time.
type Card struct {
	start sync.Once
	err   error
	name  string

	mu       sync.Mutex // held during a multiplication
	instance *wgpu.Instance
	device   *wgpu.Device
	queue    *wgpu.Queue
	pipeline *wgpu.ComputePipeline
	layout   *wgpu.BindGroupLayout
	params   *wgpu.Buffer
	buffers  [4]*wgpu.Buffer // a, b, c, and c for reading
	sizes    [4]uint64
	limit    uint64 // for a buffer
	chants   chants
	failures int
	timer    *time.Timer
}

// Default is the card that the system thinks is the fastest.
var Default = &Card{}

// Open starts the card unless it is running. If there is none, or no library for it,
// it says so, and Multiply always returns false.
func (c *Card) Open() error {
	c.start.Do(func() {
		done := make(chan error, 1)
		started := &Card{} // so that nothing is half finished here if it never ends
		go func() {
			defer func() {
				if r := recover(); r != nil {
					done <- fmt.Errorf("%v", r)
				}
			}()
			done <- started.open()
		}()
		select {
		case c.err = <-done:
		case <-time.After(patience):
			c.err = errors.New("the driver does not answer")
		}
		if c.err != nil {
			c.err = fmt.Errorf("no graphics card: %w", c.err)
			return
		}
		c.name, c.instance, c.device, c.queue = started.name, started.instance, started.device, started.queue
		c.pipeline, c.layout, c.params, c.limit = started.pipeline, started.layout, started.params, started.limit
	})
	return c.err
}

// Name says which card it is, once it is open.
func (c *Card) Name() string { return c.name }

// library finds wgpu-native. The current folder does not count, since whoever can
// write there could make this program run anything.
func library() (string, error) {
	if path := os.Getenv(pathVariable); path != "" {
		return path, nil
	}
	name := map[string]string{"windows": "wgpu_native.dll", "darwin": "libwgpu_native.dylib"}[runtime.GOOS]
	if name == "" {
		name = "libwgpu_native.so"
	}
	var dirs []string
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, dir := range append(dirs, filepath.SplitList(os.Getenv("PATH"))...) {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil && filepath.IsAbs(path) {
			return path, nil
		}
	}
	if runtime.GOOS != "windows" {
		return name, nil // the system knows more places
	}
	return "", fmt.Errorf("%s is missing: put it beside this program, or its path into %s; it is in https://github.com/gfx-rs/wgpu-native/releases/tag/v27.0.4.0", name, pathVariable)
}

// ask calls a function of wgpu-native that fills in to. Those of the package think
// that it fails when it works.
func ask(library, name string, handle uintptr, to unsafe.Pointer) error {
	lib, err := ffi.LoadLibrary(library)
	if err != nil {
		return err
	}
	f, err := ffi.GetSymbol(lib, name)
	if err != nil {
		return err
	}
	convention := types.UnixCallingConvention
	if runtime.GOOS == "windows" {
		convention = types.WindowsCallingConvention
	}
	var call types.CallInterface
	word := types.PointerTypeDescriptor
	if err := ffi.PrepareCallInterface(&call, convention, word, []*types.TypeDescriptor{word, word}); err != nil {
		return err
	}
	var status uintptr
	if err := ffi.CallFunction(&call, f, unsafe.Pointer(&status), []unsafe.Pointer{unsafe.Pointer(&handle), unsafe.Pointer(&to)}); err != nil {
		return err
	}
	if uint32(status) != 1 {
		return fmt.Errorf("%s failed", name)
	}
	return nil
}

// pointer is for addresses of the library, which the garbage collector does not know.
func pointer(address uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&address)) }

// These are as in webgpu.h of version 27. Those of the package lack the limits of a
// device, and have the limits of an adapter in another order.
type (
	limits struct {
		next              uintptr
		_                 [14]uint32
		maxUniformBinding uint64
		maxStorageBinding uint64
		_                 [2]uint32
		maxVertexBuffers  uint32
		maxBufferSize     uint64
		_                 [11]uint32
	}
	instanceExtras struct { // in wgpu.h
		next     uintptr
		kind     uint32
		backends uint64
		flags    uint64
		_        [4]uint32
		_        wgpu.StringView
		_        [2]uint32
		_        [2]uintptr
	}
	deviceDescriptor struct {
		wgpu.DeviceDescriptor
		label    wgpu.StringView
		features [2]uintptr
		limits   *limits
		queue    [3]uintptr // next, label
		lost     [5]uintptr
		uncaught [4]uintptr
	}
)

// wanted is a variable so that it does not move while the library reads it.
var wanted struct {
	sync.Mutex
	extras     *instanceExtras
	instance   *wgpu.InstanceDescriptor
	descriptor *deviceDescriptor
	options    *wgpu.RequestAdapterOptions
}

// drivers returns what to try, one after the other. By default the library starts
// all, and on Windows that takes 210 MB; Vulkan alone takes 175, and Direct3D 90. But a
// shader compiles in 20 to 50 ms with Vulkan, and in 350 to 450 with Direct3D, and programs
// may have dozens of them.
func drivers() []uint64 {
	const vulkan, metal, direct3D = 1 << 0, 1 << 2, 1 << 3 // in wgpu.h
	switch runtime.GOOS {
	case "windows":
		return []uint64{vulkan, direct3D}
	case "darwin":
		return []uint64{metal}
	}
	return []uint64{vulkan}
}

func (c *Card) open() (err error) {
	path, err := library()
	if err != nil {
		return err
	}
	if os.Getenv(pathVariable) == "" {
		os.Setenv(pathVariable, path)
	}
	if err := wgpu.Init(); err != nil {
		return err
	}
	wanted.Lock()
	defer wanted.Unlock()
	wanted.options = &wgpu.RequestAdapterOptions{PowerPreference: gputypes.PowerPreferenceHighPerformance}
	var adapter *wgpu.Adapter
	for _, driver := range drivers() {
		wanted.extras = &instanceExtras{kind: 0x00030006, backends: driver}
		wanted.instance = &wgpu.InstanceDescriptor{NextInChain: uintptr(unsafe.Pointer(wanted.extras))}
		if c.instance, err = wgpu.CreateInstance(wanted.instance); err != nil {
			continue
		}
		if adapter, err = c.instance.RequestAdapter(wanted.options); err == nil {
			break
		}
		c.instance.Release()
	}
	if err != nil {
		return err
	}
	defer adapter.Release()
	info, all := &wgpu.AdapterInfo{}, &limits{}
	if err := ask(path, "wgpuAdapterGetInfo", adapter.Handle(), unsafe.Pointer(info)); err != nil {
		return err
	}
	if err := ask(path, "wgpuAdapterGetLimits", adapter.Handle(), unsafe.Pointer(all)); err != nil {
		return err
	}
	if info.Device.Data != 0 {
		c.name = string(unsafe.Slice((*byte)(pointer(info.Device.Data)), info.Device.Length))
	}
	if info.AdapterType == wgpu.AdapterTypeCPU {
		return fmt.Errorf("%s is only simulated", c.name)
	}
	all.next = 0
	wanted.descriptor = &deviceDescriptor{limits: all, uncaught: [4]uintptr{1: ffi.NewCallback(surprise)}}
	if c.device, err = adapter.RequestDevice(&wanted.descriptor.DeviceDescriptor); err != nil {
		return err
	}
	c.limit = min(all.maxStorageBinding, all.maxBufferSize, 1<<30)
	c.queue = c.device.GetQueue()
	return c.try(func() error {
		module := c.device.CreateShaderModuleWGSL(shader.Multiply)
		if module == nil {
			return errors.New("the shader does not compile")
		}
		defer module.Release()
		c.pipeline = c.device.CreateComputePipelineSimple(nil, module, "main")
		c.params = c.device.CreateBuffer(&wgpu.BufferDescriptor{Usage: gputypes.BufferUsageUniform | gputypes.BufferUsageCopyDst, Size: 16})
		if c.pipeline == nil || c.params == nil {
			return errors.New("the shader does not work")
		}
		c.layout = c.pipeline.GetBindGroupLayout(0)
		return nil
	})
}

// surprises counts errors that belong to no call of try. Without a function that gets
// them, the library would end this process.
var surprises atomic.Int32

func surprise(device, kind, message, _, _ uintptr) uintptr {
	surprises.Add(1)
	return 0
}

// try returns the errors that the device has during do.
func (c *Card) try(do func() error) error {
	runtime.LockOSThread() // some versions keep errors per thread
	defer runtime.UnlockOSThread()
	filters := []wgpu.ErrorFilter{wgpu.ErrorFilterValidation, wgpu.ErrorFilterOutOfMemory}
	for _, f := range filters {
		c.device.PushErrorScope(f)
	}
	before := surprises.Load()
	err := do()
	for range filters {
		kind, message, popErr := c.device.PopErrorScopeAsync(c.instance)
		if popErr != nil {
			err = first(popErr, err)
		} else if kind != wgpu.ErrorTypeNoError {
			err = first(errors.New(message), err)
		}
	}
	if surprises.Load() != before {
		err = first(err, errors.New("the device failed"))
	}
	return err
}

func first(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

const (
	bufferA = iota
	bufferB
	bufferC
	bufferBack
)

var usages = [4]gputypes.BufferUsage{
	bufferA:    gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	bufferB:    gputypes.BufferUsageStorage | gputypes.BufferUsageCopyDst,
	bufferC:    gputypes.BufferUsageStorage | gputypes.BufferUsageCopySrc,
	bufferBack: gputypes.BufferUsageMapRead | gputypes.BufferUsageCopyDst,
}

// buffer returns one of at least that size, and keeps it for the next time.
func (c *Card) buffer(i int, size uint64) (*wgpu.Buffer, error) {
	if c.buffers[i] != nil && c.sizes[i] >= size {
		return c.buffers[i], nil
	}
	c.free(i)
	size = min((size+65535)&^65535, c.limit&^15)
	b := c.device.CreateBuffer(&wgpu.BufferDescriptor{Usage: usages[i], Size: size})
	if b == nil {
		return nil, errors.New("no memory")
	}
	c.buffers[i], c.sizes[i] = b, size
	return b, nil
}

func (c *Card) free(which ...int) {
	for _, i := range which {
		if b := c.buffers[i]; b != nil {
			b.Destroy()
			b.Release()
			c.buffers[i], c.sizes[i] = nil, 0
		}
	}
}

// rest frees the memory of the last multiplication.
func (c *Card) rest() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.flush()
	c.look()
	c.free(bufferA, bufferB, bufferC, bufferBack)
	c.chants.free()
	c.device.Poll(true)
}

// Multiply sets c to a × b, all in 32-bit floats: a has rows × k, c has rows × cols,
// and b is packed by "mm_pack" in compiler/kernels.go. It returns false if it could
// not, and then c may have any content.
func (c *Card) Multiply(ctx context.Context, a, b, result []byte, rows, k, cols int) (ok bool) {
	if c.Open() != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	wideK, wideCols := (k+3)&^3, (cols+3)&^3 // what the shader wants
	sizeA, sizeC := uint64(rows*wideK*4), uint64(rows*wideCols*4)
	if c.failures > 2 || max(sizeA, sizeC, uint64(len(b))) > c.limit&^15 || ctx.Err() != nil {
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
	c.flush()
	err := c.try(func() error { return c.multiply(ctx, a, b, result, rows, k, cols, wideK, wideCols, sizeA, sizeC) })
	if err != nil && ctx.Err() == nil {
		c.failures++
		c.free(bufferA, bufferB, bufferC, bufferBack)
	}
	return err == nil
}

func (c *Card) multiply(ctx context.Context, a, b, result []byte, rows, k, cols, wideK, wideCols int, sizeA, sizeC uint64) error {
	var bufs [4]*wgpu.Buffer
	for i, size := range []uint64{sizeA, uint64(len(b)), sizeC, sizeC} {
		var err error
		if bufs[i], err = c.buffer(i, size); err != nil {
			return err
		}
	}
	group := c.device.CreateBindGroupSimple(c.layout, []wgpu.BindGroupEntry{
		wgpu.BufferBindingEntry(0, bufs[bufferA], 0, sizeA), wgpu.BufferBindingEntry(1, bufs[bufferB], 0, uint64(len(b))),
		wgpu.BufferBindingEntry(2, bufs[bufferC], 0, sizeC), wgpu.BufferBindingEntry(3, c.params, 0, 16),
	})
	if group == nil {
		return errors.New("the buffers do not fit the shader")
	}
	defer group.Release()
	if wideK != k {
		wide := make([]byte, sizeA)
		for r := range rows {
			copy(wide[r*wideK*4:], a[r*k*4:][:k*4])
		}
		a = wide
	}
	c.queue.WriteBuffer(bufs[bufferA], 0, a)
	c.queue.WriteBuffer(bufs[bufferB], 0, b)

	step := max(most/(k*cols)/32*32, 32)
	for first := 0; first < rows; first += step {
		if err := ctx.Err(); err != nil {
			return err
		}
		size := [4]uint32{uint32(min(first+step, rows)), uint32(k), uint32(cols), uint32(first)}
		c.queue.WriteBuffer(c.params, 0, unsafe.Slice((*byte)(unsafe.Pointer(&size)), 16))
		encoder := c.device.CreateCommandEncoder(nil)
		pass := encoder.BeginComputePass(nil)
		pass.SetPipeline(c.pipeline)
		pass.SetBindGroup(0, group, nil)
		pass.DispatchWorkgroups(uint32((cols+31)/32), uint32((min(step, rows-first)+31)/32), 1)
		pass.End()
		pass.Release()
		if first+step >= rows {
			encoder.CopyBufferToBuffer(bufs[bufferC], 0, bufs[bufferBack], 0, sizeC)
		}
		commands := encoder.Finish(nil)
		encoder.Release()
		if commands == nil {
			return errors.New("the work was refused")
		}
		c.queue.Submit(commands)
		commands.Release()
		c.device.Poll(true) // sleeps until it is done
	}

	back := bufs[bufferBack]
	if err := c.mapBack(back, sizeC); err != nil {
		return err
	}
	defer back.Unmap()
	from := mapped(back, sizeC)
	if from == nil {
		return errors.New("the result cannot be read")
	}
	wide := unsafe.Slice((*byte)(from), sizeC)
	if wideCols == cols {
		copy(result, wide)
		return nil
	}
	for r := range rows {
		copy(result[r*cols*4:][:cols*4], wide[r*wideCols*4:])
	}
	return nil
}
