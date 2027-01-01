// Package host runs compiled ritual programs inside a Go program. It is the
// counterpart of compiler/loader.js, and has to match it.
//
//	program, err := host.Load(ctx, wasm, host.Options{Funcs: map[string]any{
//		"tell": func(line string) { fmt.Println(line) },
//	}})
//	result, err := program.Call(ctx, "fib", 20)
package host

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Options is what a program gets from Go.
type Options struct {
	// Funcs implements the rituals that the program summons, by name. Besides
	// the parameters of the ritual, a function may take a context.Context
	// first, and it may return an error last.
	//
	// The functions of distant rituals run in a goroutine of their own, so they
	// may take their time.
	Funcs map[string]any

	// Stdout gets what the program writes with console.log; os.Stdout if nil.
	Stdout io.Writer

	// MinHeap is how many bytes a program allocates before memory is freed for the
	// first time: 1 MB if zero, and at every opportunity if negative.
	MinHeap int

	// MaxMemory limits the memory of the program, in bytes; if zero, it is
	// 64 KB less than 4 GB, so that its size still fits into 32 bits.
	MaxMemory int

	// Cores is how many cores may work on a big multiplication of matrices: one
	// if zero. All else runs on one. Each needs some memory of its own, which can
	// be as much as MaxMemory.
	Cores int

	// Accelerator is a graphics card for big multiplications of matrices and chants
	// with @gpu, such as gpu.Default; none if nil. It is only used where it turns out to be faster than
	// the processor, unless AlwaysAccelerate is set. The last digits of the results
	// can differ from those of the processor.
	Accelerator      Accelerator
	AlwaysAccelerate bool

	// Behold gets the pictures that the program shows with behold(). It must not call
	// the program.
	Behold func(picture *image.RGBA)

	// Warn gets a message if a chant with @gpu does not work on the graphics card.
	Warn func(message string)
}

// Accelerator multiplies matrices, and may be a Chanter as well. Package gpu has one. It
// is used by several goroutines if several programs have it.
type Accelerator interface {
	// Open prepares it, or says why it cannot be used. It is called before each use.
	Open() error

	// Multiply sets c to a × b in little-endian 32-bit floats. a has rows × k, and c
	// has rows × cols, both row after row. b has panels of 8 columns one after the
	// other, each with k rows, and the last one is filled up with zeros. It returns
	// false if it could not do it; then c may have any content.
	Multiply(ctx context.Context, a, b, c []byte, rows, k, cols int) bool
}

// Distant marks a function in Options.Funcs that may take long or call other
// programs. A program has to summon it as distant, so that it never blocks.
func Distant(fn any) any { return distant{fn} }

type distant struct{ fn any }

// Program is a running ritual program. Its methods may be used by several
// goroutines, but only one ritual runs at any moment.
type Program struct {
	mu        sync.Mutex // held while wasm runs or memory is accessed
	ctx       context.Context
	cancel    context.CancelFunc
	runtime   wazero.Runtime
	mod       api.Module
	types     metadata
	stdout    io.Writer
	started   time.Time
	depth     int     // of calls into the module
	since     float64 // when the innermost call into the module began, or had its last turn
	active    *root   // that the innermost run is for
	upset     bool    // an error may have interrupted curses
	roots     map[uint32]*root
	timers    timers
	heap      heap
	team      team
	chants    []chantState
	cards     cards
	works     works
	warn      func(string)
	behold    func(*image.RGBA)
	maxMemory int   // in bytes
	unusable  error // why nothing can run anymore

	running context.Context // of the innermost call into the module; its end kills that
}

// Error is a mistake that ended a call: Name is "Doom" for a doom in the
// program, or for example "RangeError".
type Error struct{ Name, Message string }

func (e *Error) Error() string { return e.Name + ": " + e.Message }

// Falter is the error of a ritual that falters. A function for a summoned
// ritual may return one as well; for one that falters with words, any error does.
type Falter struct {
	Reason any
	text   string
}

func (f *Falter) Error() string {
	if f.text == "" {
		return fmt.Sprintf("Falter: %v", f.Reason)
	}
	return "Falter: " + f.text
}

// root is a call from Go that waits for its result.
type root struct {
	frame uint32
	sig   signature
	ctx   context.Context // ends with the call
	done  func(any, error)
	err   error // why it failed
}

type (
	inside struct{} // context key: the program that the caller is called by
	caller struct{} // context key: the context of the caller, which ends without delay
)

