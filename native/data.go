//go:build llvm22

package native

import (
	"fmt"

	"tinygo.org/x/go-llvm"
)

// A row is a struct of C, or a single value: uint8, int and uint32 for 32 bits, a string, or
// a callable.
type row []any

// callable is the name of a function of the program that takes one number, or "".
type callable string

// data writes tables for the runtime into a module of their own.
type data struct {
	ctx   llvm.Context
	m     llvm.Module
	known map[string]llvm.Value // strings
}

func (d *data) value(x any) llvm.Value {
	switch x := x.(type) {
	case uint8:
		return llvm.ConstInt(d.ctx.Int8Type(), uint64(x), false)
	case int:
		return llvm.ConstInt(d.ctx.Int32Type(), uint64(uint32(x)), false)
	case uint32:
		return llvm.ConstInt(d.ctx.Int32Type(), uint64(x), false)
	case string:
		v, ok := d.known[x]
		if !ok {
			s := d.ctx.ConstString(x, true)
			v = llvm.AddGlobal(d.m, s.Type(), "text")
			v.SetInitializer(s)
			v.SetGlobalConstant(true)
			v.SetLinkage(llvm.PrivateLinkage)
			d.known[x] = v
		}
		return v
	case callable:
		if x == "" {
			return llvm.ConstNull(llvm.PointerType(d.ctx.Int8Type(), 0))
		}
		return llvm.AddFunction(d.m, string(x), llvm.FunctionType(d.ctx.VoidType(), []llvm.Type{d.ctx.Int32Type()}, false))
	}
	panic(fmt.Sprintf("no data for %T", x))
}

// array writes a table. An empty one still needs an address.
func (d *data) array(name string, rows []row) {
	if len(rows) == 0 {
		rows = []row{{0}}
	}
	var all []llvm.Value
	for _, r := range rows {
		var parts []llvm.Value
		for _, x := range r {
			parts = append(parts, d.value(x))
		}
		if len(parts) == 1 {
			all = append(all, parts[0])
		} else {
			all = append(all, d.ctx.ConstStruct(parts, false))
		}
	}
	d.add(name, llvm.ConstArray(all[0].Type(), all))
}

func (d *data) text(name, s string) { d.add(name, d.ctx.ConstString(s, true)) }

func (d *data) add(name string, v llvm.Value) {
	g := llvm.AddGlobal(d.m, v.Type(), "ritual_"+name)
	g.SetInitializer(v)
	g.SetGlobalConstant(true)
	g.SetAlignment(8)
}

// forward writes a function that takes some addresses, and calls one of runtime/files.c:
// that gets what it is about, a path, maybe data, and some numbers.
func (d *data) forward(name string, params int, later, void bool, what int, numbers ...int) {
	i32, none := d.ctx.Int32Type(), d.ctx.VoidType()
	to, result, given := "ritual_file_now", i32, i32
	if later {
		to, result = "ritual_file_later", none
	}
	if void {
		given = none
	}
	types := func(n int) (out []llvm.Type) {
		for range n {
			out = append(out, i32)
		}
		return out
	}
	f := llvm.AddFunction(d.m, name, llvm.FunctionType(given, types(params+toInt(later)), false))
	args := []llvm.Value{d.value(what), f.Param(0), d.value(0)}
	if params > 1 {
		args[2] = f.Param(1)
	}
	for _, n := range numbers {
		args = append(args, d.value(n))
	}
	if later {
		args = append(args, f.Param(params)) // the leaf
	}
	typ := llvm.FunctionType(result, types(len(args)), false)
	target := d.m.NamedFunction(to)
	if target.IsNil() {
		target = llvm.AddFunction(d.m, to, typ)
	}
	b := d.ctx.NewBuilder()
	defer b.Dispose()
	b.SetInsertPointAtEnd(d.ctx.AddBasicBlock(f, ""))
	v := b.CreateCall(typ, target, args, "")
	if void {
		b.CreateRetVoid()
	} else {
		b.CreateRet(v)
	}
}