// grace is how long a ritual may calculate after its context has ended. Only
// then is it stuck, and killed.
const grace = 100 * time.Millisecond

// Load starts a program and returns when its top-level statements are done.
func Load(ctx context.Context, wasm []byte, opts Options) (_ *Program, err error) {
	types, err := readMetadata(wasm)
	if err != nil {
		return nil, err
	}
	p := &Program{warn: opts.Warn, behold: opts.Behold, types: types, running: quick, stdout: opts.Stdout, started: time.Now(), roots: map[uint32]*root{}}
	if p.stdout == nil {
		p.stdout = os.Stdout
	}
	p.ctx, p.cancel = context.WithCancel(context.WithoutCancel(ctx))
	config := wazero.NewRuntimeConfig().WithCloseOnContextDone(!types.Killable)
	p.maxMemory = 1 << 32
	config = config.WithMemoryLimitPages(65535)
	if opts.MaxMemory > 0 {
		p.maxMemory = opts.MaxMemory
		config = config.WithMemoryLimitPages(uint32(min(max(opts.MaxMemory>>16, 1), 65535)))
	}
	if types.Killable { // otherwise the module is for JavaScript
		p.team = team{wasm: customSection(wasm, "ritual-cores"), size: opts.Cores, card: opts.Accelerator, always: opts.AlwaysAccelerate}
	}
	p.runtime = wazero.NewRuntimeWithConfig(ctx, config)
	defer func() { // closed also if the program ended badly
		if err != nil {
			p.Close()
		}
	}()
	compiled, err := p.runtime.CompileModule(ctx, wasm)
	if err != nil {
		return nil, err
	}
	if err := p.provide(ctx, compiled.ImportedFunctions(), opts.Funcs); err != nil {
		return nil, err
	}
	if p.mod, err = p.runtime.InstantiateModule(ctx, compiled, wazero.NewModuleConfig().WithName("")); err != nil {
		return nil, err
	}
	p.heap.init(p, opts.MinHeap)
	if _, err := p.call(ctx, "$main", signature{Result: "void", Waits: p.types.Main}, nil); err != nil {
		return nil, err
	}
	return p, nil
}

// Close stops the program. Calls that wait for it fail.
func (p *Program) Close() error {
	p.cancel()
	if p.mod != nil {
		p.mod.Close(context.Background()) // ends what is running
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.timers.stop()
	p.fail(errors.New("the program was closed"))
	if len(p.cards.sent) > 0 {
		var jobs []*Chant
		for _, s := range p.cards.sent {
			jobs = append(jobs, s.job)
		}
		p.team.card.(Chanter).Settle(jobs)
		p.cards.sent = nil
	}
	p.forgiveAll()
	for len(p.cards.lists) > 0 {
		p.dropCard(p.cards.lists[0])
	}
	return p.runtime.Close(context.Background())
}

// Done is closed when the program was closed or killed and cannot run anymore.
func (p *Program) Done() <-chan struct{} { return p.ctx.Done() }

// fail ends all calls that wait, because the program cannot continue.
func (p *Program) fail(err error) {
	if p.unusable == nil {
		p.unusable = err
	}
	p.cancel()
	for frame, r := range p.roots {
		delete(p.roots, frame)
		r.done(nil, err)
	}
}

// Rituals returns the names of the revealed rituals.
func (p *Program) Rituals() []string {
	var names []string
	for name := range p.types.Exports {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Call runs a revealed ritual and returns its result: a float64, string, bool,
// []any, map[string]any for an archetype, or nil. See Convert for other types. If the
// ritual waits, so does Call, while other calls can run.
//
// A function that the program has called may use Call too, with the context that
// it got.
//
// When ctx ends, a ritual that waits is stopped and runs its cleanup. One that
// is stuck in a calculation is killed, which is like a doom: there is no cleanup,
// and what it has changed stays changed. The program can still be used, except if
// it was made by compiler.Build for browsers.
func (p *Program) Call(ctx context.Context, ritual string, args ...any) (any, error) {
	sig, ok := p.types.Exports[ritual]
	if !ok {
		return nil, fmt.Errorf("there is no revealed ritual '%s'", ritual)
	}
	if len(args) != len(sig.Params) {
		return nil, fmt.Errorf("%s needs %d argument(s), got %d", ritual, len(sig.Params), len(args))
	}
	return p.call(ctx, ritual, sig, args)
}

func (p *Program) call(ctx context.Context, name string, sig signature, args []any) (any, error) {
	outer := ctx
	nested := ctx.Value(inside{}) == p
	if nested && sig.Waits {
		return nil, fmt.Errorf("%s waits, so a function that the program is waiting for cannot call it", name)
	}
	if !nested {
		p.mu.Lock()
		ctx = context.WithValue(ctx, inside{}, p)
	}
	unlock := func() {
		if !nested {
			p.mu.Unlock()
		}
	}
	if err := cmp.Or(p.unusable, ctx.Err()); err != nil {
		unlock()
		return nil, err
	}

	var result any
	var frame uint32
	err := p.enter(ctx, func() error {
		stack := make([]uint64, len(args))
		low := p.newLowerer()
		for i, t := range sig.Params {
			v, err := low.value(reflect.ValueOf(args[i]), t)
			if err != nil {
				return fmt.Errorf("argument %d of %s: %w", i+1, name, err)
			}
			stack[i] = v
		}
		res, err := p.wasm(ctx, name, stack...)
		if err != nil {
			return err
		}
		if sig.Waits {
			frame = uint32(res[0])
			return nil
		}
		if sig.Falters != "" && p.u32(faultFlag) != 0 {
			p.setU32(faultFlag, 0)
			return p.falter(faultWhy, sig.Falters)
		}
		if sig.Result != "void" {
			result, err = p.lift(res[0], sig.Result)
		}
		return err
	})
	if err != nil || !sig.Waits {
		p.collect()
		unlock()
		return result, err
	}

	finished := make(chan struct{})
	lifetime, end := context.WithCancel(outer)
	defer end()
	r := &root{frame: frame, sig: sig, ctx: lifetime, done: func(v any, e error) {
		result, err = v, e
		close(finished)
	}}
	p.roots[frame] = r
	p.run(ctx, r, func() error {
		_, err := p.wasm(ctx, "$run", uint64(frame))
		return err
	})
	unlock()
	select {
	case <-finished:
		return result, err
	case <-ctx.Done():
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.roots[r.frame] == r { // otherwise it has just finished
		delete(p.roots, r.frame)
		inner := context.WithValue(p.ctx, inside{}, p)
		p.enter(inner, func() error {
			_, err := p.wasm(inner, "$cancel", uint64(r.frame))
			return err
		})
		p.collect()
		return nil, ctx.Err()
	}
	return result, err
}

// enter runs fn, which calls into the module.
func (p *Program) enter(ctx context.Context, fn func() error) error {
	if p.unusable != nil {
		return p.unusable
	}
	deadline, err := p.wasm(quick, "$deadline", api.EncodeF64(math.Inf(1)))
	if err != nil {
		return err
	}
	// What is running already must stay as it is.
	below := p.u32(current)
	p.busy(below, 1)
	p.setU32(current, 0)
	p.depth++
	p.since = p.now()
	err = fn()
	outer := p.running
	p.running = ctx
	if late := p.catchUp(); late != nil { // it was wrong before whatever came after it
		err = late
	}
	p.running = outer
	if p.depth == 1 {
		p.needed()
		p.forgiveAll()
	}
	if p.depth > 1 { // the ritual underneath may be in the middle of using a list
		err = cmp.Or(p.fetch(0, everything), err)
	}
	if p.unusable == nil {
		p.setU32(current, below)
		p.busy(below, ^uint32(0))
		p.upset = p.upset || err != nil
		if p.upset && p.depth == 1 {
			p.upset = false
			p.wasm(quick, "$calm") // curses that were running are not anymore
		}
		p.wasm(quick, "$deadline", deadline[0])
	}
	p.depth--
	return err
}

// busy adds n to the marks of a frame and all around it.
func (p *Program) busy(frame, n uint32) {
	for ; frame != 0; frame = p.u32(frame + frameParent) {
		p.setU32(frame+frameBusy, p.u32(frame+frameBusy)+n)
	}
}

// Every so many milliseconds a calculation makes room for rituals whose slumber
// is over. Those may do the same, but not endlessly on top of each other.
const (
	slice    = 10
	maxTurns = 50
)

// turn runs them; see "Turns" in compiler/waiting.go.
func (p *Program) turn() {
	p.stopIfKilled()
	now := p.now()
	if now-p.since < slice || p.depth >= maxTurns || p.cards.redoing || !p.timers.isDue(now) {
		return
	}
	active := p.active
	for p.timers.isDue(now) && p.unusable == nil {
		p.timers.fire(p)
	}
	p.pin()
	p.since = p.now()
	if active != nil && active.err != nil {
		stop(active.err) // they belong together, so this ends as well
	}
	p.stopIfKilled()
}

// run calls into the module on behalf of a root. If that fails, so does the root.
func (p *Program) run(ctx context.Context, r *root, fn func() error) {
	outer := p.active
	p.active = r
	err := p.enter(ctx, fn)
	p.active = outer
	if err != nil && p.roots[r.frame] == r {
		delete(p.roots, r.frame)
		r.err = err
		r.done(nil, err)
	}
	p.collect()
}

// quick is for functions that end at once, so that nobody has to watch the context.
var quick = context.Background()

// wasm calls an exported function.
func (p *Program) wasm(ctx context.Context, name string, args ...uint64) ([]uint64, error) {
	running := ctx
	if ctx.Done() != nil {
		var kill context.CancelFunc
		running, kill = context.WithCancel(context.WithValue(context.WithoutCancel(ctx), caller{}, ctx))
		defer kill()
		defer context.AfterFunc(ctx, func() {
			select {
			case <-time.After(grace):
				kill()
			case <-running.Done():
			}
		})()
	}
	before := p.running
	p.running = running
	res, err := p.mod.ExportedFunction(name).Call(running, args...)
	p.running = before
	if err == nil {
		return res, nil
	}
	if p.mod.IsClosed() {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		p.fail(fmt.Errorf("the program was killed: %w", err))
		return nil, p.unusable
	}
	return nil, cause(err)
}

// cause finds the original error in one that wazero has wrapped.
func cause(err error) error {
	var stop *stopped
	if errors.As(err, &stop) {
		return stop.err
	}
	line, _, _ := strings.Cut(err.Error(), "\n")
	return &Error{"RuntimeError", strings.TrimPrefix(line, "wasm error: ")}
}

// stopped is what functions for the module panic with to end the call.
type stopped struct{ err error }

func (s *stopped) Error() string { return s.err.Error() }

func stop(err error) { panic(&stopped{err}) }

// falter makes an error from the reason at the given address.
func (p *Program) falter(addr uint32, t string) error {
	v, err := p.lift(p.read(addr, t), t)
	if err != nil {
		return err
	}
	s, err := p.text(v, t)
	if err != nil {
		return err
	}
	return &Falter{v, s}
}

// reason turns an error of a Go function into a reason to falter. The other
// error is not nil if the ritual was not declared to falter with that.
func (p *Program) reason(err error, t string) (uint64, error) {
	var doom *Error
	if t == "" || errors.As(err, &doom) {
		return 0, err
	}
	var f *Falter
	var v any
	if errors.As(err, &f) {
		v = f.Reason
	} else if t == "string" {
		v = err.Error()
	} else {
		return 0, err
	}
	bits, bad := p.newLowerer().value(reflect.ValueOf(v), t)
	if bad != nil {
		return 0, err
	}
	return bits, nil
}

// ---- What the module imports ----

func (p *Program) provide(ctx context.Context, imports []api.FunctionDefinition, funcs map[string]any) error {
	modules := map[string]wazero.HostModuleBuilder{}
	var missing []string
	for _, f := range imports {
		module, name, _ := f.Import()
		var fn api.GoModuleFunc
		switch module {
		case "env":
			fn = p.env(name)
		case "Math":
			fn = mathFuncs[name]
		case "host":
			if funcs[name] == nil {
				missing = append(missing, name)
				continue
			}
			h, err := newHostFunc(name, funcs[name], p.types.Imports[name])
			if err != nil {
				return err
			}
			h.types = p.signature(h.sig)
			fn = p.summoned(h)
		}
		if fn == nil {
			return fmt.Errorf("the program needs an unknown function: %s.%s", module, name)
		}
		if modules[module] == nil {
			modules[module] = p.runtime.NewHostModuleBuilder(module)
		}
		modules[module].NewFunctionBuilder().WithGoModuleFunction(fn, f.ParamTypes(), f.ResultTypes()).Export(name)
	}
	if missing != nil {
		return fmt.Errorf("the program summons rituals that it was not given: %s", strings.Join(missing, ", "))
	}
	for _, m := range modules {
		if _, err := m.Instantiate(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (p *Program) env(name string) api.GoModuleFunc {
	str := func(s string) uint64 {
		v, err := p.newLowerer().str(s)
		if err != nil {
			stop(err)
		}
		return v
	}
	switch name {
	case "log":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			fmt.Fprintln(p.stdout, p.str(uint32(stack[0])))
		}
	case "num_to_str":
		return func(ctx context.Context, _ api.Module, stack []uint64) {
			stack[0] = str(formatNumber(api.DecodeF64(stack[0])))
		}
	case "val_to_str", "to_words":
		show := p.text
		if name == "to_words" {
			show = p.words
		}
		return func(ctx context.Context, _ api.Module, stack []uint64) {
			t := p.types.Texts[uint32(stack[1])]
			v, err := p.liftToShow(stack[0], t)
			if err != nil {
				stop(err)
			}
			s, err := show(v, t)
			if err != nil {
				stop(err)
			}
			stack[0] = str(s)
		}
	case "str_to_num":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			stack[0] = api.EncodeF64(parseNumber(p.str(uint32(stack[0]))))
		}
	case "split":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			bits, err := p.split(p.str(uint32(stack[0])), p.str(uint32(stack[1])))
			if err != nil {
				stop(err)
			}
			stack[0] = bits
		}
	case "mirror":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			stack[0] = uint64(p.mirror(uint32(stack[0]), p.types.Texts[uint32(stack[1])]))
		}
	case "to_json", "to_toml", "to_csv": // address of the value, index of its type, separator
		return func(_ context.Context, _ api.Module, stack []uint64) {
			t := p.types.Texts[uint32(stack[1])]
			v, err := p.lift(p.read(uint32(stack[0]), t), t)
			if err != nil {
				stop(err)
			}
			w := &writer{limit: p.maxMemory}
			switch name {
			case "to_json":
				p.toJSON(w, v, t, map[uintptr]bool{})
			case "to_toml":
				p.toTOML(w, v, t)
			case "to_csv":
				p.toCSV(w, v, t, p.str(uint32(stack[2])))
			}
			if w.err != nil {
				stop(w.err)
			}
			stack[0] = str(w.b.String())
		}
	case "to_safetensors":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			t := p.types.Texts[uint32(stack[1])]
			v, err := p.lift(p.read(uint32(stack[0]), t), t)
			var out []byte
			if err == nil {
				out, err = p.toSafetensors(v, t)
			}
			if err == nil {
				stack[0], err = p.newLowerer().value(reflect.ValueOf(out), "byte[]")
			}
			if err != nil {
				stop(err)
			}
		}
	case "float_to_str", "half_to_str":
		t, _, _ := strings.Cut(name, "_")
		return func(_ context.Context, _ api.Module, stack []uint64) {
			stack[0] = str(formatOfType(api.DecodeF64(stack[0]), t))
		}
	case "gpu":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			if uint32(stack[1]) == 2 {
				if err := p.payUp(uint32(stack[0])); err != nil {
					stop(err)
				}
				return
			}
			stack[0] = uint64(p.chant(int(uint32(stack[0])), uint32(stack[1]) != 0))
		}
	case "settle":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			if err := p.fetch(uint32(stack[0]), uint32(stack[1])); err != nil {
				stop(err)
			}
		}
	case "look":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			if stack[1]&4 != 0 {
				p.unneeded(uint32(stack[0]))
			} else if err := p.current(uint32(stack[0]), stack[1]&2 != 0); err != nil {
				stop(err)
			}
		}
	case "moved":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			if err := p.moved(uint32(stack[0]), uint32(stack[1])); err != nil {
				stop(err)
			}
		}
	case "work":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			done := p.work(int(uint32(stack[0])), uint32(stack[1]))
			stack[0] = 0
			if done {
				stack[0] = 1
			}
		}
	case "behold":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			if err := p.present(uint32(stack[0]), int(int32(stack[1]))); err != nil {
				stop(err)
			}
		}
	case "cores":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			done := p.cores(uint32(stack[0]), uint32(stack[1]), uint32(stack[2]), uint32(stack[3]), uint32(stack[4]), uint32(stack[5]))
			stack[0] = 0
			if done {
				stack[0] = 1
			}
		}
	case "parse_json", "parse_toml", "parse_csv", "parse_hex", "parse_safetensors": // words, or byte[] for the last one; index of the type; separator
		return func(_ context.Context, _ api.Module, stack []uint64) {
			text, t := "", p.types.Texts[uint32(stack[1])]
			if name != "parse_safetensors" {
				text = p.str(uint32(stack[0]))
			}
			var v any
			var err error
			switch name {
			case "parse_safetensors":
				file, bad := p.lift(stack[0], "byte[]")
				if bad != nil {
					stop(bad)
				}
				v, err = p.parseSafetensors(file.([]byte), t)
			case "parse_hex":
				v, err = parseHex(text)
			case "parse_json":
				v, err = p.parseJSON(text, t)
			case "parse_toml":
				if v, err = parseTOML(text, p.maxMemory); err == nil {
					v, err = p.fromJSON(v, t, "", 0)
				}
			case "parse_csv":
				v, err = p.parseCSV(text, t, p.str(uint32(stack[2])))
			}
			if err != nil { // the program falters
				p.write(faultWhy, str(asFalter(err)), "string")
				p.setU32(faultFlag, 1)
				stack[0] = 0
				return
			}
			low := p.newLowerer()
			bits, err := low.value(reflect.ValueOf(v), t)
			if err != nil {
				stop(err)
			}
			slot, err := low.alloc(int(sizeOf(t)))
			if err != nil {
				stop(err)
			}
			p.write(slot, bits, t)
			stack[0] = uint64(slot)
		}
	case "fmod":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			stack[0] = api.EncodeF64(math.Mod(api.DecodeF64(stack[0]), api.DecodeF64(stack[1])))
		}
	case "doom":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			stop(&Error{"Doom", p.str(uint32(stack[0]))})
		}
	case "fail":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			index, length := api.DecodeF64(stack[0]), api.DecodeF64(stack[1])
			switch length {
			case -1:
				stop(&Error{"RangeError", "cannot pop: the array is empty"})
			case -2:
				stop(&Error{"Error", "this archetype was used before it was made"})
			}
			stop(&Error{"RangeError", fmt.Sprintf("index %s is beyond the end (length %s)", formatNumber(index), formatNumber(length))})
		}
	case "now":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			p.stopIfKilled()
			stack[0] = api.EncodeF64(p.now())
		}
	case "turn":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			p.turn()
			stack[0] = api.EncodeF64(p.now())
		}
	case "slumber":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			l := p.heap.hold(uint32(stack[1]))
			p.timers.add(p, api.DecodeF64(stack[0]), l)
		}
	case "done":
		return func(_ context.Context, _ api.Module, stack []uint64) {
			frame := uint32(stack[0])
			r := p.roots[frame]
			if r == nil {
				return // cancelled
			}
			delete(p.roots, frame)
			switch {
			case p.u32(frame+frameStatus) == statusFaltered:
				r.done(nil, p.falter(frame+frameWhy, r.sig.Falters))
			case r.sig.Result == "void":
				r.done(nil, nil)
			default:
				r.done(p.lift(p.read(frame+frameResult, r.sig.Result), r.sig.Result))
			}
		}
	}
	return nil
}

// stopIfKilled ends the call that is running if it has taken too long.
func (p *Program) stopIfKilled() {
	if p.ctx.Err() != nil {
		stop(errors.New("the program was closed"))
	}
	if err := p.running.Err(); err != nil {
		if c, ok := p.running.Value(caller{}).(context.Context); ok {
			err = c.Err()
		}
		stop(fmt.Errorf("stuck, and killed: %w", err))
	}
}

func (p *Program) now() float64 { return float64(time.Since(p.started)) / float64(time.Millisecond) }

// summoned makes a function for the module that calls a Go function.
func (p *Program) summoned(h *hostFunc) api.GoModuleFunc {
	sig := h.sig
	args := func(stack []uint64) ([]reflect.Value, error) {
		l := p.newLifter()
		out := make([]reflect.Value, len(sig.Params))
		for i, t := range sig.Params {
			out[i] = reflect.New(h.param(i)).Elem()
			v, err := l.lift(stack[i], t)
			if err == nil {
				err = convert(out[i], v)
			}
			if err != nil {
				return nil, fmt.Errorf("argument %d of %s: %w", i+1, h.name, err)
			}
		}
		return out, nil
	}
	if sig.Waits {
		return func(_ context.Context, _ api.Module, stack []uint64) {
			leaf := p.heap.hold(uint32(stack[len(sig.Params)]))
			in, err := args(stack)
			ctx, cancel := context.WithCancel(p.ctx)
			if r := p.rootOf(leaf); r != nil { // ends with the call, or with the program
				ctx, cancel = context.WithCancel(r.ctx)
				context.AfterFunc(p.ctx, cancel)
			}
			go func() {
				defer cancel()
				var v reflect.Value
				if err == nil {
					v, err = h.call(ctx, in)
				}
				p.mu.Lock()
				defer p.mu.Unlock()
				p.settle(leaf, func(ctx context.Context) error {
					status, offset, t := statusDone, uint32(frameResult), sig.Result
					var bits uint64
					var bad error
					if err != nil {
						status, offset, t = statusFaltered, frameWhy, sig.Falters
						bits, bad = p.reason(err, t)
					} else if t != "void" {
						bits, bad = p.newLowerer().value(v, t)
					}
					if bad != nil {
						return bad
					}
					p.write(leaf.ptr+offset, bits, t)
					p.setU32(leaf.ptr+frameStatus, uint32(status))
					return nil
				})
			}()
		}
	}
	return func(ctx context.Context, _ api.Module, stack []uint64) {
		p.stopIfKilled()
		if c, ok := ctx.Value(caller{}).(context.Context); ok {
			ctx = c
		}
		in, err := args(stack)
		if err != nil {
			stop(err)
		}
		v, err := h.call(ctx, in)
		if err != nil {
			bits, bad := p.reason(err, sig.Falters)
			if bad != nil {
				stop(bad)
			}
			p.write(faultWhy, bits, sig.Falters)
			p.setU32(faultFlag, 1)
			if sig.Result != "void" {
				stack[0] = 0
			}
			return
		}
		if sig.Result != "void" {
			bits, err := p.newLowerer().value(v, sig.Result)
			if err != nil {
				stop(fmt.Errorf("result of %s: %w", h.name, err))
			}
			stack[0] = bits
		}
	}
}

func (p *Program) rootOf(l *leaf) *root {
	top := l.ptr
	for parent := p.u32(top + frameParent); parent != 0; parent = p.u32(top + frameParent) {
		top = parent
	}
	return p.roots[top]
}

// settle completes a leaf, unless nobody waits for it anymore, and continues
// the ritual that did.
func (p *Program) settle(l *leaf, complete func(ctx context.Context) error) {
	if p.unusable != nil || !p.heap.release(l) {
		return
	}
	r := p.rootOf(l)
	if r == nil || p.u32(l.ptr+frameStatus) != statusPending {
		return
	}
	if r.ctx.Err() != nil {
		return // about to be cancelled
	}
	ctx := context.WithValue(r.ctx, inside{}, p)
	p.run(ctx, r, func() error {
		if err := complete(ctx); err != nil {
			return err
		}
		_, err := p.wasm(ctx, "$run", uint64(p.u32(l.ptr+frameParent)))
		return err
	})
}

// ---- Timers ----

// timers end slumbers, in the order in which they are due.
type timers struct {
	list  []timer // sorted
	clock *time.Timer
}

type timer struct {
	due  float64
	leaf *leaf
}

func (t *timers) add(p *Program, ms float64, l *leaf) {
	if !(ms >= 1) { // also NaN
		ms = 1
	}
	next := timer{p.now() + math.Trunc(ms), l}
	i, _ := slices.BinarySearchFunc(t.list, next, func(a, b timer) int {
		if a.due <= b.due {
			return -1 // equal ones stay in order
		}
		return 1
	})
	t.list = slices.Insert(t.list, i, next)
	if i == 0 {
		t.wake(p)
	}
}

func (t *timers) isDue(now float64) bool { return len(t.list) > 0 && t.list[0].due <= now }

// fire ends the first slumber.
func (t *timers) fire(p *Program) {
	l := t.list[0].leaf
	t.list = slices.Delete(t.list, 0, 1)
	p.settle(l, func(context.Context) error {
		p.setU32(l.ptr+frameStatus, statusDone)
		return nil
	})
}

func (t *timers) wake(p *Program) {
	t.stop()
	if len(t.list) > 0 {
		wait := math.Min(math.Max(t.list[0].due-p.now(), 0), 1e9) // longer ones take several rounds
		t.clock = time.AfterFunc(time.Duration(wait*float64(time.Millisecond)), func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.unusable != nil {
				return
			}
			for now := p.now(); t.isDue(now); {
				t.fire(p)
			}
			t.wake(p)
		})
	}
}

func (t *timers) stop() {
	if t.clock != nil {
		t.clock.Stop()
	}
}
